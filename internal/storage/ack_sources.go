package storage

import (
	"database/sql"
	"fmt"
)

// ListAckSources returns the published influent ack sources for one adapter.
func (s *Store) ListAckSources(adapter string) ([]string, error) {
	rows, err := s.db.Query(`SELECT name FROM ack_sources WHERE kind = ? ORDER BY name`, adapter)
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
	rows, err := s.db.Query(`SELECT kind, name FROM ack_sources ORDER BY kind, name`)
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

// AckSourcePublished reports whether an adapter has published the named ack source.
func (s *Store) AckSourcePublished(adapter, name string) (bool, error) {
	var found string
	err := s.db.QueryRow(`SELECT name FROM ack_sources WHERE kind = ? AND name = ?`, adapter, name).Scan(&found)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("ack source published: %w", err)
	}
	return true, nil
}
