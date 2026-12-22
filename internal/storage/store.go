package storage

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

// Store is the SQLite-backed persistence handle. Schema work lives here so
// later table methods can share one connection and one migration path.
type Store struct {
	db             *sql.DB
	path           string
	createdNew     bool
	targetVersion  int
	expectedSchema []tableSchema
	etl            etlFunc
}

// Open creates or opens the SQLite database at path, then applies the current
// schema, validates a same-version database, or migrates an older database.
func Open(path string) (*Store, error) {
	return OpenWithSchema(path, CurrentSchemaVersion, currentSchema, currentETL)
}

// OpenWithSchema opens path using the supplied target version, expected
// schema, and ETL function. Production launch uses Open.
func OpenWithSchema(path string, targetVersion int, expected []tableSchema, etl etlFunc) (*Store, error) {
	if path == "" {
		return nil, fmt.Errorf("open database: path is empty")
	}
	if err := ensureParentDir(path); err != nil {
		return nil, err
	}

	createdNew, err := databaseFileIsEmpty(path)
	if err != nil {
		return nil, err
	}

	db, err := openSQLite(path)
	if err != nil {
		return nil, fmt.Errorf("open database %s: %w", path, err)
	}

	s := &Store{
		db:             db,
		path:           path,
		createdNew:     createdNew,
		targetVersion:  targetVersion,
		expectedSchema: expected,
		etl:            etl,
	}
	if err := s.prepareLaunch(); err != nil {
		_ = s.Close()
		return nil, err
	}
	return s, nil
}

// Close releases the database handle.
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	err := s.db.Close()
	s.db = nil
	return err
}

// Path returns the database file path.
func (s *Store) Path() string {
	return s.path
}

// Empty reports whether this handle opened a database that had just been
// created and therefore has no previously stored setup. A missing file, or a
// zero-length file, is empty. An existing non-empty SQLite file is not empty,
// even if setup keys have not been written yet.
func (s *Store) Empty() (bool, error) {
	if !s.createdNew {
		return false, nil
	}
	hasSetup, err := s.hasStoredSetup()
	if err != nil {
		return false, err
	}
	return !hasSetup, nil
}

func databaseFileIsEmpty(path string) (bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return true, nil
		}
		return false, fmt.Errorf("open database %s: %w", path, err)
	}
	return info.Size() == 0, nil
}

func ensureParentDir(path string) error {
	dir := filepath.Dir(path)
	if dir == "" || dir == "." {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("open database %s: create directory: %w", path, err)
	}
	return nil
}
