package storage

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// migrateV1ToV2 upgrades the JSON topic-configuration schema to the relational
// layout. Unused tables topic_configuration and mute_schedules are dropped.
func migrateV1ToV2(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	renames := []string{
		`ALTER TABLE cases RENAME TO cases_v1`,
		`ALTER TABLE scheduled_messages RENAME TO scheduled_messages_v1`,
		`ALTER TABLE outbox RENAME TO outbox_v1`,
		`ALTER TABLE routing_rules RENAME TO routing_rules_v1`,
		`ALTER TABLE targets RENAME TO targets_v1`,
	}
	for _, stmt := range renames {
		if _, err := tx.Exec(stmt); err != nil {
			return fmt.Errorf("rename v1 tables: %w", err)
		}
	}

	for _, stmt := range v2ReplacementStatements() {
		if _, err := tx.Exec(stmt); err != nil {
			return fmt.Errorf("create v2 tables: %w", err)
		}
	}

	if _, err := tx.Exec(`
		INSERT INTO cases (id, source, subject, topic, severity, escalation_level, next_escalation_at, started_at)
		SELECT id, source, subject, '', severity, escalation_level, next_escalation_at, started_at
		FROM cases_v1
	`); err != nil {
		return fmt.Errorf("copy cases: %w", err)
	}
	if _, err := tx.Exec(`
		INSERT INTO scheduled_messages (id, case_id, due_at, payload, resolution_notice, adapter, target)
		SELECT id, case_id, due_at, payload, resolution_notice, '', ''
		FROM scheduled_messages_v1
	`); err != nil {
		return fmt.Errorf("copy scheduled messages: %w", err)
	}
	if _, err := tx.Exec(`
		INSERT INTO outbox (id, case_id, next_attempt_at, payload, resolution_notice, adapter, target)
		SELECT id, case_id, next_attempt_at, payload, resolution_notice, '', ''
		FROM outbox_v1
	`); err != nil {
		return fmt.Errorf("copy outbox: %w", err)
	}

	if err := migrateV1Topics(tx); err != nil {
		return err
	}
	if err := migrateV1Targets(tx); err != nil {
		return err
	}
	if err := migrateV1Mutes(tx); err != nil {
		return err
	}

	drops := []string{
		`DROP TABLE scheduled_messages_v1`,
		`DROP TABLE outbox_v1`,
		`DROP TABLE cases_v1`,
		`DROP TABLE routing_rules_v1`,
		`DROP TABLE targets_v1`,
		`DROP TABLE topic_configuration`,
		`DROP TABLE mute_schedules`,
	}
	for _, stmt := range drops {
		if _, err := tx.Exec(stmt); err != nil {
			return fmt.Errorf("drop unused v1 tables: %w", err)
		}
	}
	return tx.Commit()
}

type v1Escalation struct {
	OneTime bool `json:"one_time"`
	Levels  []struct {
		After string `json:"after"`
	} `json:"levels"`
}

func migrateV1Topics(tx *sql.Tx) error {
	rows, err := tx.Query(`SELECT topic, escalations FROM topic_configuration`)
	if err != nil {
		return fmt.Errorf("read v1 topic configuration: %w", err)
	}
	defer rows.Close()

	type topicRow struct {
		topic       string
		escalations string
	}
	var topics []topicRow
	for rows.Next() {
		var item topicRow
		if err := rows.Scan(&item.topic, &item.escalations); err != nil {
			return fmt.Errorf("read v1 topic configuration: %w", err)
		}
		topics = append(topics, item)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read v1 topic configuration: %w", err)
	}

	for _, item := range topics {
		escalations, err := decodeEscalations(item.escalations)
		if err != nil {
			return fmt.Errorf("decode v1 escalations for %s: %w", item.topic, err)
		}
		for severity, raw := range escalations {
			var parsed v1Escalation
			if raw != "" {
				_ = json.Unmarshal([]byte(raw), &parsed)
			}
			if _, err := tx.Exec(`
				INSERT INTO routing_rules (topic, severity, one_time) VALUES (?, ?, ?)
			`, item.topic, severity, boolToInt(parsed.OneTime)); err != nil {
				return fmt.Errorf("migrate routing rule %s/%s: %w", item.topic, severity, err)
			}
			if len(parsed.Levels) == 0 {
				if _, err := tx.Exec(`
					INSERT INTO escalation_levels (topic, severity, level, duration_seconds, skip_cross_topic)
					VALUES (?, ?, 0, NULL, 0)
				`, item.topic, severity); err != nil {
					return fmt.Errorf("migrate default level %s/%s: %w", item.topic, severity, err)
				}
				continue
			}
			for i, level := range parsed.Levels {
				var duration any
				if i < len(parsed.Levels)-1 {
					if d, err := time.ParseDuration(level.After); err == nil && d > 0 {
						duration = int(d.Seconds())
					}
				}
				if _, err := tx.Exec(`
					INSERT INTO escalation_levels (topic, severity, level, duration_seconds, skip_cross_topic)
					VALUES (?, ?, ?, ?, 0)
				`, item.topic, severity, i, duration); err != nil {
					return fmt.Errorf("migrate level %s/%s/%d: %w", item.topic, severity, i, err)
				}
			}
		}
	}
	return nil
}

