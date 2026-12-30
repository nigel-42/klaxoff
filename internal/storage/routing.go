package storage

import (
	"database/sql"
	"fmt"
)

// ListRoutingRules returns routing rules in topic and severity order.
func (s *Store) ListRoutingRules() ([]RoutingRule, error) {
	rows, err := s.db.Query(`SELECT topic, severity, one_time FROM routing_rules ORDER BY topic, severity`)
	if err != nil {
		return nil, fmt.Errorf("list routing rules: %w", err)
	}
	defer rows.Close()

	var out []RoutingRule
	for rows.Next() {
		var item RoutingRule
		var oneTime int
		if err := rows.Scan(&item.Topic, &item.Severity, &oneTime); err != nil {
			return nil, fmt.Errorf("list routing rules: %w", err)
		}
		item.OneTime = oneTime != 0
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list routing rules: %w", err)
	}
	for i := range out {
		levels, err := s.loadLevels(out[i].Topic, out[i].Severity)
		if err != nil {
			return nil, fmt.Errorf("list routing rules: %w", err)
		}
		out[i].Levels = levels
	}
	if out == nil {
		out = []RoutingRule{}
	}
	return out, nil
}

// SaveRoutingRules replaces the stored routing rules for the topics they name.
func (s *Store) SaveRoutingRules(rules []RoutingRule) error {
	byTopic := map[string][]RoutingRule{}
	order := []string{}
	for _, rule := range rules {
		if rule.Topic == "" {
			return fmt.Errorf("save routing rules: topic is required")
		}
		if _, ok := byTopic[rule.Topic]; !ok {
			order = append(order, rule.Topic)
		}
		byTopic[rule.Topic] = append(byTopic[rule.Topic], rule)
	}
	for _, topic := range order {
		if err := s.replaceTopicConfig(TopicConfig{Topic: topic, Routes: byTopic[topic]}); err != nil {
			return fmt.Errorf("save routing rules: %w", err)
		}
	}
	return nil
}

