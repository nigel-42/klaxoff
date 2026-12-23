package storage

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestMigrateFromPreviousSchemaKeepsDataAndDropsUnusedTables(t *testing.T) {
	path := filepath.Join(t.TempDir(), "klaxoff.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if err := applySchemaV1(db); err != nil {
		t.Fatal(err)
	}
	started := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC).Format(timeLayout)
	if _, err := db.Exec(`
		INSERT INTO cases (source, subject, severity, escalation_level, started_at)
		VALUES ('src', 'keep-me', 'warning', 0, ?)
	`, started); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
		INSERT INTO scheduled_messages (case_id, due_at, payload, resolution_notice)
		VALUES (1, ?, 'pending', 0)
	`, started); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
		INSERT INTO topic_configuration (topic, configuration, escalations, ack_limits)
		VALUES ('wife.chores', '{}', '{"info":"{\"one_time\":true}","warning":"{\"levels\":[{\"after\":\"15m\"},{\"after\":\"1h\"}]}"}', '{}')
	`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
		INSERT INTO mute_schedules (topic, target, schedule)
		VALUES ('wife.chores', 'sms:alex', '{"days":["sat"]}')
	`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO targets (definition) VALUES ('{"channel":"slog","recipient":"ops"}')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO settings (key, value) VALUES ('timezone', 'UTC')`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	store, err := Open(path)
	if err != nil {
		t.Fatalf("migrate previous schema: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	version, err := store.SchemaVersion()
	if err != nil {
		t.Fatal(err)
	}
	if version != CurrentSchemaVersion {
		t.Fatalf("schema version = %d, want %d", version, CurrentSchemaVersion)
	}
	if err := store.ValidateSchema(); err != nil {
		t.Fatalf("ValidateSchema after migration: %v", err)
	}

	found, err := store.FindOpenCase("src", "keep-me")
	if err != nil {
		t.Fatal(err)
	}
	if found == nil || found.Severity != "warning" {
		t.Fatalf("migrated case = %#v", found)
	}
	due, err := store.ListDueScheduledMessages(time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 1 || due[0].Payload != "pending" {
		t.Fatalf("migrated scheduled messages = %#v", due)
	}

	info, err := store.GetRoutingRule("wife.chores", "info")
	if err != nil {
		t.Fatal(err)
	}
	if info == nil || !info.OneTime {
		t.Fatalf("migrated one-time rule = %#v", info)
	}
	warning, err := store.GetRoutingRule("wife.chores", "warning")
	if err != nil {
		t.Fatal(err)
	}
	if warning == nil || len(warning.Levels) != 2 {
		t.Fatalf("migrated warning levels = %#v", warning)
	}
	if warning.Levels[0].DurationSeconds == nil || *warning.Levels[0].DurationSeconds != 900 {
		t.Fatalf("migrated duration = %#v", warning.Levels[0].DurationSeconds)
	}
	if warning.Levels[1].DurationSeconds != nil {
		t.Fatalf("last level should have blank duration, got %#v", warning.Levels[1].DurationSeconds)
	}

	target, err := store.GetTarget("slog", "ops")
	if err != nil {
		t.Fatal(err)
	}
	if target == nil {
		t.Fatal("migrated target missing")
	}

	for _, name := range []string{"topic_configuration", "mute_schedules"} {
		var table string
		err := store.db.QueryRow(`SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?`, name).Scan(&table)
		if err == nil {
			t.Fatalf("unused table %s survived migration", name)
		}
	}
	if _, err := os.Stat(path + ".migrate"); !os.IsNotExist(err) {
		t.Fatal("temporary migration database was left behind")
	}
}

func TestFreshDatabaseHasRelationalTopicTables(t *testing.T) {
	store := openTestStore(t)
	for _, name := range []string{
		"routing_rules", "escalation_levels", "level_targets", "mute_rules",
		"targets", "case_acks", "held_messages",
	} {
		var found string
		if err := store.db.QueryRow(`SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?`, name).Scan(&found); err != nil {
			t.Fatalf("fresh database missing %s: %v", name, err)
		}
	}
	var topicCol string
	if err := store.db.QueryRow(`SELECT name FROM pragma_table_info('cases') WHERE name = 'topic'`).Scan(&topicCol); err != nil {
		t.Fatalf("cases.topic missing: %v", err)
	}
	var adapterCol string
	if err := store.db.QueryRow(`SELECT name FROM pragma_table_info('scheduled_messages') WHERE name = 'adapter'`).Scan(&adapterCol); err != nil {
		t.Fatalf("scheduled_messages.adapter missing: %v", err)
	}
	var heldAtCol string
	if err := store.db.QueryRow(`SELECT name FROM pragma_table_info('held_messages') WHERE name = 'held_at'`).Scan(&heldAtCol); err != nil {
		t.Fatalf("held_messages.held_at missing: %v", err)
	}
}

func TestMigrateFromSchemaV2AddsHeldAt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "klaxoff.db")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec(`DROP TABLE held_messages`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec(`
		CREATE TABLE held_messages (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			case_id INTEGER REFERENCES cases(id),
			adapter TEXT NOT NULL,
			target TEXT NOT NULL,
			payload TEXT NOT NULL,
			window_ends_at TEXT NOT NULL,
			resolution_notice INTEGER NOT NULL DEFAULT 0
		)
	`); err != nil {
		t.Fatal(err)
	}
	ends := time.Date(2026, 12, 22, 13, 0, 0, 0, time.UTC).Format(timeLayout)
	if _, err := store.db.Exec(`
		INSERT INTO held_messages (adapter, target, payload, window_ends_at, resolution_notice)
		VALUES ('slog', 'ops', 'held-v2', ?, 0)
	`, ends); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordSchemaVersion(2); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	store, err = Open(path)
	if err != nil {
		t.Fatalf("migrate v2: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	version, err := store.SchemaVersion()
	if err != nil {
		t.Fatal(err)
	}
	if version != CurrentSchemaVersion {
		t.Fatalf("schema version = %d, want %d", version, CurrentSchemaVersion)
	}
	held, err := store.ListHeldMessages()
	if err != nil {
		t.Fatal(err)
	}
	if len(held) != 1 || held[0].Payload != "held-v2" || held[0].HeldAt.IsZero() {
		t.Fatalf("migrated held message = %#v", held)
	}
}
