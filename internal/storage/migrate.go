package storage

import (
	"database/sql"
	"fmt"
	"io"
	"os"
)

// etlFunc upgrades a database from sourceVersion to the target schema.
// The current schema owns one ETL function, which chooses the upgrade path
// from the database's source version.
type etlFunc func(db *sql.DB, sourceVersion int) error

func currentETL(db *sql.DB, sourceVersion int) error {
	return fmt.Errorf("no ETL path from schema version %d to current version %d", sourceVersion, CurrentSchemaVersion)
}

func applyCurrentSchema(db *sql.DB, version int) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	stmts := []string{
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
			payload TEXT NOT NULL
		)`,
		`CREATE TABLE outbox (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			case_id INTEGER REFERENCES cases(id),
			next_attempt_at TEXT NOT NULL,
			payload TEXT NOT NULL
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
	if err := recordSchemaVersion(tx, version); err != nil {
		return err
	}
	return tx.Commit()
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
	if _, err := s.db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		return fmt.Errorf("schema migration failed: checkpoint: %w", err)
	}
	if err := s.Close(); err != nil {
		return fmt.Errorf("schema migration failed: %w", err)
	}

	tmpPath := s.path + ".migrate"
	if err := copyDatabaseFiles(s.path, tmpPath); err != nil {
		removeDatabaseFiles(tmpPath)
		return fmt.Errorf("schema migration failed: %w", err)
	}

	tmp, err := openSQLite(tmpPath)
	if err != nil {
		removeDatabaseFiles(tmpPath)
		return fmt.Errorf("schema migration failed: %w", err)
	}

	migrateErr := runETL(tmp, sourceVersion, s.targetVersion, s.expectedSchema, s.etl)
	closeErr := tmp.Close()
	if migrateErr != nil {
		removeDatabaseFiles(tmpPath)
		return fmt.Errorf("schema migration failed: %w", migrateErr)
	}
	if closeErr != nil {
		removeDatabaseFiles(tmpPath)
		return fmt.Errorf("schema migration failed: %w", closeErr)
	}

	if err := replaceDatabaseFiles(tmpPath, s.path); err != nil {
		removeDatabaseFiles(tmpPath)
		return fmt.Errorf("schema migration failed: %w", err)
	}

	db, err := openSQLite(s.path)
	if err != nil {
		return fmt.Errorf("schema migration failed: %w", err)
	}
	s.db = db
	return nil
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

func copyDatabaseFiles(src, dst string) error {
	removeDatabaseFiles(dst)
	if err := copyFile(src, dst); err != nil {
		return err
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := os.Stat(src + suffix); err == nil {
			if err := copyFile(src+suffix, dst+suffix); err != nil {
				return err
			}
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func replaceDatabaseFiles(tmpPath, destPath string) error {
	if err := removeDatabaseFiles(destPath); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		return err
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := os.Stat(tmpPath + suffix); err == nil {
			if err := os.Rename(tmpPath+suffix, destPath+suffix); err != nil {
				return err
			}
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func removeDatabaseFiles(path string) error {
	for _, candidate := range []string{path, path + "-wal", path + "-shm"} {
		if err := os.Remove(candidate); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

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
