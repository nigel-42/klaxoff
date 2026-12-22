package storage

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func TestOpenCreatesAndMigratesNewDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "klaxoff.db")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("database already exists before open: %v", err)
	}

	store, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	if _, err := os.Stat(path); err != nil {
		t.Fatalf("database file was not created: %v", err)
	}
	version, err := store.SchemaVersion()
	if err != nil {
		t.Fatal(err)
	}
	if version != CurrentSchemaVersion {
		t.Fatalf("schema version = %d, want %d", version, CurrentSchemaVersion)
	}
	if err := store.ValidateSchema(); err != nil {
		t.Fatalf("ValidateSchema: %v", err)
	}
}

func TestOpenLeavesCurrentSchemaUnchanged(t *testing.T) {
	path := filepath.Join(t.TempDir(), "klaxoff.db")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	before, err := snapshotSchema(store.db)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	store, err = Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	after, err := snapshotSchema(store.db)
	if err != nil {
		t.Fatal(err)
	}
	if before != after {
		t.Fatalf("schema changed on reopen\nbefore:\n%s\nafter:\n%s", before, after)
	}
	version, err := store.SchemaVersion()
	if err != nil {
		t.Fatal(err)
	}
	if version != CurrentSchemaVersion {
		t.Fatalf("schema version = %d, want %d", version, CurrentSchemaVersion)
	}
}

func TestOpenFailsWhenSchemaValidationFails(t *testing.T) {
	path := filepath.Join(t.TempDir(), "klaxoff.db")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec(`CREATE TABLE unexpected (id INTEGER)`); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	_, err = Open(path)
	if err == nil {
		t.Fatal("expected schema validation to fail")
	}
	if !strings.Contains(err.Error(), "schema validation failed") {
		t.Fatalf("error = %q, want schema validation failed", err)
	}
}

func TestOpenFailsWhenMigrationFails(t *testing.T) {
	path := filepath.Join(t.TempDir(), "klaxoff.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Ping(); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o444); err != nil {
		t.Fatal(err)
	}

	_, err = Open(path)
	if err == nil {
		t.Fatal("expected migration to fail on a read-only database")
	}
	if !strings.Contains(err.Error(), "schema migration failed") && !strings.Contains(err.Error(), "open database") {
		t.Fatalf("error = %q, want a clear open or migration failure", err)
	}
}

func TestOpenFailsOnNewerSchemaVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "klaxoff.db")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.RecordSchemaVersion(CurrentSchemaVersion + 1); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	_, err = Open(path)
	if err == nil {
		t.Fatal("expected newer schema version to fail")
	}
	if !strings.Contains(err.Error(), "newer than this build") {
		t.Fatalf("error = %q, want newer schema version", err)
	}
}

