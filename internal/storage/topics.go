package storage

import (
	"database/sql"
	"encoding/json"
	"fmt"
)

// GetTopicConfig returns the full configuration for a topic.
func (s *Store) GetTopicConfig(topic string) (*TopicConfig, error) {
	stored, err := s.TopicStored(topic)
	if err != nil {
		return nil, fmt.Errorf("get topic config: %w", err)
	}
	if !stored {
		return nil, nil
	}
	rules, err := s.listRoutingRulesForTopic(topic)
	if err != nil {
		return nil, fmt.Errorf("get topic config: %w", err)
	}
	return &TopicConfig{Topic: topic, Routes: rules}, nil
}

// TopicStored reports whether a topic already has stored configuration.
func (s *Store) TopicStored(topic string) (bool, error) {
	var found string
	err := s.db.QueryRow(`SELECT topic FROM routing_rules WHERE topic = ? LIMIT 1`, topic).Scan(&found)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("topic stored: %w", err)
	}
	return true, nil
}

// SaveTopicConfig writes the full configuration for an existing topic.
func (s *Store) SaveTopicConfig(cfg TopicConfig) error {
	if cfg.Topic == "" {
		return fmt.Errorf("save topic config: topic is required")
	}
	stored, err := s.TopicStored(cfg.Topic)
	if err != nil {
		return fmt.Errorf("save topic config: %w", err)
	}
	if !stored {
		return fmt.Errorf("save topic config: topic %q not found", cfg.Topic)
	}
	return s.replaceTopicConfig(cfg)
}

// ListTopics returns stored topic names.
func (s *Store) ListTopics() ([]string, error) {
	rows, err := s.db.Query(`SELECT DISTINCT topic FROM routing_rules ORDER BY topic`)
	if err != nil {
		return nil, fmt.Errorf("list topics: %w", err)
	}
	defer rows.Close()

	var topics []string
	for rows.Next() {
		var topic string
		if err := rows.Scan(&topic); err != nil {
			return nil, fmt.Errorf("list topics: %w", err)
		}
		topics = append(topics, topic)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list topics: %w", err)
	}
	if topics == nil {
		topics = []string{}
	}
	return topics, nil
}

// AddTopic inserts a new topic and its full configuration.
func (s *Store) AddTopic(cfg TopicConfig) error {
	if cfg.Topic == "" {
		return fmt.Errorf("add topic: topic is required")
	}
	stored, err := s.TopicStored(cfg.Topic)
	if err != nil {
		return fmt.Errorf("add topic: %w", err)
	}
	if stored {
		return fmt.Errorf("add topic: topic %q already stored", cfg.Topic)
	}
	return s.replaceTopicConfig(cfg)
}

