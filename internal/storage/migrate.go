package storage

import (
	"database/sql"
	"fmt"
	"io"
	"os"
	"strings"
)

// etlFunc upgrades a database from sourceVersion to the target schema.
// The current schema owns one ETL function, which chooses the upgrade path
// from the database's source version.
type etlFunc func(db *sql.DB, sourceVersion int) error

func currentETL(db *sql.DB, sourceVersion int) error {
	switch sourceVersion {
	case 1:
		if err := migrateV1ToV2(db); err != nil {
			return err
		}
		if err := migrateV2ToV3(db); err != nil {
			return err
		}
		if err := migrateV3ToV4(db); err != nil {
			return err
		}
		return migrateV4ToV5(db)
	case 2:
		if err := migrateV2ToV3(db); err != nil {
			return err
		}
		if err := migrateV3ToV4(db); err != nil {
			return err
		}
		return migrateV4ToV5(db)
	case 3:
		if err := migrateV3ToV4(db); err != nil {
			return err
		}
		return migrateV4ToV5(db)
	case 4:
		return migrateV4ToV5(db)
	default:
		return fmt.Errorf("no ETL path from schema version %d to current version %d", sourceVersion, CurrentSchemaVersion)
	}
}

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

func v2ReplacementStatements() []string {
	want := map[string]struct{}{
		"cases":              {},
		"scheduled_messages": {},
		"outbox":             {},
		"routing_rules":      {},
		"escalation_levels":  {},
		"level_targets":      {},
		"mute_rules":         {},
		"targets":            {},
		"case_acks":          {},
		"held_messages":      {},
	}
	var out []string
	for _, stmt := range currentSchemaStatements() {
		for name := range want {
			if strings.Contains(stmt, "CREATE TABLE "+name+" ") {
				out = append(out, stmt)
				break
			}
		}
	}
	return out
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
			target TEXT NOT NULL DEFAULT '',
			first_attempt_at TEXT,
			attempt_count INTEGER NOT NULL DEFAULT 0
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
	}
}

func currentIndexStatements() []string {
	return []string{
		`CREATE INDEX IF NOT EXISTS scheduled_messages_due_at ON scheduled_messages (due_at)`,
		`CREATE INDEX IF NOT EXISTS cases_next_escalation_at ON cases (next_escalation_at)`,
	}
}