func TestOlderDatabaseMigratesOnTemporaryCopy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "klaxoff.db")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.OpenCase(Case{Source: "src", Subject: "keep-me", Severity: "info"}); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	nextSchema := append([]tableSchema{}, currentSchema...)
	nextSchema = append(nextSchema, tableSchema{name: "future_notes", columns: []string{"id", "note"}})
	nextETL := func(db *sql.DB, sourceVersion int) error {
		if sourceVersion != CurrentSchemaVersion {
			return fmt.Errorf("unexpected source version %d", sourceVersion)
		}
		_, err := db.Exec(`CREATE TABLE future_notes (id INTEGER PRIMARY KEY, note TEXT NOT NULL)`)
		return err
	}

	store, err = OpenWithSchema(path, CurrentSchemaVersion+1, nextSchema, nextETL)
	if err != nil {
		t.Fatalf("migrate to theoretical schema: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	version, err := store.SchemaVersion()
	if err != nil {
		t.Fatal(err)
	}
	if version != CurrentSchemaVersion+1 {
		t.Fatalf("schema version = %d, want %d", version, CurrentSchemaVersion+1)
	}
	found, err := store.FindOpenCase("src", "keep-me")
	if err != nil {
		t.Fatal(err)
	}
	if found == nil {
		t.Fatal("migration lost existing case data")
	}
	var name string
	if err := store.db.QueryRow(`SELECT name FROM sqlite_master WHERE type = 'table' AND name = 'future_notes'`).Scan(&name); err != nil {
		t.Fatalf("theoretical table missing: %v", err)
	}
	if _, err := os.Stat(path + ".migrate"); !os.IsNotExist(err) {
		t.Fatal("temporary migration database was left behind")
	}
}

func TestFailedMigrationLeavesOriginalUnchanged(t *testing.T) {
	path := filepath.Join(t.TempDir(), "klaxoff.db")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	failingETL := func(db *sql.DB, sourceVersion int) error {
		return fmt.Errorf("forced migration failure")
	}
	_, err = OpenWithSchema(path, CurrentSchemaVersion+1, currentSchema, failingETL)
	if err == nil {
		t.Fatal("expected migration to fail")
	}
	if !strings.Contains(err.Error(), "schema migration failed") {
		t.Fatalf("error = %q, want schema migration failed", err)
	}
	if !strings.Contains(err.Error(), path+".migrate") {
		t.Fatalf("error = %q, want temporary database path", err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("failed migration changed the original database file")
	}
	if _, err := os.Stat(path + ".migrate"); !os.IsNotExist(err) {
		t.Fatal("temporary migration database was left behind after failure")
	}
}

func TestFailedMigrationValidationLeavesOriginalUnchanged(t *testing.T) {
	path := filepath.Join(t.TempDir(), "klaxoff.db")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	nextSchema := append([]tableSchema{}, currentSchema...)
	nextSchema = append(nextSchema, tableSchema{name: "future_notes", columns: []string{"id", "note"}})
	incompleteETL := func(db *sql.DB, sourceVersion int) error {
		return nil
	}
	_, err = OpenWithSchema(path, CurrentSchemaVersion+1, nextSchema, incompleteETL)
	if err == nil {
		t.Fatal("expected validation after migration to fail")
	}
	if !strings.Contains(err.Error(), "schema migration failed") {
		t.Fatalf("error = %q, want schema migration failed", err)
	}
	if !strings.Contains(err.Error(), path+".migrate") {
		t.Fatalf("error = %q, want temporary database path", err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("failed validation changed the original database file")
	}
	if _, err := os.Stat(path + ".migrate"); !os.IsNotExist(err) {
		t.Fatal("temporary migration database was left behind after failure")
	}

	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("original database no longer opens at the current schema: %v", err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	version, err := reopened.SchemaVersion()
	if err != nil {
		t.Fatal(err)
	}
	if version != CurrentSchemaVersion {
		t.Fatalf("original version = %d, want %d", version, CurrentSchemaVersion)
	}
}

func TestFailedReplaceLeavesOriginalIntact(t *testing.T) {
	path := filepath.Join(t.TempDir(), "klaxoff.db")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.OpenCase(Case{Source: "src", Subject: "keep-me", Severity: "info"}); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	origRename := renameDatabaseFile
	renameDatabaseFile = func(oldpath, newpath string) error {
		return fmt.Errorf("forced rename failure")
	}
	t.Cleanup(func() { renameDatabaseFile = origRename })

	nextSchema := append([]tableSchema{}, currentSchema...)
	nextSchema = append(nextSchema, tableSchema{name: "future_notes", columns: []string{"id", "note"}})
	nextETL := func(db *sql.DB, sourceVersion int) error {
		_, err := db.Exec(`CREATE TABLE future_notes (id INTEGER PRIMARY KEY, note TEXT NOT NULL)`)
		return err
	}
	_, err = OpenWithSchema(path, CurrentSchemaVersion+1, nextSchema, nextETL)
	if err == nil {
		t.Fatal("expected replace to fail")
	}
	if !strings.Contains(err.Error(), path+".migrate") {
		t.Fatalf("error = %q, want temporary database path", err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("failed replace changed the original database file")
	}

	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("original database is not usable after failed replace: %v", err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	found, err := reopened.FindOpenCase("src", "keep-me")
	if err != nil {
		t.Fatal(err)
	}
	if found == nil {
		t.Fatal("original case data missing after failed replace")
	}
	version, err := reopened.SchemaVersion()
	if err != nil {
		t.Fatal(err)
	}
	if version != CurrentSchemaVersion {
		t.Fatalf("original version = %d, want %d", version, CurrentSchemaVersion)
	}
	if _, err := os.Stat(path + ".migrate"); !os.IsNotExist(err) {
		t.Fatal("temporary migration database was left behind after failed replace")
	}
}

func TestSchemaVersionRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "klaxoff.db")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	if err := store.RecordSchemaVersion(CurrentSchemaVersion); err != nil {
		t.Fatal(err)
	}
	got, err := store.SchemaVersion()
	if err != nil {
		t.Fatal(err)
	}
	if got != CurrentSchemaVersion {
		t.Fatalf("SchemaVersion = %d, want %d", got, CurrentSchemaVersion)
	}
}

func snapshotSchema(db *sql.DB) (string, error) {
	rows, err := db.Query(`SELECT type, name, sql FROM sqlite_master WHERE name NOT LIKE 'sqlite_%' ORDER BY type, name`)
	if err != nil {
		return "", err
	}
	defer rows.Close()

	var b strings.Builder
	for rows.Next() {
		var typ, name string
		var sqlText sql.NullString
		if err := rows.Scan(&typ, &name, &sqlText); err != nil {
			return "", err
		}
		b.WriteString(typ)
		b.WriteByte(' ')
		b.WriteString(name)
		b.WriteByte(' ')
		b.WriteString(sqlText.String)
		b.WriteByte('\n')
	}
	if err := rows.Err(); err != nil {
		return "", err
	}

	var version int
	if err := db.QueryRow(`SELECT version FROM schema_version WHERE id = 1`).Scan(&version); err != nil {
		return "", err
	}
	fmt.Fprintf(&b, "version %d\n", version)
	return b.String(), nil
}