// DeleteTopic removes a topic and its whole configuration.
func (s *Store) DeleteTopic(topic string) error {
	stored, err := s.TopicStored(topic)
	if err != nil {
		return fmt.Errorf("delete topic: %w", err)
	}
	if !stored {
		return fmt.Errorf("delete topic: topic %q not found", topic)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("delete topic: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := deleteTopicRows(tx, topic); err != nil {
		return fmt.Errorf("delete topic: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("delete topic: %w", err)
	}
	return nil
}

// SeedTopicsIfMissing writes launch-config topics that are not already stored.
func (s *Store) SeedTopicsIfMissing(topics []TopicConfig) error {
	for _, cfg := range topics {
		if cfg.Topic == "" {
			return fmt.Errorf("seed topics: topic is required")
		}
		stored, err := s.TopicStored(cfg.Topic)
		if err != nil {
			return fmt.Errorf("seed topics: %w", err)
		}
		if stored {
			continue
		}
		if err := s.replaceTopicConfig(cfg); err != nil {
			return fmt.Errorf("seed topics: %w", err)
		}
	}
	return nil
}

// GetRoutingRule returns one topic and severity routing rule, including levels.
func (s *Store) GetRoutingRule(topic, severity string) (*RoutingRule, error) {
	var oneTime int
	err := s.db.QueryRow(`
		SELECT one_time FROM routing_rules WHERE topic = ? AND severity = ?
	`, topic, severity).Scan(&oneTime)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get routing rule: %w", err)
	}
	rule := RoutingRule{Topic: topic, Severity: severity, OneTime: oneTime != 0}
	levels, err := s.loadLevels(topic, severity)
	if err != nil {
		return nil, fmt.Errorf("get routing rule: %w", err)
	}
	rule.Levels = levels
	return &rule, nil
}

func (s *Store) replaceTopicConfig(cfg TopicConfig) error {
	if err := validateTopicConfig(cfg); err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if err := deleteTopicRows(tx, cfg.Topic); err != nil {
		return err
	}
	for _, rule := range cfg.Routes {
		rule.Topic = cfg.Topic
		if err := insertRoutingRule(tx, rule); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ValidateTopicConfig checks a topic definition against the stored topic rules.
func ValidateTopicConfig(cfg TopicConfig) error {
	return validateTopicConfig(cfg)
}

func validateTopicConfig(cfg TopicConfig) error {
	if len(cfg.Routes) == 0 {
		return fmt.Errorf("topic %q needs at least one routing rule", cfg.Topic)
	}
	seen := map[string]struct{}{}
	for _, rule := range cfg.Routes {
		if rule.Severity == "" {
			return fmt.Errorf("topic %q routing rule is missing severity", cfg.Topic)
		}
		if _, ok := seen[rule.Severity]; ok {
			return fmt.Errorf("topic %q has duplicate severity %s", cfg.Topic, rule.Severity)
		}
		seen[rule.Severity] = struct{}{}
		if err := validateRoutingRule(cfg.Topic, rule); err != nil {
			return err
		}
	}
	return nil
}

func validateRoutingRule(topic string, rule RoutingRule) error {
	if len(rule.Levels) == 0 {
		return fmt.Errorf("topic %q severity %s needs at least level 0", topic, rule.Severity)
	}
	seen := map[int]struct{}{}
	for _, level := range rule.Levels {
		if level.Level < 0 || level.Level > 255 {
			return fmt.Errorf("topic %q severity %s has invalid level %d", topic, rule.Severity, level.Level)
		}
		if _, ok := seen[level.Level]; ok {
			return fmt.Errorf("topic %q severity %s has duplicate level %d", topic, rule.Severity, level.Level)
		}
		seen[level.Level] = struct{}{}
		if level.AckTimeoutSeconds < 0 {
			return fmt.Errorf("topic %q severity %s level %d ack timeout cannot be negative", topic, rule.Severity, level.Level)
		}
		for _, ackSource := range level.AckSources {
			adapter, name, ok := splitQualifiedName(ackSource)
			if !ok {
				return fmt.Errorf("topic %q severity %s level %d ack source %q must be adapter-qualified", topic, rule.Severity, level.Level, ackSource)
			}
			if adapter == "" || name == "" {
				return fmt.Errorf("topic %q severity %s level %d ack source needs adapter and name", topic, rule.Severity, level.Level)
			}
		}
		for _, target := range level.Targets {
			if target.Adapter == "" || target.Target == "" {
				return fmt.Errorf("topic %q severity %s level %d target needs adapter and name", topic, rule.Severity, level.Level)
			}
			if !rule.OneTime && (target.RepeatSeconds == nil || *target.RepeatSeconds <= 0) {
				return fmt.Errorf("topic %q severity %s level %d target %s/%s needs a repeat interval", topic, rule.Severity, level.Level, target.Adapter, target.Target)
			}
		}
	}
	if _, ok := seen[0]; !ok {
		return fmt.Errorf("topic %q severity %s needs level 0", topic, rule.Severity)
	}
	return nil
}

func insertRoutingRule(tx *sql.Tx, rule RoutingRule) error {
	if _, err := tx.Exec(`
		INSERT INTO routing_rules (topic, severity, one_time) VALUES (?, ?, ?)
	`, rule.Topic, rule.Severity, boolToInt(rule.OneTime)); err != nil {
		return err
	}
	for _, level := range rule.Levels {
		if _, err := tx.Exec(`
			INSERT INTO escalation_levels (topic, severity, level, duration_seconds, skip_cross_topic, ack_timeout_seconds)
			VALUES (?, ?, ?, ?, ?, ?)
		`, rule.Topic, rule.Severity, level.Level, nullableInt(level.DurationSeconds), boolToInt(level.SkipCrossTopic), level.AckTimeoutSeconds); err != nil {
			return err
		}
		seenAck := map[string]struct{}{}
		for _, ackSource := range level.AckSources {
			adapter, name, ok := splitQualifiedName(ackSource)
			if !ok {
				return fmt.Errorf("ack source %q must be adapter-qualified", ackSource)
			}
			key := adapter + "/" + name
			if _, dup := seenAck[key]; dup {
				continue
			}
			seenAck[key] = struct{}{}
			ackRow, err := ensureKindRowTx(tx, RowTableAckSources, adapter, name)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(`
				INSERT INTO level_ack_sources (topic, severity, level, ack_source_id)
				VALUES (?, ?, ?, ?)
			`, rule.Topic, rule.Severity, level.Level, ackRow); err != nil {
				return err
			}
		}
		for _, target := range level.Targets {
			targetID, err := ensureKindRowTx(tx, RowTableTargets, target.Adapter, target.Target)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(`
				INSERT INTO level_targets (
					topic, severity, level, target_id, repeat_seconds,
					resolution_notice, consolidation_quantity, consolidation_period_seconds
				) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
			`, rule.Topic, rule.Severity, level.Level, targetID,
				nullableInt(target.RepeatSeconds), boolToInt(target.ResolutionNotice),
				nullableInt(target.ConsolidationQuantity), nullableInt(target.ConsolidationPeriodSeconds)); err != nil {
				return err
			}
			for i, mute := range target.Mutes {
				position := i
				if mute.Position != 0 {
					position = mute.Position
				}
				days, err := encodeDays(mute.Days)
				if err != nil {
					return err
				}
				if _, err := tx.Exec(`
					INSERT INTO mute_rules (
						topic, severity, level, target_id, position,
						days, start_time, end_time, date, from_at, until_at
					) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
				`, rule.Topic, rule.Severity, level.Level, targetID, position,
					days, nullIfEmpty(mute.StartTime), nullIfEmpty(mute.EndTime), nullIfEmpty(mute.Date),
					nullIfEmpty(mute.FromAt), nullIfEmpty(mute.UntilAt)); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func deleteTopicRows(tx *sql.Tx, topic string) error {
	stmts := []string{
		`DELETE FROM mute_rules WHERE topic = ?`,
		`DELETE FROM level_targets WHERE topic = ?`,
		`DELETE FROM level_ack_sources WHERE topic = ?`,
		`DELETE FROM escalation_levels WHERE topic = ?`,
		`DELETE FROM routing_rules WHERE topic = ?`,
	}
	for _, stmt := range stmts {
		if _, err := tx.Exec(stmt, topic); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) listRoutingRulesForTopic(topic string) ([]RoutingRule, error) {
	rows, err := s.db.Query(`
		SELECT topic, severity, one_time FROM routing_rules WHERE topic = ? ORDER BY severity
	`, topic)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var rules []RoutingRule
	for rows.Next() {
		var rule RoutingRule
		var oneTime int
		if err := rows.Scan(&rule.Topic, &rule.Severity, &oneTime); err != nil {
			return nil, err
		}
		rule.OneTime = oneTime != 0
		rules = append(rules, rule)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range rules {
		levels, err := s.loadLevels(rules[i].Topic, rules[i].Severity)
		if err != nil {
			return nil, err
		}
		rules[i].Levels = levels
	}
	if rules == nil {
		rules = []RoutingRule{}
	}
	return rules, nil
}

func (s *Store) loadLevels(topic, severity string) ([]EscalationLevel, error) {
	rows, err := s.db.Query(`
		SELECT level, duration_seconds, skip_cross_topic, ack_timeout_seconds
		FROM escalation_levels
		WHERE topic = ? AND severity = ?
		ORDER BY level
	`, topic, severity)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var levels []EscalationLevel
	for rows.Next() {
		var level EscalationLevel
		var duration sql.NullInt64
		var skip int
		if err := rows.Scan(&level.Level, &duration, &skip, &level.AckTimeoutSeconds); err != nil {
			return nil, err
		}
		if duration.Valid {
			value := int(duration.Int64)
			level.DurationSeconds = &value
		}
		level.SkipCrossTopic = skip != 0
		levels = append(levels, level)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range levels {
		ackSources, err := s.loadLevelAckSources(topic, severity, levels[i].Level)
		if err != nil {
			return nil, err
		}
		levels[i].AckSources = ackSources
		targets, err := s.loadLevelTargets(topic, severity, levels[i].Level)
		if err != nil {
			return nil, err
		}
		levels[i].Targets = targets
	}
	if levels == nil {
		levels = []EscalationLevel{}
	}
	return levels, nil
}

func (s *Store) loadLevelTargets(topic, severity string, level int) ([]LevelTarget, error) {
	rows, err := s.db.Query(`
		SELECT t.kind, t.name, lt.repeat_seconds, lt.resolution_notice,
		       lt.consolidation_quantity, lt.consolidation_period_seconds
		FROM level_targets lt
		JOIN targets t ON t.id = lt.target_id
		WHERE lt.topic = ? AND lt.severity = ? AND lt.level = ?
		ORDER BY t.kind, t.name
	`, topic, severity, level)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var targets []LevelTarget
	for rows.Next() {
		var target LevelTarget
		var repeat, quantity, period sql.NullInt64
		var resolution int
		if err := rows.Scan(&target.Adapter, &target.Target, &repeat, &resolution, &quantity, &period); err != nil {
			return nil, err
		}
		target.RepeatSeconds = intPtr(repeat)
		target.ResolutionNotice = resolution != 0
		target.ConsolidationQuantity = intPtr(quantity)
		target.ConsolidationPeriodSeconds = intPtr(period)
		targets = append(targets, target)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range targets {
		mutes, err := s.ListMuteRules(topic, severity, level, targets[i].Adapter, targets[i].Target)
		if err != nil {
			return nil, err
		}
		targets[i].Mutes = mutes
	}
	if targets == nil {
		targets = []LevelTarget{}
	}
	return targets, nil
}

// ListMuteRules returns mute rules for one target on one level, in position order.
func (s *Store) ListMuteRules(topic, severity string, level int, adapter, target string) ([]MuteRule, error) {
	rows, err := s.db.Query(`
		SELECT position, days, start_time, end_time, date, from_at, until_at
		FROM mute_rules
		WHERE topic = ? AND severity = ? AND level = ? AND target_id = (
			SELECT id FROM targets WHERE kind = ? AND name = ?
		)
		ORDER BY position
	`, topic, severity, level, adapter, target)
	if err != nil {
		return nil, fmt.Errorf("list mute rules: %w", err)
	}
	defer rows.Close()

	var out []MuteRule
	for rows.Next() {
		var rule MuteRule
		var days, start, end, date, fromAt, untilAt sql.NullString
		if err := rows.Scan(&rule.Position, &days, &start, &end, &date, &fromAt, &untilAt); err != nil {
			return nil, fmt.Errorf("list mute rules: %w", err)
		}
		if days.Valid {
			parsed, err := decodeDays(days.String)
			if err != nil {
				return nil, fmt.Errorf("list mute rules: %w", err)
			}
			rule.Days = parsed
		}
		rule.StartTime = start.String
		rule.EndTime = end.String
		rule.Date = date.String
		rule.FromAt = fromAt.String
		rule.UntilAt = untilAt.String
		out = append(out, rule)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list mute rules: %w", err)
	}
	if out == nil {
		out = []MuteRule{}
	}
	return out, nil
}

func (s *Store) loadLevelAckSources(topic, severity string, level int) ([]string, error) {
	rows, err := s.db.Query(`
		SELECT a.kind, a.name FROM level_ack_sources las
		JOIN ack_sources a ON a.id = las.ack_source_id
		WHERE las.topic = ? AND las.severity = ? AND las.level = ?
		ORDER BY a.kind, a.name
	`, topic, severity, level)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var adapter, name string
		if err := rows.Scan(&adapter, &name); err != nil {
			return nil, err
		}
		out = append(out, adapter+"/"+name)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if out == nil {
		out = []string{}
	}
	return out, nil
}

func ensureKindRowTx(tx *sql.Tx, table, kindName, name string) (int64, error) {
	var id int64
	err := tx.QueryRow(`SELECT id FROM `+table+` WHERE kind = ? AND name = ?`, kindName, name).Scan(&id)
	if err == nil {
		return id, nil
	}
	if err != sql.ErrNoRows {
		return 0, err
	}
	now := nowStamp()
	res, err := tx.Exec(`
		INSERT INTO `+table+` (kind, name, enabled, created_at, updated_at, settings_version, settings, secrets)
		VALUES (?, ?, 1, ?, ?, 1, '{}', '{}')
	`, kindName, name, now, now)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func splitQualifiedName(value string) (string, string, bool) {
	for i := 0; i < len(value); i++ {
		if value[i] == '/' {
			if i == 0 || i == len(value)-1 {
				return "", "", false
			}
			return value[:i], value[i+1:], true
		}
	}
	return "", "", false
}

func encodeDays(days []string) (any, error) {
	if len(days) == 0 {
		return nil, nil
	}
	data, err := json.Marshal(days)
	if err != nil {
		return nil, err
	}
	return string(data), nil
}

func decodeDays(raw string) ([]string, error) {
	if raw == "" {
		return nil, nil
	}
	var days []string
	if err := json.Unmarshal([]byte(raw), &days); err != nil {
		return nil, err
	}
	return days, nil
}

func nullableInt(value *int) any {
	if value == nil {
		return nil
	}
	return *value
}

func intPtr(value sql.NullInt64) *int {
	if !value.Valid {
		return nil
	}
	n := int(value.Int64)
	return &n
}

func decodeEscalations(raw string) (map[string]string, error) {
	if raw == "" {
		return map[string]string{}, nil
	}
	var out map[string]string
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = map[string]string{}
	}
	return out, nil
}
