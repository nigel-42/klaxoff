package storage

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestMigrateFromSchemaV4AddsOutboxRetryColumns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "klaxoff.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if err := applySchemaV4(db); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC).Format(timeLayout)
	if _, err := db.Exec(`
		INSERT INTO outbox (next_attempt_at, payload, resolution_notice, adapter, target)
		VALUES (?, 'pending', 0, 'slog', 'ops')
	`, now); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	store, err := Open(path)
	if err != nil {
		t.Fatalf("migrate v4: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	version, err := store.SchemaVersion()
	if err != nil {
		t.Fatal(err)
	}
	if version != CurrentSchemaVersion {
		t.Fatalf("schema version = %d, want %d", version, CurrentSchemaVersion)
	}
	entries, err := store.ListOutboxEntries()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Payload != "pending" || entries[0].FirstAttemptAt.IsZero() {
		t.Fatalf("migrated outbox = %#v", entries)
	}
}
