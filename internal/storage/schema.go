package storage

import (
	"database/sql"
	"fmt"
	"strings"
)

// CurrentSchemaVersion is the current storage schema. Until Klaxoff 1.0,
// schema changes stay at version 1.
const CurrentSchemaVersion = 1

type tableSchema struct {
	name    string
	columns []string
}

// currentSchema is the expected schema for CurrentSchemaVersion.
var currentSchema = []tableSchema{
	{name: "schema_version", columns: []string{"id", "version"}},
	{name: "cases", columns: []string{
		"id", "source", "subject", "topic", "severity",
		"escalation_level", "next_escalation_at", "started_at",
		"notice_id", "time", "received_at", "title", "body",
	}},
	{name: "scheduled_messages", columns: []string{
		"id", "case_id", "due_at", "resolution_notice", "adapter", "target",
		"notice_id", "source", "subject", "topic", "severity",
		"time", "received_at", "title", "body", "kind", "digest",
	}},
	{name: "outbox", columns: []string{
		"id", "case_id", "next_attempt_at", "resolution_notice", "adapter", "target",
		"first_attempt_at", "attempt_count",
		"notice_id", "source", "subject", "topic", "severity",
		"time", "received_at", "title", "body", "kind", "digest",
	}},
	{name: "routing_rules", columns: []string{
		"topic", "severity", "one_time",
	}},
	{name: "escalation_levels", columns: []string{
		"topic", "severity", "level", "duration_seconds", "skip_cross_topic", "ack_timeout_seconds",
	}},
	{name: "level_ack_sources", columns: []string{
		"topic", "severity", "level", "ack_source_id",
	}},
	{name: "level_targets", columns: []string{
		"topic", "severity", "level", "target_id",
		"repeat_seconds", "resolution_notice",
		"consolidation_quantity", "consolidation_period_seconds",
	}},
	{name: "mute_rules", columns: []string{
		"topic", "severity", "level", "target_id", "position",
		"days", "start_time", "end_time", "date", "from_at", "until_at",
	}},
	{name: "targets", columns: []string{
		"id", "kind", "name", "enabled", "created_at", "updated_at",
		"settings_version", "settings", "secrets",
		"consolidation_quantity", "consolidation_period_seconds", "dead",
	}},
	{name: "case_acks", columns: []string{
		"case_id", "adapter", "target", "acked_at",
	}},
	{name: "held_messages", columns: []string{
		"id", "case_id", "adapter", "target", "window_ends_at", "held_at", "resolution_notice",
		"notice_id", "source", "subject", "topic", "severity",
		"time", "received_at", "title", "body", "kind", "digest",
	}},
	{name: "sources", columns: []string{
		"id", "kind", "name", "enabled", "created_at", "updated_at",
		"settings_version", "settings", "secrets",
	}},
	{name: "ack_sources", columns: []string{
		"id", "kind", "name", "enabled", "created_at", "updated_at",
		"settings_version", "settings", "secrets",
	}},
	{name: "kind_settings", columns: []string{
		"kind", "settings_version", "settings", "secrets",
	}},
	{name: "action_tokens", columns: []string{
		"token_hash", "salt", "case_id", "adapter", "target", "action_kind", "created_at",
	}},
	{name: "settings", columns: []string{
		"key", "value",
	}},
	{name: "input_log", columns: []string{
		"id", "received_at", "payload",
	}},
	{name: "output_log", columns: []string{
		"id", "recorded_at", "case_id", "target", "escalation_level", "result", "receipt",
	}},
}

// SchemaVersion reads the recorded schema version. A database with no
// recorded schema version reports 0.
func (s *Store) SchemaVersion() (int, error) {
	return readSchemaVersion(s.db)
}

func readSchemaVersion(db *sql.DB) (int, error) {
	exists, err := tableExists(db, "schema_version")
	if err != nil {
		return 0, fmt.Errorf("read schema version: %w", err)
	}
	if !exists {
		return 0, nil
	}

	var version int
	err = db.QueryRow(`SELECT version FROM schema_version WHERE id = 1`).Scan(&version)
	if err == sql.ErrNoRows {
		return 0, fmt.Errorf("read schema version: schema_version table has no recorded version")
	}
	if err != nil {
		return 0, fmt.Errorf("read schema version: %w", err)
	}
	return version, nil
}

// RecordSchemaVersion stores the schema version.
func (s *Store) RecordSchemaVersion(version int) error {
	return recordSchemaVersion(s.db, version)
}

func recordSchemaVersion(db execer, version int) error {
	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS schema_version (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			version INTEGER NOT NULL
		)`); err != nil {
		return fmt.Errorf("record schema version: %w", err)
	}
	if _, err := db.Exec(`
		INSERT INTO schema_version (id, version) VALUES (1, ?)
		ON CONFLICT(id) DO UPDATE SET version = excluded.version
	`, version); err != nil {
		return fmt.Errorf("record schema version: %w", err)
	}
	return nil
}

// ValidateSchema checks that the database matches the current schema.
func (s *Store) ValidateSchema() error {
	version, err := s.SchemaVersion()
	if err != nil {
		return fmt.Errorf("validate schema: %w", err)
	}
	if version != CurrentSchemaVersion {
		return fmt.Errorf("validate schema: database schema version %d does not match current version %d", version, CurrentSchemaVersion)
	}
	return validateSchema(s.db, version, currentSchema)
}

func validateSchema(db *sql.DB, version int, want []tableSchema) error {
	if version < 0 {
		return fmt.Errorf("validate schema: invalid schema version %d", version)
	}

	gotTables, err := userTables(db)
	if err != nil {
		return fmt.Errorf("validate schema: %w", err)
	}
	gotSet := make(map[string]struct{}, len(gotTables))
	for _, name := range gotTables {
		gotSet[name] = struct{}{}
	}

	wantSet := make(map[string]struct{}, len(want))
	for _, table := range want {
		wantSet[table.name] = struct{}{}
		if _, ok := gotSet[table.name]; !ok {
			return fmt.Errorf("validate schema: missing table %s for schema version %d", table.name, version)
		}
		cols, err := tableColumns(db, table.name)
		if err != nil {
			return fmt.Errorf("validate schema: %w", err)
		}
		colSet := make(map[string]struct{}, len(cols))
		for _, col := range cols {
			colSet[col] = struct{}{}
		}
		for _, col := range table.columns {
			if _, ok := colSet[col]; !ok {
				return fmt.Errorf("validate schema: table %s is missing column %s for schema version %d", table.name, col, version)
			}
		}
	}
	for _, name := range gotTables {
		if _, ok := wantSet[name]; !ok {
			return fmt.Errorf("validate schema: unexpected table %s for schema version %d", name, version)
		}
	}
	return nil
}

func tableExists(db *sql.DB, name string) (bool, error) {
	var found string
	err := db.QueryRow(`SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?`, name).Scan(&found)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

func userTables(db *sql.DB) ([]string, error) {
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, rows.Err()
}

func tableColumns(db *sql.DB, table string) ([]string, error) {
	rows, err := db.Query(`PRAGMA table_info(` + quoteIdent(table) + `)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var cols []string
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return nil, err
		}
		cols = append(cols, name)
	}
	return cols, rows.Err()
}

func quoteIdent(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

type execer interface {
	Exec(query string, args ...any) (sql.Result, error)
}
