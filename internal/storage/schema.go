package storage

import (
	"database/sql"
	"fmt"
	"strings"
)

// CurrentSchemaVersion is the schema version this build migrates to.
const CurrentSchemaVersion = 6

type tableSchema struct {
	name    string
	columns []string
}

// expectedSchema lists the tables and columns required at each schema version.
// Later migrations append to this map so validation stays aligned with the
// recorded version.
var expectedSchema = map[int][]tableSchema{
	1: {
		{name: "schema_version", columns: []string{"id", "version"}},
	},
	2: {
		{name: "schema_version", columns: []string{"id", "version"}},
		{name: "cases", columns: []string{
			"id", "source", "subject", "severity",
			"escalation_level", "next_escalation_at", "started_at",
		}},
	},
	3: {
		{name: "schema_version", columns: []string{"id", "version"}},
		{name: "cases", columns: []string{
			"id", "source", "subject", "severity",
			"escalation_level", "next_escalation_at", "started_at",
		}},
		{name: "scheduled_messages", columns: []string{
			"id", "case_id", "due_at", "payload",
		}},
		{name: "outbox", columns: []string{
			"id", "case_id", "next_attempt_at", "payload",
		}},
	},
	4: {
		{name: "schema_version", columns: []string{"id", "version"}},
		{name: "cases", columns: []string{
			"id", "source", "subject", "severity",
			"escalation_level", "next_escalation_at", "started_at",
		}},
		{name: "scheduled_messages", columns: []string{
			"id", "case_id", "due_at", "payload",
		}},
		{name: "outbox", columns: []string{
			"id", "case_id", "next_attempt_at", "payload",
		}},
		{name: "topic_configuration", columns: []string{
			"topic", "configuration", "escalations", "ack_limits",
		}},
		{name: "mute_schedules", columns: []string{
			"id", "topic", "target", "schedule",
		}},
		{name: "routing_rules", columns: []string{
			"id", "rule",
		}},
		{name: "targets", columns: []string{
			"id", "definition",
		}},
	},
	5: {
		{name: "schema_version", columns: []string{"id", "version"}},
		{name: "cases", columns: []string{
			"id", "source", "subject", "severity",
			"escalation_level", "next_escalation_at", "started_at",
		}},
		{name: "scheduled_messages", columns: []string{
			"id", "case_id", "due_at", "payload",
		}},
		{name: "outbox", columns: []string{
			"id", "case_id", "next_attempt_at", "payload",
		}},
		{name: "topic_configuration", columns: []string{
			"topic", "configuration", "escalations", "ack_limits",
		}},
		{name: "mute_schedules", columns: []string{
			"id", "topic", "target", "schedule",
		}},
		{name: "routing_rules", columns: []string{
			"id", "rule",
		}},
		{name: "targets", columns: []string{
			"id", "definition",
		}},
		{name: "influent_channels", columns: []string{
			"name", "settings", "blob_version",
		}},
		{name: "effluent_channels", columns: []string{
			"name", "settings", "blob_version",
		}},
		{name: "settings", columns: []string{
			"key", "value",
		}},
	},
	6: {
		{name: "schema_version", columns: []string{"id", "version"}},
		{name: "cases", columns: []string{
			"id", "source", "subject", "severity",
			"escalation_level", "next_escalation_at", "started_at",
		}},
		{name: "scheduled_messages", columns: []string{
			"id", "case_id", "due_at", "payload",
		}},
		{name: "outbox", columns: []string{
			"id", "case_id", "next_attempt_at", "payload",
		}},
		{name: "topic_configuration", columns: []string{
			"topic", "configuration", "escalations", "ack_limits",
		}},
		{name: "mute_schedules", columns: []string{
			"id", "topic", "target", "schedule",
		}},
		{name: "routing_rules", columns: []string{
			"id", "rule",
		}},
		{name: "targets", columns: []string{
			"id", "definition",
		}},
		{name: "influent_channels", columns: []string{
			"name", "settings", "blob_version",
		}},
		{name: "effluent_channels", columns: []string{
			"name", "settings", "blob_version",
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
	},
}

// SchemaVersion reads the recorded schema version. A database that has not
// been migrated yet reports version 0.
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

// RecordSchemaVersion stores the schema version after a migration.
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

// ValidateSchema checks that the database matches the schema expected for
// its recorded version.
func (s *Store) ValidateSchema() error {
	version, err := s.SchemaVersion()
	if err != nil {
		return fmt.Errorf("validate schema: %w", err)
	}
	return validateSchema(s.db, version)
}

func validateSchema(db *sql.DB, version int) error {
	if version == 0 {
		tables, err := userTables(db)
		if err != nil {
			return fmt.Errorf("validate schema: %w", err)
		}
		if len(tables) > 0 {
			return fmt.Errorf("validate schema: database has tables %s but no recorded schema version", strings.Join(tables, ", "))
		}
		return nil
	}
	if version > CurrentSchemaVersion {
		return fmt.Errorf("validate schema: database schema version %d is newer than this build (%d)", version, CurrentSchemaVersion)
	}
	if version < 0 {
		return fmt.Errorf("validate schema: invalid schema version %d", version)
	}

	want, ok := expectedSchema[version]
	if !ok {
		return fmt.Errorf("validate schema: no schema definition for version %d", version)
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