// AddRoutingRule inserts one routing rule.
func (s *Store) AddRoutingRule(rule RoutingRule) (*RoutingRule, error) {
	if rule.Topic == "" || rule.Severity == "" {
		return nil, fmt.Errorf("add routing rule: topic and severity are required")
	}
	existing, err := s.GetRoutingRule(rule.Topic, rule.Severity)
	if err != nil {
		return nil, fmt.Errorf("add routing rule: %w", err)
	}
	if existing != nil {
		return nil, fmt.Errorf("add routing rule: %s/%s already stored", rule.Topic, rule.Severity)
	}
	if len(rule.Levels) == 0 {
		rule.Levels = []EscalationLevel{{Level: 0}}
	}
	if err := validateRoutingRule(rule.Topic, rule); err != nil {
		return nil, fmt.Errorf("add routing rule: %w", err)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, fmt.Errorf("add routing rule: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := insertRoutingRule(tx, rule); err != nil {
		return nil, fmt.Errorf("add routing rule: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("add routing rule: %w", err)
	}
	return &rule, nil
}

// DeleteRoutingRule removes one topic and severity routing rule.
func (s *Store) DeleteRoutingRule(topic, severity string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("delete routing rule: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(`DELETE FROM mute_rules WHERE topic = ? AND severity = ?`, topic, severity); err != nil {
		return fmt.Errorf("delete routing rule: %w", err)
	}
	if _, err := tx.Exec(`DELETE FROM level_targets WHERE topic = ? AND severity = ?`, topic, severity); err != nil {
		return fmt.Errorf("delete routing rule: %w", err)
	}
	if _, err := tx.Exec(`DELETE FROM escalation_levels WHERE topic = ? AND severity = ?`, topic, severity); err != nil {
		return fmt.Errorf("delete routing rule: %w", err)
	}
	res, err := tx.Exec(`DELETE FROM routing_rules WHERE topic = ? AND severity = ?`, topic, severity)
	if err != nil {
		return fmt.Errorf("delete routing rule: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("delete routing rule: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("delete routing rule: %s/%s not found", topic, severity)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("delete routing rule: %w", err)
	}
	return nil
}

// GetTarget returns one published target.
func (s *Store) GetTarget(adapter, name string) (*Target, error) {
	var target Target
	var quantity, period sql.NullInt64
	var dead, enabled int
	err := s.db.QueryRow(`
		SELECT id, kind, name, enabled, consolidation_quantity, consolidation_period_seconds, dead
		FROM targets WHERE kind = ? AND name = ?
	`, adapter, name).Scan(&target.ID, &target.Adapter, &target.Name, &enabled, &quantity, &period, &dead)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get target: %w", err)
	}
	target.Enabled = enabled != 0
	target.ConsolidationQuantity = intPtr(quantity)
	target.ConsolidationPeriodSeconds = intPtr(period)
	target.Dead = dead != 0
	return &target, nil
}

// ListTargets returns every published target.
func (s *Store) ListTargets() ([]Target, error) {
	rows, err := s.db.Query(`
		SELECT id, kind, name, enabled, consolidation_quantity, consolidation_period_seconds, dead
		FROM targets ORDER BY kind, name
	`)
	if err != nil {
		return nil, fmt.Errorf("list targets: %w", err)
	}
	defer rows.Close()

	var out []Target
	for rows.Next() {
		var item Target
		var quantity, period sql.NullInt64
		var dead, enabled int
		if err := rows.Scan(&item.ID, &item.Adapter, &item.Name, &enabled, &quantity, &period, &dead); err != nil {
			return nil, fmt.Errorf("list targets: %w", err)
		}
		item.Enabled = enabled != 0
		item.ConsolidationQuantity = intPtr(quantity)
		item.ConsolidationPeriodSeconds = intPtr(period)
		item.Dead = dead != 0
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list targets: %w", err)
	}
	if out == nil {
		out = []Target{}
	}
	return out, nil
}

// SaveTarget updates an existing published target.
func (s *Store) SaveTarget(target Target) error {
	res, err := s.db.Exec(`
		UPDATE targets
		SET consolidation_quantity = ?, consolidation_period_seconds = ?
		WHERE kind = ? AND name = ?
	`, nullableInt(target.ConsolidationQuantity), nullableInt(target.ConsolidationPeriodSeconds), target.Adapter, target.Name)
	if err != nil {
		return fmt.Errorf("save target: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("save target: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("save target: %s/%s not found", target.Adapter, target.Name)
	}
	return nil
}

// CreateTarget inserts a published target.
func (s *Store) CreateTarget(target Target) (*Target, error) {
	if target.Adapter == "" || target.Name == "" {
		return nil, fmt.Errorf("create target: adapter and name are required")
	}
	if existing, err := s.GetTarget(target.Adapter, target.Name); err != nil {
		return nil, err
	} else if existing != nil {
		return existing, nil
	}
	now := nowStamp()
	enabled := 1
	res, err := s.db.Exec(`
		INSERT INTO targets (kind, name, enabled, created_at, updated_at, settings_version, settings, secrets, consolidation_quantity, consolidation_period_seconds, dead)
		VALUES (?, ?, ?, ?, ?, 1, '{}', '{}', ?, ?, ?)
	`, target.Adapter, target.Name, enabled, now, now, nullableInt(target.ConsolidationQuantity), nullableInt(target.ConsolidationPeriodSeconds), boolToInt(target.Dead))
	if err != nil {
		return nil, fmt.Errorf("create target: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, fmt.Errorf("create target: %w", err)
	}
	target.ID = id
	target.Enabled = enabled != 0
	return &target, nil
}

// DeleteTarget removes one published target.
func (s *Store) DeleteTarget(adapter, name string) error {
	got, err := s.GetTarget(adapter, name)
	if err != nil {
		return err
	}
	if got == nil {
		return fmt.Errorf("delete target: %s/%s not found", adapter, name)
	}
	return s.DeleteKindRow(RowTableTargets, got.ID)
}

// MarkTargetDead stores that a target is dead so the state survives a restart.
func (s *Store) MarkTargetDead(adapter, name string) error {
	res, err := s.db.Exec(`UPDATE targets SET dead = 1 WHERE kind = ? AND name = ?`, adapter, name)
	if err != nil {
		return fmt.Errorf("mark target dead: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("mark target dead: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("mark target dead: %s/%s not found", adapter, name)
	}
	return nil
}

// RestartTarget clears a target's dead state.
func (s *Store) RestartTarget(adapter, name string) error {
	res, err := s.db.Exec(`UPDATE targets SET dead = 0 WHERE kind = ? AND name = ?`, adapter, name)
	if err != nil {
		return fmt.Errorf("restart target: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("restart target: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("restart target: %s/%s not found", adapter, name)
	}
	return nil
}

// TargetDead reports whether a published target is stored as dead. A missing
// target is not dead.
func (s *Store) TargetDead(adapter, name string) (bool, error) {
	got, err := s.GetTarget(adapter, name)
	if err != nil {
		return false, err
	}
	if got == nil {
		return false, nil
	}
	return got.Dead, nil
}
