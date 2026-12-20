package storage

import (
	"database/sql"
	"fmt"
)

type migration struct {
	version int
	apply   func(tx *sql.Tx) error
}

// migrations is ordered by version. Each later storage step appends the next
// version so schema changes stay additive.
var migrations = []migration{
	{version: 1, apply: migrateV1},
	{version: 2, apply: migrateV2},
	{version: 3, apply: migrateV3},
	{version: 4, apply: migrateV4},
	{version: 5, apply: migrateV5},
	{version: 6, apply: migrateV6},
}

func migrateV1(tx *sql.Tx) error {
	_, err := tx.Exec(`
		CREATE TABLE schema_version (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			version INTEGER NOT NULL
		)`)
	return err
}

func migrateV2(tx *sql.Tx) error {
	_, err := tx.Exec(`
		CREATE TABLE cases (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			source TEXT NOT NULL,
			subject TEXT NOT NULL,
			severity TEXT NOT NULL,
			escalation_level INTEGER NOT NULL,
			next_escalation_at TEXT,
			started_at TEXT NOT NULL,
			UNIQUE (source, subject)
		)`)
	return err
}

func migrateV3(tx *sql.Tx) error {
	if _, err := tx.Exec(`
		CREATE TABLE scheduled_messages (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			case_id INTEGER REFERENCES cases(id),
			due_at TEXT NOT NULL,
			payload TEXT NOT NULL
		)`); err != nil {
		return err
	}
	_, err := tx.Exec(`
		CREATE TABLE outbox (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			case_id INTEGER REFERENCES cases(id),
			next_attempt_at TEXT NOT NULL,
			payload TEXT NOT NULL
		)`)
	return err
}

func migrateV4(tx *sql.Tx) error {
	stmts := []string{
		`CREATE TABLE topic_configuration (
			topic TEXT PRIMARY KEY,
			configuration TEXT NOT NULL,
			escalations TEXT NOT NULL,
			ack_limits TEXT NOT NULL
		)`,
		`CREATE TABLE mute_schedules (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			topic TEXT NOT NULL,
			target TEXT NOT NULL,
			schedule TEXT NOT NULL
		)`,
		`CREATE TABLE routing_rules (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			rule TEXT NOT NULL
		)`,
		`CREATE TABLE targets (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			definition TEXT NOT NULL
		)`,
	}
	for _, stmt := range stmts {
		if _, err := tx.Exec(stmt); err != nil {
			return err
		}
	}
	return nil
}

func migrateV5(tx *sql.Tx) error {
	stmts := []string{
		`CREATE TABLE influent_channels (
			name TEXT PRIMARY KEY,
			settings TEXT NOT NULL,
			blob_version INTEGER NOT NULL
		)`,
		`CREATE TABLE effluent_channels (
			name TEXT PRIMARY KEY,
			settings TEXT NOT NULL,
			blob_version INTEGER NOT NULL
		)`,
		`CREATE TABLE settings (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL
		)`,
	}
	for _, stmt := range stmts {
		if _, err := tx.Exec(stmt); err != nil {
			return err
		}
	}
	return nil
}

func migrateV6(tx *sql.Tx) error {
	stmts := []string{
		`CREATE TABLE input_log (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			received_at TEXT NOT NULL,
			payload TEXT NOT NULL
		)`,
		`CREATE TABLE output_log (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			recorded_at TEXT NOT NULL,
			case_id INTEGER,
			target TEXT NOT NULL,
			escalation_level INTEGER NOT NULL,
			result TEXT NOT NULL,
			receipt TEXT
		)`,
	}
	for _, stmt := range stmts {
		if _, err := tx.Exec(stmt); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) migrateOnLaunch() error {
	version, err := s.SchemaVersion()
	if err != nil {
		return fmt.Errorf("schema validation failed: %w", err)
	}
	if err := s.ValidateSchema(); err != nil {
		return fmt.Errorf("schema validation failed: %w", err)
	}
	if version == CurrentSchemaVersion {
		return nil
	}
	if err := s.AttemptMigration(); err != nil {
		return fmt.Errorf("schema migration failed: %w", err)
	}
	if err := s.ValidateSchema(); err != nil {
		return fmt.Errorf("schema validation failed: %w", err)
	}
	got, err := s.SchemaVersion()
	if err != nil {
		return fmt.Errorf("schema validation failed: %w", err)
	}
	if got != CurrentSchemaVersion {
		return fmt.Errorf("schema migration failed: reached version %d, want %d", got, CurrentSchemaVersion)
	}
	return nil
}

// AttemptMigration applies pending migrations in order and records the schema
// version after each successful step.
func (s *Store) AttemptMigration() error {
	version, err := s.SchemaVersion()
	if err != nil {
		return err
	}
	if version > CurrentSchemaVersion {
		return fmt.Errorf("database schema version %d is newer than this build (%d)", version, CurrentSchemaVersion)
	}

	for _, m := range migrations {
		if m.version <= version {
			continue
		}
		if m.version != version+1 {
			return fmt.Errorf("missing migration from version %d to %d", version, m.version)
		}
		if err := applyMigration(s.db, m); err != nil {
			return err
		}
		version = m.version
	}
	if version != CurrentSchemaVersion {
		return fmt.Errorf("no migration path from version %d to %d", version, CurrentSchemaVersion)
	}
	return nil
}

func applyMigration(db *sql.DB, m migration) error {
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("migration to version %d: %w", m.version, err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := m.apply(tx); err != nil {
		return fmt.Errorf("migration to version %d: %w", m.version, err)
	}
	if err := recordSchemaVersion(tx, m.version); err != nil {
		return fmt.Errorf("migration to version %d: %w", m.version, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("migration to version %d: %w", m.version, err)
	}
	return nil
}
