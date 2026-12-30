package storage

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

const (
	RowTableTargets    = "targets"
	RowTableSources    = "sources"
	RowTableAckSources = "ack_sources"
)

// KindRow is one core-owned target, source, or ack source.
type KindRow struct {
	ID              int64
	Kind            string
	Name            string
	Enabled         bool
	CreatedAt       time.Time
	UpdatedAt       time.Time
	SettingsVersion int
	Settings        string
	Secrets         string
}

// KindSettings is one kind's stored settings.
type KindSettings struct {
	Kind            string
	SettingsVersion int
	Settings        string
	Secrets         string
}

// RowReference names a topic level that still uses a row.
type RowReference struct {
	Topic    string
	Severity string
	Level    int
}

// InUseError is returned when a referenced row cannot be deleted.
type InUseError struct {
	References []RowReference
}

func (e *InUseError) Error() string {
	return "row is still referenced"
}

func nowStamp() string {
	return time.Now().UTC().Format(time.RFC3339Nano)
}

func parseStamp(value string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		t, _ = time.Parse(time.RFC3339, value)
	}
	return t
}

func emptyJSON(value string) string {
	if value == "" {
		return "{}"
	}
	return value
}

// CreateKindRow inserts a target, source, or ack source.
func (s *Store) CreateKindRow(table string, row KindRow) (*KindRow, error) {
	if err := validateRowTable(table); err != nil {
		return nil, err
	}
	if row.Kind == "" || row.Name == "" {
		return nil, fmt.Errorf("create row: kind and name are required")
	}
	now := nowStamp()
	if row.SettingsVersion == 0 {
		row.SettingsVersion = 1
	}
	res, err := s.db.Exec(`
		INSERT INTO `+table+` (kind, name, enabled, created_at, updated_at, settings_version, settings, secrets)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`, row.Kind, row.Name, boolToInt(row.Enabled), now, now, row.SettingsVersion, emptyJSON(row.Settings), emptyJSON(row.Secrets))
	if err != nil {
		return nil, fmt.Errorf("create row: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, fmt.Errorf("create row: %w", err)
	}
	return s.GetKindRow(table, id)
}

// GetKindRow returns one row by id.
func (s *Store) GetKindRow(table string, id int64) (*KindRow, error) {
	if err := validateRowTable(table); err != nil {
		return nil, err
	}
	row, err := scanKindRow(s.db.QueryRow(`
		SELECT id, kind, name, enabled, created_at, updated_at, settings_version, settings, secrets
		FROM `+table+` WHERE id = ?
	`, id))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get row: %w", err)
	}
	return row, nil
}

// GetKindRowByName returns one row by kind and name.
func (s *Store) GetKindRowByName(table, kindName, name string) (*KindRow, error) {
	if err := validateRowTable(table); err != nil {
		return nil, err
	}
	row, err := scanKindRow(s.db.QueryRow(`
		SELECT id, kind, name, enabled, created_at, updated_at, settings_version, settings, secrets
		FROM `+table+` WHERE kind = ? AND name = ?
	`, kindName, name))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get row: %w", err)
	}
	return row, nil
}

// ListKindRows returns rows, optionally filtered by kind.
func (s *Store) ListKindRows(table, kindName string) ([]KindRow, error) {
	if err := validateRowTable(table); err != nil {
		return nil, err
	}
	query := `
		SELECT id, kind, name, enabled, created_at, updated_at, settings_version, settings, secrets
		FROM ` + table
	args := []any{}
	if kindName != "" {
		query += ` WHERE kind = ?`
		args = append(args, kindName)
	}
	query += ` ORDER BY kind, name`
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("list rows: %w", err)
	}
	defer rows.Close()
	var out []KindRow
	for rows.Next() {
		row, err := scanKindRow(rows)
		if err != nil {
			return nil, fmt.Errorf("list rows: %w", err)
		}
		out = append(out, *row)
	}
	if out == nil {
		out = []KindRow{}
	}
	return out, rows.Err()
}

