package storage

import (
	"context"
	"fmt"
)

// ListSources returns the published influent sources for one adapter.
func (s *Store) ListSources(adapter string) ([]string, error) {
	rows, err := s.db.Query(`SELECT name FROM sources WHERE kind = ? ORDER BY name`, adapter)
	if err != nil {
		return nil, fmt.Errorf("list sources: %w", err)
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("list sources: %w", err)
		}
		out = append(out, name)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list sources: %w", err)
	}
	if out == nil {
		out = []string{}
	}
	return out, nil
}

// ListAllSources returns every published influent source, qualified by adapter.
func (s *Store) ListAllSources() ([]Source, error) {
	rows, err := s.db.Query(`SELECT kind, name FROM sources ORDER BY kind, name`)
	if err != nil {
		return nil, fmt.Errorf("list all sources: %w", err)
	}
	defer rows.Close()

	var out []Source
	for rows.Next() {
		var item Source
		if err := rows.Scan(&item.Adapter, &item.Name); err != nil {
			return nil, fmt.Errorf("list all sources: %w", err)
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list all sources: %w", err)
	}
	if out == nil {
		out = []Source{}
	}
	return out, nil
}

// PublishSources replaces one adapter's published source list in one transaction.
func (s *Store) PublishSources(ctx context.Context, adapter string, sources []string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if adapter == "" {
		return fmt.Errorf("publish sources: adapter is required")
	}

	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("publish sources: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	seen := map[string]struct{}{}
	now := nowStamp()
	for _, name := range sources {
		if name == "" {
			return fmt.Errorf("publish sources: source name is required")
		}
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		if _, err := tx.Exec(`
			INSERT INTO sources (kind, name, enabled, created_at, updated_at, settings_version, settings, secrets)
			VALUES (?, ?, 1, ?, ?, 1, '{}', '{}')
			ON CONFLICT(kind, name) DO NOTHING
		`, adapter, name, now, now); err != nil {
			return fmt.Errorf("publish sources: %w", err)
		}
	}
	rows, err := tx.Query(`SELECT name FROM sources WHERE kind = ?`, adapter)
	if err != nil {
		return fmt.Errorf("publish sources: %w", err)
	}
	var current []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return fmt.Errorf("publish sources: %w", err)
		}
		current = append(current, name)
	}
	rows.Close()
	for _, name := range current {
		if _, keep := seen[name]; keep {
			continue
		}
		if _, err := tx.Exec(`DELETE FROM sources WHERE kind = ? AND name = ?`, adapter, name); err != nil {
			return fmt.Errorf("publish sources: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("publish sources: %w", err)
	}
	return nil
}

// PublishTargets replaces one adapter's published target list in one
// transaction. Removed targets lose pending scheduled messages, outbox
// entries, and held messages, and their death status is cleared.
func (s *Store) PublishTargets(ctx context.Context, adapter string, targets []string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if adapter == "" {
		return fmt.Errorf("publish targets: adapter is required")
	}

	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("publish targets: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	rows, err := tx.Query(`SELECT name FROM targets WHERE kind = ?`, adapter)
	if err != nil {
		return fmt.Errorf("publish targets: %w", err)
	}
	current := map[string]struct{}{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return fmt.Errorf("publish targets: %w", err)
		}
		current[name] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("publish targets: %w", err)
	}
	rows.Close()

	want := map[string]struct{}{}
	for _, name := range targets {
		if name == "" {
			return fmt.Errorf("publish targets: target name is required")
		}
		want[name] = struct{}{}
	}

	for name := range current {
		if _, keep := want[name]; keep {
			continue
		}
		if _, err := tx.Exec(`DELETE FROM scheduled_messages WHERE adapter = ? AND target = ?`, adapter, name); err != nil {
			return fmt.Errorf("publish targets: %w", err)
		}
		if _, err := tx.Exec(`DELETE FROM outbox WHERE adapter = ? AND target = ?`, adapter, name); err != nil {
			return fmt.Errorf("publish targets: %w", err)
		}
		if _, err := tx.Exec(`DELETE FROM held_messages WHERE adapter = ? AND target = ?`, adapter, name); err != nil {
			return fmt.Errorf("publish targets: %w", err)
		}
		if _, err := tx.Exec(`DELETE FROM action_tokens WHERE adapter = ? AND target = ?`, adapter, name); err != nil {
			return fmt.Errorf("publish targets: %w", err)
		}
		if _, err := tx.Exec(`DELETE FROM mute_rules WHERE target_id IN (SELECT id FROM targets WHERE kind = ? AND name = ?)`, adapter, name); err != nil {
			return fmt.Errorf("publish targets: %w", err)
		}
		if _, err := tx.Exec(`DELETE FROM level_targets WHERE target_id IN (SELECT id FROM targets WHERE kind = ? AND name = ?)`, adapter, name); err != nil {
			return fmt.Errorf("publish targets: %w", err)
		}
		if _, err := tx.Exec(`DELETE FROM targets WHERE kind = ? AND name = ?`, adapter, name); err != nil {
			return fmt.Errorf("publish targets: %w", err)
		}
	}

	for name := range want {
		if _, exists := current[name]; exists {
			continue
		}
		if _, err := tx.Exec(`
			INSERT INTO targets (kind, name, enabled, created_at, updated_at, settings_version, settings, secrets, consolidation_quantity, consolidation_period_seconds, dead)
			VALUES (?, ?, 1, ?, ?, 1, '{}', '{}', NULL, NULL, 0)
		`, adapter, name, nowStamp(), nowStamp()); err != nil {
			return fmt.Errorf("publish targets: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("publish targets: %w", err)
	}
	return nil
}
