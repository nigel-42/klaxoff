package storage

import "database/sql"

// schemaV4Statements is the previous outbound-index schema, used to build
// databases that must migrate to the current version.
func schemaV4Statements() []string {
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
			UNIQUE (source, subject)
		)`,
		`CREATE TABLE scheduled_messages (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			case_id INTEGER REFERENCES cases(id),
			due_at TEXT NOT NULL,
			payload TEXT NOT NULL,
			resolution_notice INTEGER NOT NULL DEFAULT 0,
			adapter TEXT NOT NULL DEFAULT '',
			target TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE TABLE outbox (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			case_id INTEGER REFERENCES cases(id),
			next_attempt_at TEXT NOT NULL,
			payload TEXT NOT NULL,
			resolution_notice INTEGER NOT NULL DEFAULT 0,
			adapter TEXT NOT NULL DEFAULT '',
			target TEXT NOT NULL DEFAULT ''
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
			PRIMARY KEY (topic, severity, level)
		)`,
		`CREATE TABLE level_targets (
			topic TEXT NOT NULL,
			severity TEXT NOT NULL,
			level INTEGER NOT NULL,
			adapter TEXT NOT NULL,
			target TEXT NOT NULL,
			repeat_seconds INTEGER,
			ack_timeout_seconds INTEGER NOT NULL DEFAULT 0,
			resolution_notice INTEGER NOT NULL DEFAULT 0,
			consolidation_quantity INTEGER,
			consolidation_period_seconds INTEGER,
			PRIMARY KEY (topic, severity, level, adapter, target)
		)`,
		`CREATE TABLE mute_rules (
			topic TEXT NOT NULL,
			severity TEXT NOT NULL,
			level INTEGER NOT NULL,
			adapter TEXT NOT NULL,
			target TEXT NOT NULL,
			position INTEGER NOT NULL,
			days TEXT,
			start_time TEXT,
			end_time TEXT,
			date TEXT,
			from_at TEXT,
			until_at TEXT,
			PRIMARY KEY (topic, severity, level, adapter, target, position)
		)`,
		`CREATE TABLE targets (
			adapter TEXT NOT NULL,
			name TEXT NOT NULL,
			consolidation_quantity INTEGER,
			consolidation_period_seconds INTEGER,
			dead INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (adapter, name)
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
			payload TEXT NOT NULL,
			window_ends_at TEXT NOT NULL,
			held_at TEXT NOT NULL,
			resolution_notice INTEGER NOT NULL DEFAULT 0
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
		`CREATE INDEX scheduled_messages_due_at ON scheduled_messages (due_at)`,
		`CREATE INDEX cases_next_escalation_at ON cases (next_escalation_at)`,
		`INSERT INTO schema_version (id, version) VALUES (1, 4)`,
	}
}

func applySchemaV4(db *sql.DB) error {
	for _, stmt := range schemaV4Statements() {
		if _, err := db.Exec(stmt); err != nil {
			return err
		}
	}
	return nil
}
