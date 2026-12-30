package storage

import (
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
