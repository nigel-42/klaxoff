package storage

import (
	"database/sql"
	"fmt"
)

// ListMuteSchedules returns every mute schedule.
func (s *Store) ListMuteSchedules() ([]MuteSchedule, error) {
	rows, err := s.db.Query(`SELECT id, topic, target, schedule FROM mute_schedules ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list mute schedules: %w", err)
	}
	defer rows.Close()

	var out []MuteSchedule
	for rows.Next() {
		var item MuteSchedule
		if err := rows.Scan(&item.ID, &item.Topic, &item.Target, &item.Schedule); err != nil {
			return nil, fmt.Errorf("list mute schedules: %w", err)
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list mute schedules: %w", err)
	}
	if out == nil {
		out = []MuteSchedule{}
	}
	return out, nil
}

// SaveMuteSchedule updates an existing mute schedule.
func (s *Store) SaveMuteSchedule(schedule MuteSchedule) error {
	res, err := s.db.Exec(`
		UPDATE mute_schedules SET topic = ?, target = ?, schedule = ? WHERE id = ?
	`, schedule.Topic, schedule.Target, schedule.Schedule, schedule.ID)
	if err != nil {
		return fmt.Errorf("save mute schedule: %w", err)
	}
	return requireAffectedOp(res, "save mute schedule", "mute schedule", schedule.ID)
}

// AddMuteSchedule inserts a mute schedule.
func (s *Store) AddMuteSchedule(schedule MuteSchedule) (*MuteSchedule, error) {
	res, err := s.db.Exec(`
		INSERT INTO mute_schedules (topic, target, schedule) VALUES (?, ?, ?)
	`, schedule.Topic, schedule.Target, schedule.Schedule)
	if err != nil {
		return nil, fmt.Errorf("add mute schedule: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, fmt.Errorf("add mute schedule: %w", err)
	}
	schedule.ID = id
	return &schedule, nil
}

// DeleteMuteSchedule removes one mute schedule.
func (s *Store) DeleteMuteSchedule(id int64) error {
	res, err := s.db.Exec(`DELETE FROM mute_schedules WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete mute schedule: %w", err)
	}
	return requireAffectedOp(res, "delete mute schedule", "mute schedule", id)
}

// ListRoutingRules returns routing rules in stored order.
func (s *Store) ListRoutingRules() ([]RoutingRule, error) {
	rows, err := s.db.Query(`SELECT id, rule FROM routing_rules ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list routing rules: %w", err)
	}
	defer rows.Close()

	var out []RoutingRule
	for rows.Next() {
		var item RoutingRule
		if err := rows.Scan(&item.ID, &item.Rule); err != nil {
			return nil, fmt.Errorf("list routing rules: %w", err)
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list routing rules: %w", err)
	}
	if out == nil {
		out = []RoutingRule{}
	}
	return out, nil
}

// SaveRoutingRules replaces the stored routing rules.
func (s *Store) SaveRoutingRules(rules []RoutingRule) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("save routing rules: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(`DELETE FROM routing_rules`); err != nil {
		return fmt.Errorf("save routing rules: %w", err)
	}
	for _, rule := range rules {
		if _, err := tx.Exec(`INSERT INTO routing_rules (rule) VALUES (?)`, rule.Rule); err != nil {
			return fmt.Errorf("save routing rules: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("save routing rules: %w", err)
	}
	return nil
}

// AddRoutingRule inserts one routing rule.
func (s *Store) AddRoutingRule(rule RoutingRule) (*RoutingRule, error) {
	res, err := s.db.Exec(`INSERT INTO routing_rules (rule) VALUES (?)`, rule.Rule)
	if err != nil {
		return nil, fmt.Errorf("add routing rule: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, fmt.Errorf("add routing rule: %w", err)
	}
	rule.ID = id
	return &rule, nil
}

// DeleteRoutingRule removes one routing rule.
func (s *Store) DeleteRoutingRule(id int64) error {
	res, err := s.db.Exec(`DELETE FROM routing_rules WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete routing rule: %w", err)
	}
	return requireAffectedOp(res, "delete routing rule", "routing rule", id)
}

// GetTarget returns one target.
func (s *Store) GetTarget(id int64) (*Target, error) {
	var target Target
	err := s.db.QueryRow(`SELECT id, definition FROM targets WHERE id = ?`, id).Scan(&target.ID, &target.Definition)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get target: %w", err)
	}
	return &target, nil
}

// ListTargets returns every target.
func (s *Store) ListTargets() ([]Target, error) {
	rows, err := s.db.Query(`SELECT id, definition FROM targets ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list targets: %w", err)
	}
	defer rows.Close()

	var out []Target
	for rows.Next() {
		var item Target
		if err := rows.Scan(&item.ID, &item.Definition); err != nil {
			return nil, fmt.Errorf("list targets: %w", err)
		}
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

// SaveTarget updates an existing target.
func (s *Store) SaveTarget(target Target) error {
	res, err := s.db.Exec(`UPDATE targets SET definition = ? WHERE id = ?`, target.Definition, target.ID)
	if err != nil {
		return fmt.Errorf("save target: %w", err)
	}
	return requireAffectedOp(res, "save target", "target", target.ID)
}

// CreateTarget inserts a target.
func (s *Store) CreateTarget(target Target) (*Target, error) {
	res, err := s.db.Exec(`INSERT INTO targets (definition) VALUES (?)`, target.Definition)
	if err != nil {
		return nil, fmt.Errorf("create target: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, fmt.Errorf("create target: %w", err)
	}
	target.ID = id
	return &target, nil
}

// DeleteTarget removes one target.
func (s *Store) DeleteTarget(id int64) error {
	res, err := s.db.Exec(`DELETE FROM targets WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete target: %w", err)
	}
	return requireAffectedOp(res, "delete target", "target", id)
}
