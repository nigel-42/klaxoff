package storage

import (
	"context"
	"database/sql"
	"fmt"
)

// ListAckSources returns the published influent ack sources for one adapter.
func (s *Store) ListAckSources(adapter string) ([]string, error) {
	rows, err := s.db.Query(`SELECT name FROM ack_sources WHERE adapter = ? ORDER BY name`, adapter)
	if err != nil {
		return nil, fmt.Errorf("list ack sources: %w", err)
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("list ack sources: %w", err)
		}
		out = append(out, name)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list ack sources: %w", err)
	}
	if out == nil {
		out = []string{}
	}
	return out, nil
}

// ListAllAckSources returns every published influent ack source, qualified by adapter.
func (s *Store) ListAllAckSources() ([]AckSource, error) {
	rows, err := s.db.Query(`SELECT adapter, name FROM ack_sources ORDER BY adapter, name`)
	if err != nil {
		return nil, fmt.Errorf("list all ack sources: %w", err)
	}
	defer rows.Close()

	var out []AckSource
	for rows.Next() {
		var item AckSource
		if err := rows.Scan(&item.Adapter, &item.Name); err != nil {
			return nil, fmt.Errorf("list all ack sources: %w", err)
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list all ack sources: %w", err)
	}
	if out == nil {
		out = []AckSource{}
	}
	return out, nil
}

// PublishAckSources replaces one adapter's published ack-source list in one transaction.
func (s *Store) PublishAckSources(ctx context.Context, adapter string, ackSources []string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if adapter == "" {
		return fmt.Errorf("publish ack sources: adapter is required")
	}

	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("publish ack sources: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(`DELETE FROM ack_sources WHERE adapter = ?`, adapter); err != nil {
		return fmt.Errorf("publish ack sources: %w", err)
	}
	seen := map[string]struct{}{}
	for _, name := range ackSources {
		if name == "" {
			return fmt.Errorf("publish ack sources: ack source name is required")
		}
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		if _, err := tx.Exec(`INSERT INTO ack_sources (adapter, name) VALUES (?, ?)`, adapter, name); err != nil {
			return fmt.Errorf("publish ack sources: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("publish ack sources: %w", err)
	}
	return nil
}

// AckSourcePublished reports whether an adapter has published the named ack source.
func (s *Store) AckSourcePublished(adapter, name string) (bool, error) {
	var found string
	err := s.db.QueryRow(`SELECT name FROM ack_sources WHERE adapter = ? AND name = ?`, adapter, name).Scan(&found)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("ack source published: %w", err)
	}
	return true, nil
}
