package storage

import (
	"database/sql"
	"fmt"
)

func applyCurrentSchema(db *sql.DB, version int) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	for _, stmt := range currentSchemaStatements() {
		if _, err := tx.Exec(stmt); err != nil {
			return err
		}
	}
	for _, stmt := range currentIndexStatements() {
		if _, err := tx.Exec(stmt); err != nil {
			return err
		}
	}
	if err := recordSchemaVersion(tx, version); err != nil {
		return err
	}
	return tx.Commit()
}

func currentSchemaStatements() []string {
	return []string{
		`CREATE TABLE schema_version (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			version INTEGER NOT NULL
		)`,
		`CREATE TABLE cases (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			source TEXT NOT NULL,
			subject TEXT NOT NULL,
			topic TEXT NOT NULL DEFAULT '',
			severity TEXT NOT NULL,
			escalation_level INTEGER NOT NULL,
			next_escalation_at TEXT,
			started_at TEXT NOT NULL,
			notice_id TEXT NOT NULL DEFAULT '',
			"time" TEXT,
			received_at TEXT,
			title TEXT NOT NULL DEFAULT '',
			body TEXT NOT NULL DEFAULT '',
			UNIQUE (source, subject)
		)`,
		`CREATE TABLE scheduled_messages (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			case_id INTEGER REFERENCES cases(id),
			due_at TEXT NOT NULL,
			resolution_notice INTEGER NOT NULL DEFAULT 0,
			adapter TEXT NOT NULL DEFAULT '',
			target TEXT NOT NULL DEFAULT '',
			notice_id TEXT NOT NULL DEFAULT '',
			source TEXT NOT NULL DEFAULT '',
			subject TEXT NOT NULL DEFAULT '',
			topic TEXT NOT NULL DEFAULT '',
			severity TEXT NOT NULL DEFAULT '',
			"time" TEXT,
			received_at TEXT,
			title TEXT NOT NULL DEFAULT '',
			body TEXT NOT NULL DEFAULT '',
			kind TEXT NOT NULL DEFAULT 'notice',
			digest TEXT
		)`,
		`CREATE TABLE outbox (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			case_id INTEGER REFERENCES cases(id),
			next_attempt_at TEXT NOT NULL,
			resolution_notice INTEGER NOT NULL DEFAULT 0,
			adapter TEXT NOT NULL DEFAULT '',
			target TEXT NOT NULL DEFAULT '',
			first_attempt_at TEXT,
			attempt_count INTEGER NOT NULL DEFAULT 0,
			notice_id TEXT NOT NULL DEFAULT '',
			source TEXT NOT NULL DEFAULT '',
			subject TEXT NOT NULL DEFAULT '',
			topic TEXT NOT NULL DEFAULT '',
			severity TEXT NOT NULL DEFAULT '',
			"time" TEXT,
			received_at TEXT,
			title TEXT NOT NULL DEFAULT '',
			body TEXT NOT NULL DEFAULT '',
			kind TEXT NOT NULL DEFAULT 'notice',
			digest TEXT
		)`,
		`CREATE TABLE routing_rules (
			topic TEXT NOT NULL,
			severity TEXT NOT NULL,
			one_time INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (topic, severity)
		)`,
		`CREATE TABLE escalation_levels (
			topic TEXT NOT NULL,
			severity TEXT NOT NULL,
			level INTEGER NOT NULL CHECK (level >= 0 AND level <= 255),
			duration_seconds INTEGER,
			skip_cross_topic INTEGER NOT NULL DEFAULT 0,
			ack_timeout_seconds INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (topic, severity, level)
		)`,
		`CREATE TABLE targets (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			kind TEXT NOT NULL,
			name TEXT NOT NULL,
			enabled INTEGER NOT NULL DEFAULT 1,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			settings_version INTEGER NOT NULL DEFAULT 1,
			settings TEXT NOT NULL DEFAULT '{}',
			secrets TEXT NOT NULL DEFAULT '{}',
			consolidation_quantity INTEGER,
			consolidation_period_seconds INTEGER,
			dead INTEGER NOT NULL DEFAULT 0,
			UNIQUE (kind, name)
		)`,
		`CREATE TABLE sources (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			kind TEXT NOT NULL,
			name TEXT NOT NULL,
			enabled INTEGER NOT NULL DEFAULT 1,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			settings_version INTEGER NOT NULL DEFAULT 1,
			settings TEXT NOT NULL DEFAULT '{}',
			secrets TEXT NOT NULL DEFAULT '{}',
			UNIQUE (kind, name)
		)`,
		`CREATE TABLE ack_sources (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			kind TEXT NOT NULL,
			name TEXT NOT NULL,
			enabled INTEGER NOT NULL DEFAULT 1,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			settings_version INTEGER NOT NULL DEFAULT 1,
			settings TEXT NOT NULL DEFAULT '{}',
			secrets TEXT NOT NULL DEFAULT '{}',
			UNIQUE (kind, name)
		)`,
		`CREATE TABLE kind_settings (
			kind TEXT PRIMARY KEY,
			settings_version INTEGER NOT NULL DEFAULT 1,
			settings TEXT NOT NULL DEFAULT '{}',
			secrets TEXT NOT NULL DEFAULT '{}'
		)`,
		`CREATE TABLE level_ack_sources (
			topic TEXT NOT NULL,
			severity TEXT NOT NULL,
			level INTEGER NOT NULL,
			ack_source_id INTEGER NOT NULL REFERENCES ack_sources(id),
			PRIMARY KEY (topic, severity, level, ack_source_id)
		)`,
		`CREATE TABLE level_targets (
			topic TEXT NOT NULL,
			severity TEXT NOT NULL,
			level INTEGER NOT NULL,
			target_id INTEGER NOT NULL REFERENCES targets(id),
			repeat_seconds INTEGER,
			resolution_notice INTEGER NOT NULL DEFAULT 0,
			consolidation_quantity INTEGER,
			consolidation_period_seconds INTEGER,
			PRIMARY KEY (topic, severity, level, target_id)
		)`,
		`CREATE TABLE mute_rules (
			topic TEXT NOT NULL,
			severity TEXT NOT NULL,
			level INTEGER NOT NULL,
			target_id INTEGER NOT NULL REFERENCES targets(id),
			position INTEGER NOT NULL,
			days TEXT,
			start_time TEXT,
			end_time TEXT,
			date TEXT,
			from_at TEXT,
			until_at TEXT,
			PRIMARY KEY (topic, severity, level, target_id, position)
		)`,
		`CREATE TABLE case_acks (
			case_id INTEGER NOT NULL REFERENCES cases(id),
			adapter TEXT NOT NULL,
			target TEXT NOT NULL,
			acked_at TEXT NOT NULL,
			PRIMARY KEY (case_id, adapter, target)
		)`,
		`CREATE TABLE held_messages (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			case_id INTEGER REFERENCES cases(id),
			adapter TEXT NOT NULL,
			target TEXT NOT NULL,
			window_ends_at TEXT NOT NULL,
			held_at TEXT NOT NULL,
			resolution_notice INTEGER NOT NULL DEFAULT 0,
			notice_id TEXT NOT NULL DEFAULT '',
			source TEXT NOT NULL DEFAULT '',
			subject TEXT NOT NULL DEFAULT '',
			topic TEXT NOT NULL DEFAULT '',
			severity TEXT NOT NULL DEFAULT '',
			"time" TEXT,
			received_at TEXT,
			title TEXT NOT NULL DEFAULT '',
			body TEXT NOT NULL DEFAULT '',
			kind TEXT NOT NULL DEFAULT 'notice',
			digest TEXT
		)`,
		`CREATE TABLE action_tokens (
			token_hash TEXT PRIMARY KEY,
			salt TEXT NOT NULL,
			case_id INTEGER NOT NULL REFERENCES cases(id),
			adapter TEXT NOT NULL,
			target TEXT NOT NULL,
			action_kind TEXT NOT NULL,
			created_at TEXT NOT NULL
		)`,
		`CREATE TABLE settings (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL
		)`,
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
}

func currentIndexStatements() []string {
	return []string{
		`CREATE INDEX IF NOT EXISTS scheduled_messages_due_at ON scheduled_messages (due_at)`,
		`CREATE INDEX IF NOT EXISTS cases_next_escalation_at ON cases (next_escalation_at)`,
		`CREATE INDEX IF NOT EXISTS action_tokens_case_id ON action_tokens (case_id)`,
		`CREATE INDEX IF NOT EXISTS action_tokens_target ON action_tokens (adapter, target)`,
		`CREATE INDEX IF NOT EXISTS action_tokens_retention ON action_tokens (case_id, adapter, target, action_kind, created_at)`,
		`CREATE INDEX IF NOT EXISTS input_log_received_at_id ON input_log (received_at, id)`,
		`CREATE INDEX IF NOT EXISTS output_log_recorded_at_id ON output_log (recorded_at, id)`,
	}
}

func applyCurrentIndexes(db *sql.DB) error {
	for _, stmt := range currentIndexStatements() {
		if _, err := db.Exec(stmt); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) prepareLaunch() error {
	fresh, err := databaseIsFresh(s.db)
	if err != nil {
		return fmt.Errorf("schema validation failed: %w", err)
	}
	if fresh {
		if err := applyCurrentSchema(s.db, CurrentSchemaVersion); err != nil {
			return fmt.Errorf("schema application failed: %w", err)
		}
		if err := s.ValidateSchema(); err != nil {
			return fmt.Errorf("schema validation failed: %w", err)
		}
		return nil
	}

	version, err := s.SchemaVersion()
	if err != nil {
		return fmt.Errorf("schema validation failed: %w", err)
	}
	if version != CurrentSchemaVersion {
		return fmt.Errorf("database schema version %d is not the current schema version %d", version, CurrentSchemaVersion)
	}
	if err := s.ValidateSchema(); err != nil {
		return fmt.Errorf("schema validation failed: %w", err)
	}
	if err := applyCurrentIndexes(s.db); err != nil {
		return fmt.Errorf("schema index application failed: %w", err)
	}
	return nil
}

func databaseIsFresh(db *sql.DB) (bool, error) {
	version, err := readSchemaVersion(db)
	if err != nil {
		return false, err
	}
	tables, err := userTables(db)
	if err != nil {
		return false, err
	}
	return version == 0 && len(tables) == 0, nil
}

func openSQLite(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, err
	}
	if _, err := db.Exec(`PRAGMA foreign_keys = ON`); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}
