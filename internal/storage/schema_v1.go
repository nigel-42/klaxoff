package storage

import "database/sql"

// schemaV1Statements is the previous consolidated schema, used to build
// databases that must migrate to the current version.
func schemaV1Statements() []string {
	return []string{
		`CREATE TABLE schema_version (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			version INTEGER NOT NULL
		)`,
		`CREATE TABLE cases (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			source TEXT NOT NULL,
			subject TEXT NOT NULL,
			severity TEXT NOT NULL,
			escalation_level INTEGER NOT NULL,
			next_escalation_at TEXT,
			started_at TEXT NOT NULL,
			UNIQUE (source, subject)
		)`,
		`CREATE TABLE scheduled_messages (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			case_id INTEGER REFERENCES cases(id),
			due_at TEXT NOT NULL,
			payload TEXT NOT NULL,
			resolution_notice INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE TABLE outbox (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			case_id INTEGER REFERENCES cases(id),
			next_attempt_at TEXT NOT NULL,
			payload TEXT NOT NULL,
			resolution_notice INTEGER NOT NULL DEFAULT 0
		)`,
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
		`CREATE TABLE influent_adapter_config (
			name TEXT PRIMARY KEY,
			settings TEXT NOT NULL,
			blob_version INTEGER NOT NULL
		)`,
		`CREATE TABLE effluent_adapter_config (
			name TEXT PRIMARY KEY,
			settings TEXT NOT NULL,
			blob_version INTEGER NOT NULL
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
		`INSERT INTO schema_version (id, version) VALUES (1, 1)`,
	}
}

func applySchemaV1(db *sql.DB) error {
	for _, stmt := range schemaV1Statements() {
		if _, err := db.Exec(stmt); err != nil {
			return err
		}
	}
	return nil
}