// SaveKindRow replaces one row's mutable fields.
func (s *Store) SaveKindRow(table string, row KindRow) error {
	if err := validateRowTable(table); err != nil {
		return err
	}
	res, err := s.db.Exec(`
		UPDATE `+table+`
		SET name = ?, enabled = ?, updated_at = ?, settings_version = ?, settings = ?, secrets = ?
		WHERE id = ?
	`, row.Name, boolToInt(row.Enabled), nowStamp(), row.SettingsVersion, emptyJSON(row.Settings), emptyJSON(row.Secrets), row.ID)
	if err != nil {
		return fmt.Errorf("save row: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("save row: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("save row: %d not found", row.ID)
	}
	return nil
}

// DeleteKindRow deletes a row that is not referenced by a topic level.
func (s *Store) DeleteKindRow(table string, id int64) error {
	refs, err := s.KindRowReferences(table, id)
	if err != nil {
		return err
	}
	if len(refs) > 0 {
		return &InUseError{References: refs}
	}
	row, err := s.GetKindRow(table, id)
	if err != nil {
		return err
	}
	if row == nil {
		return fmt.Errorf("delete row: %d not found", id)
	}
	if table == RowTableTargets {
		if err := s.dropTargetWork(row.Kind, row.Name); err != nil {
			return err
		}
	}
	if _, err := s.db.Exec(`DELETE FROM `+table+` WHERE id = ?`, id); err != nil {
		return fmt.Errorf("delete row: %w", err)
	}
	return nil
}

// KindRowReferences returns topic levels that still use the row.
func (s *Store) KindRowReferences(table string, id int64) ([]RowReference, error) {
	var query string
	switch table {
	case RowTableTargets:
		query = `SELECT topic, severity, level FROM level_targets WHERE target_id = ? ORDER BY topic, severity, level`
	case RowTableAckSources:
		query = `SELECT topic, severity, level FROM level_ack_sources WHERE ack_source_id = ? ORDER BY topic, severity, level`
	case RowTableSources:
		return nil, nil
	default:
		return nil, fmt.Errorf("unknown row table %s", table)
	}
	rows, err := s.db.Query(query, id)
	if err != nil {
		return nil, fmt.Errorf("row references: %w", err)
	}
	defer rows.Close()
	var out []RowReference
	for rows.Next() {
		var ref RowReference
		if err := rows.Scan(&ref.Topic, &ref.Severity, &ref.Level); err != nil {
			return nil, fmt.Errorf("row references: %w", err)
		}
		out = append(out, ref)
	}
	return out, rows.Err()
}

// EnsureKindRow creates a missing kind+name row and returns it.
func (s *Store) EnsureKindRow(table, kindName, name string) (*KindRow, error) {
	got, err := s.GetKindRowByName(table, kindName, name)
	if err != nil {
		return nil, err
	}
	if got != nil {
		return got, nil
	}
	return s.CreateKindRow(table, KindRow{Kind: kindName, Name: name, Enabled: true, Settings: "{}", Secrets: "{}"})
}

// GetKindSettings returns stored settings for a kind.
func (s *Store) GetKindSettings(kindName string) (*KindSettings, error) {
	var item KindSettings
	err := s.db.QueryRow(`
		SELECT kind, settings_version, settings, secrets FROM kind_settings WHERE kind = ?
	`, kindName).Scan(&item.Kind, &item.SettingsVersion, &item.Settings, &item.Secrets)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get kind settings: %w", err)
	}
	return &item, nil
}

// SaveKindSettings inserts or replaces kind settings.
func (s *Store) SaveKindSettings(item KindSettings) error {
	if item.Kind == "" {
		return fmt.Errorf("save kind settings: kind is required")
	}
	if item.SettingsVersion == 0 {
		item.SettingsVersion = 1
	}
	_, err := s.db.Exec(`
		INSERT INTO kind_settings (kind, settings_version, settings, secrets)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(kind) DO UPDATE SET
			settings_version = excluded.settings_version,
			settings = excluded.settings,
			secrets = excluded.secrets
	`, item.Kind, item.SettingsVersion, emptyJSON(item.Settings), emptyJSON(item.Secrets))
	if err != nil {
		return fmt.Errorf("save kind settings: %w", err)
	}
	return nil
}

// ListKindSettings returns every stored kind settings row.
func (s *Store) ListKindSettings() ([]KindSettings, error) {
	rows, err := s.db.Query(`SELECT kind, settings_version, settings, secrets FROM kind_settings ORDER BY kind`)
	if err != nil {
		return nil, fmt.Errorf("list kind settings: %w", err)
	}
	defer rows.Close()
	var out []KindSettings
	for rows.Next() {
		var item KindSettings
		if err := rows.Scan(&item.Kind, &item.SettingsVersion, &item.Settings, &item.Secrets); err != nil {
			return nil, fmt.Errorf("list kind settings: %w", err)
		}
		out = append(out, item)
	}
	if out == nil {
		out = []KindSettings{}
	}
	return out, rows.Err()
}

func (s *Store) dropTargetWork(kindName, name string) error {
	stmts := []string{
		`DELETE FROM scheduled_messages WHERE adapter = ? AND target = ?`,
		`DELETE FROM outbox WHERE adapter = ? AND target = ?`,
		`DELETE FROM held_messages WHERE adapter = ? AND target = ?`,
		`DELETE FROM action_tokens WHERE adapter = ? AND target = ?`,
	}
	for _, stmt := range stmts {
		if _, err := s.db.Exec(stmt, kindName, name); err != nil {
			return fmt.Errorf("delete target work: %w", err)
		}
	}
	return nil
}

func validateRowTable(table string) error {
	switch table {
	case RowTableTargets, RowTableSources, RowTableAckSources:
		return nil
	default:
		return fmt.Errorf("unknown row table %s", table)
	}
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanKindRow(scanner rowScanner) (*KindRow, error) {
	var row KindRow
	var enabled int
	var created, updated string
	if err := scanner.Scan(&row.ID, &row.Kind, &row.Name, &enabled, &created, &updated, &row.SettingsVersion, &row.Settings, &row.Secrets); err != nil {
		return nil, err
	}
	row.Enabled = enabled != 0
	row.CreatedAt = parseStamp(created)
	row.UpdatedAt = parseStamp(updated)
	return &row, nil
}

// DecodeJSONMap parses a stored JSON object.
func DecodeJSONMap(raw string) (map[string]any, error) {
	if raw == "" {
		return map[string]any{}, nil
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = map[string]any{}
	}
	return out, nil
}