func migrateV1Targets(tx *sql.Tx) error {
	rows, err := tx.Query(`SELECT definition FROM targets_v1`)
	if err != nil {
		return fmt.Errorf("read v1 targets: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var definition string
		if err := rows.Scan(&definition); err != nil {
			return fmt.Errorf("read v1 targets: %w", err)
		}
		adapter, name := parseV1Target(definition)
		if adapter == "" || name == "" {
			continue
		}
		if _, err := tx.Exec(`
			INSERT OR IGNORE INTO targets (adapter, name) VALUES (?, ?)
		`, adapter, name); err != nil {
			return fmt.Errorf("migrate target %s/%s: %w", adapter, name, err)
		}
	}
	return rows.Err()
}

func parseV1Target(definition string) (string, string) {
	var raw map[string]any
	if err := json.Unmarshal([]byte(definition), &raw); err != nil {
		return "", ""
	}
	adapter := stringField(raw, "adapter", "channel")
	name := stringField(raw, "name", "target", "recipient")
	return adapter, name
}

func stringField(raw map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, ok := raw[key].(string); ok && value != "" {
			return value
		}
	}
	return ""
}

func migrateV1Mutes(tx *sql.Tx) error {
	rows, err := tx.Query(`SELECT topic, target, schedule FROM mute_schedules`)
	if err != nil {
		return fmt.Errorf("read v1 mute schedules: %w", err)
	}
	defer rows.Close()

	type muteRow struct {
		topic, target, schedule string
	}
	var mutes []muteRow
	for rows.Next() {
		var item muteRow
		if err := rows.Scan(&item.topic, &item.target, &item.schedule); err != nil {
			return fmt.Errorf("read v1 mute schedules: %w", err)
		}
		mutes = append(mutes, item)
	}
	if err := rows.Err(); err != nil {
		return err
	}

	for _, item := range mutes {
		adapter, name := splitAdapterTarget(item.target)
		if adapter == "" {
			adapter = "unknown"
			name = item.target
		}
		rule := parseV1Mute(item.schedule)
		severities, err := topicSeverities(tx, item.topic)
		if err != nil {
			return err
		}
		if len(severities) == 0 {
			severities = []string{"info"}
			if _, err := tx.Exec(`
				INSERT OR IGNORE INTO routing_rules (topic, severity, one_time) VALUES (?, ?, 0)
			`, item.topic, "info"); err != nil {
				return err
			}
			if _, err := tx.Exec(`
				INSERT OR IGNORE INTO escalation_levels (topic, severity, level, duration_seconds, skip_cross_topic)
				VALUES (?, ?, 0, NULL, 0)
			`, item.topic, "info"); err != nil {
				return err
			}
		}
		for _, severity := range severities {
			if _, err := tx.Exec(`
				INSERT OR IGNORE INTO level_targets (
					topic, severity, level, adapter, target, ack_timeout_seconds, resolution_notice
				) VALUES (?, ?, 0, ?, ?, 0, 0)
			`, item.topic, severity, adapter, name); err != nil {
				return err
			}
			days, err := encodeDays(rule.Days)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(`
				INSERT OR IGNORE INTO mute_rules (
					topic, severity, level, adapter, target, position,
					days, start_time, end_time, date, from_at, until_at
				) VALUES (?, ?, 0, ?, ?, 0, ?, ?, ?, ?, ?, ?)
			`, item.topic, severity, adapter, name, days, nullIfEmpty(rule.StartTime), nullIfEmpty(rule.EndTime), nullIfEmpty(rule.Date), nullIfEmpty(rule.FromAt), nullIfEmpty(rule.UntilAt)); err != nil {
				return err
			}
		}
	}
	return nil
}

func topicSeverities(tx *sql.Tx, topic string) ([]string, error) {
	rows, err := tx.Query(`SELECT severity FROM routing_rules WHERE topic = ? ORDER BY severity`, topic)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var severity string
		if err := rows.Scan(&severity); err != nil {
			return nil, err
		}
		out = append(out, severity)
	}
	return out, rows.Err()
}

func splitAdapterTarget(value string) (string, string) {
	adapter, name, ok := strings.Cut(value, "/")
	if !ok {
		adapter, name, ok = strings.Cut(value, ":")
	}
	if !ok {
		return "", value
	}
	return adapter, name
}

func parseV1Mute(raw string) MuteRule {
	var rule MuteRule
	if raw == "" {
		return rule
	}
	_ = json.Unmarshal([]byte(raw), &rule)
	var alt struct {
		Days  []string `json:"days"`
		Start string   `json:"start"`
		End   string   `json:"end"`
		Date  string   `json:"date"`
		From  string   `json:"from"`
		Until string   `json:"until"`
	}
	if err := json.Unmarshal([]byte(raw), &alt); err == nil {
		if len(rule.Days) == 0 {
			rule.Days = alt.Days
		}
		if rule.StartTime == "" {
			rule.StartTime = alt.Start
		}
		if rule.EndTime == "" {
			rule.EndTime = alt.End
		}
		if rule.Date == "" {
			rule.Date = alt.Date
		}
		if rule.FromAt == "" {
			rule.FromAt = alt.From
		}
		if rule.UntilAt == "" {
			rule.UntilAt = alt.Until
		}
	}
	return rule
}