func (s *Store) prepareLaunch() error {
	fresh, err := databaseIsFresh(s.db)
	if err != nil {
		return fmt.Errorf("schema validation failed: %w", err)
	}
	if fresh {
		if err := applyCurrentSchema(s.db, s.targetVersion); err != nil {
			return fmt.Errorf("schema migration failed: %w", err)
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
	if version > s.targetVersion {
		return fmt.Errorf("database schema version %d is newer than this build (%d)", version, s.targetVersion)
	}
	if version == s.targetVersion {
		if err := s.validateSameVersion(); err != nil {
			return fmt.Errorf("schema validation failed: %w", err)
		}
		return nil
	}
	return s.migrateOlderDatabase(version)
}

// validateSameVersion validates a database whose recorded schema version
// matches this build. A same-version database is validated before launch.
func (s *Store) validateSameVersion() error {
	return s.ValidateSchema()
}

func (s *Store) migrateOlderDatabase(sourceVersion int) error {
	tmpPath := s.path + ".migrate"
	if err := checkpointDatabase(s.db); err != nil {
		return migrationErrorf(tmpPath, s.path, "checkpoint original database: %w", err)
	}
	if err := s.Close(); err != nil {
		return migrationErrorf(tmpPath, s.path, "close original database: %w", err)
	}
	if err := requireNoSidecars(s.path); err != nil {
		return migrationErrorf(tmpPath, s.path, "%w", err)
	}

	if err := copyDatabaseFile(s.path, tmpPath); err != nil {
		_ = removeDatabaseFiles(tmpPath)
		return migrationErrorf(tmpPath, s.path, "copy temporary database: %w", err)
	}

	tmp, err := openSQLite(tmpPath)
	if err != nil {
		_ = removeDatabaseFiles(tmpPath)
		return migrationErrorf(tmpPath, s.path, "open temporary database: %w", err)
	}

	migrateErr := runETL(tmp, sourceVersion, s.targetVersion, s.expectedSchema, s.etl)
	if migrateErr != nil {
		_ = tmp.Close()
		_ = removeDatabaseFiles(tmpPath)
		return migrationErrorf(tmpPath, s.path, "%w", migrateErr)
	}
	if err := checkpointDatabase(tmp); err != nil {
		_ = tmp.Close()
		_ = removeDatabaseFiles(tmpPath)
		return migrationErrorf(tmpPath, s.path, "checkpoint temporary database: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = removeDatabaseFiles(tmpPath)
		return migrationErrorf(tmpPath, s.path, "close temporary database: %w", err)
	}
	if err := requireNoSidecars(tmpPath); err != nil {
		_ = removeDatabaseFiles(tmpPath)
		return migrationErrorf(tmpPath, s.path, "%w", err)
	}

	if err := replaceDatabaseFiles(tmpPath, s.path); err != nil {
		_ = removeDatabaseFiles(tmpPath)
		return migrationErrorf(tmpPath, s.path, "replace original database: %w", err)
	}

	db, err := openSQLite(s.path)
	if err != nil {
		return migrationErrorf(tmpPath, s.path, "reopen migrated database: %w", err)
	}
	s.db = db
	return nil
}

func migrationErrorf(tmpPath, origPath, format string, err error) error {
	return fmt.Errorf("schema migration failed for temporary database %s (original %s): "+format, append([]any{tmpPath, origPath}, err)...)
}

// AttemptMigration migrates an older database to the target schema on a
// temporary copy, validates that copy, and replaces the original only after
// validation passes.
func (s *Store) AttemptMigration() error {
	version, err := s.SchemaVersion()
	if err != nil {
		return err
	}
	if version > s.targetVersion {
		return fmt.Errorf("database schema version %d is newer than this build (%d)", version, s.targetVersion)
	}
	if version == s.targetVersion {
		return s.validateSameVersion()
	}
	return s.migrateOlderDatabase(version)
}

func runETL(db *sql.DB, sourceVersion, targetVersion int, expected []tableSchema, etl etlFunc) error {
	if etl == nil {
		return fmt.Errorf("missing ETL function for target version %d", targetVersion)
	}
	if err := etl(db, sourceVersion); err != nil {
		return err
	}
	if err := recordSchemaVersion(db, targetVersion); err != nil {
		return err
	}
	got, err := readSchemaVersion(db)
	if err != nil {
		return err
	}
	if got != targetVersion {
		return fmt.Errorf("ETL reached version %d, want %d", got, targetVersion)
	}
	if err := validateSchema(db, targetVersion, expected); err != nil {
		return err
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

func copyDatabaseFile(src, dst string) error {
	_ = removeDatabaseFiles(dst)
	return copyFile(src, dst)
}

// replaceDatabaseFiles renames the temporary database over the original.
// The original main file is never deleted first, so a failed rename leaves
// the original intact. Sidecars are removed only after both databases have
// been checkpointed and closed, so a stale WAL or journal cannot be applied
// to the replacement file.
func replaceDatabaseFiles(tmpPath, destPath string) error {
	if err := requireNoSidecars(tmpPath); err != nil {
		return err
	}
	if err := removeSidecars(destPath); err != nil {
		return err
	}
	if err := renameDatabaseFile(tmpPath, destPath); err != nil {
		return err
	}
	return removeSidecars(tmpPath)
}

func checkpointDatabase(db *sql.DB) error {
	var busy, logFrames, checkpointed int
	if err := db.QueryRow(`PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &logFrames, &checkpointed); err != nil {
		return err
	}
	if busy != 0 {
		return fmt.Errorf("wal checkpoint busy=%d log=%d checkpointed=%d", busy, logFrames, checkpointed)
	}
	return nil
}

func requireNoSidecars(path string) error {
	for _, sidecar := range sidecarPaths(path) {
		if _, err := os.Stat(sidecar); err == nil {
			return fmt.Errorf("sidecar %s still present after checkpoint and close", sidecar)
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func sidecarPaths(path string) []string {
	return []string{path + "-wal", path + "-shm", path + "-journal"}
}

func removeSidecars(path string) error {
	for _, sidecar := range sidecarPaths(path) {
		if err := os.Remove(sidecar); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func removeDatabaseFiles(path string) error {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return removeSidecars(path)
}

var renameDatabaseFile = os.Rename

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	defer out.Close()

	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	return out.Sync()
}
