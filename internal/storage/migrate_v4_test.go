package storage

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestFreshDatabaseHasOutboundIndexesAndDeadTargets(t *testing.T) {
	store := openTestStore(t)
	for _, name := range []string{"scheduled_messages_due_at", "cases_next_escalation_at"} {
		var found string
		if err := store.db.QueryRow(`SELECT name FROM sqlite_master WHERE type = 'index' AND name = ?`, name).Scan(&found); err != nil {
			t.Fatalf("fresh database missing index %s: %v", name, err)
		}
	}
	var deadCol string
	if err := store.db.QueryRow(`SELECT name FROM pragma_table_info('targets') WHERE name = 'dead'`).Scan(&deadCol); err != nil {
		t.Fatalf("targets.dead missing: %v", err)
	}
}

func TestMigrateFromSchemaV3AddsIndexesAndDeadTargets(t *testing.T) {
	path := filepath.Join(t.TempDir(), "klaxoff.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if err := applySchemaV3(db); err != nil {
		t.Fatal(err)
	}
	started := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	next := started.Add(15 * time.Minute).Format(timeLayout)
	if _, err := db.Exec(`
		INSERT INTO cases (source, subject, topic, severity, escalation_level, next_escalation_at, started_at)
		VALUES ('src', 'keep-me', 'infra.storage', 'warning', 0, ?, ?)
	`, next, started.Format(timeLayout)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
		INSERT INTO scheduled_messages (case_id, due_at, payload, resolution_notice, adapter, target)
		VALUES (1, ?, 'pending', 0, 'slog', 'ops')
	`, started.Format(timeLayout)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO targets (adapter, name) VALUES ('slog', 'ops')`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	store, err := Open(path)
	if err != nil {
		t.Fatalf("migrate v3: %v", err)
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
	due, err := store.ListDueScheduledMessages(started.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 1 || due[0].Payload != "pending" {
		t.Fatalf("migrated scheduled messages = %#v", due)
	}
	target, err := store.GetTarget("slog", "ops")
	if err != nil {
		t.Fatal(err)
	}
	if target == nil || target.Dead {
		t.Fatalf("migrated target = %#v, want live", target)
	}
	for _, name := range []string{"scheduled_messages_due_at", "cases_next_escalation_at"} {
		var index string
		if err := store.db.QueryRow(`SELECT name FROM sqlite_master WHERE type = 'index' AND name = ?`, name).Scan(&index); err != nil {
			t.Fatalf("migrated database missing index %s: %v", name, err)
		}
	}
	if _, err := os.Stat(path + ".migrate"); !os.IsNotExist(err) {
		t.Fatal("temporary migration database was left behind")
	}
}

func TestDeadTargetSurvivesRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "klaxoff.db")
	store := openTestStoreAt(t, path)
	if _, err := store.CreateTarget(Target{Adapter: "slog", Name: "ops"}); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkTargetDead("slog", "ops"); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	dead, err := reopened.TargetDead("slog", "ops")
	if err != nil {
		t.Fatal(err)
	}
	if !dead {
		t.Fatal("dead target did not survive restart")
	}
	if err := reopened.RestartTarget("slog", "ops"); err != nil {
		t.Fatal(err)
	}
	dead, err = reopened.TargetDead("slog", "ops")
	if err != nil {
		t.Fatal(err)
	}
	if dead {
		t.Fatal("restarted target is still dead")
	}
}

func TestListCasesDueForEscalationUsesNextEscalationAt(t *testing.T) {
	store := openTestStore(t)
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	if _, err := store.OpenCase(Case{
		Source: "src", Subject: "due", Severity: "warning",
		NextEscalationAt: now.Add(-time.Minute), StartedAt: now.Add(-time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.OpenCase(Case{
		Source: "src", Subject: "later", Severity: "warning",
		NextEscalationAt: now.Add(time.Hour), StartedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.OpenCase(Case{
		Source: "src", Subject: "none", Severity: "info", StartedAt: now,
	}); err != nil {
		t.Fatal(err)
	}

	due, err := store.ListCasesDueForEscalation(now)
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 1 || due[0].Subject != "due" {
		t.Fatalf("due cases = %#v, want only due", due)
	}
}

func TestNextScheduledDueAtReturnsEarliest(t *testing.T) {
	store := openTestStore(t)
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	empty, err := store.NextScheduledDueAt()
	if err != nil {
		t.Fatal(err)
	}
	if empty != nil {
		t.Fatalf("empty next due = %v", empty)
	}
	if _, err := store.AddScheduledMessage(ScheduledMessage{DueAt: now.Add(time.Hour), Payload: "later"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddScheduledMessage(ScheduledMessage{DueAt: now, Payload: "now"}); err != nil {
		t.Fatal(err)
	}
	got, err := store.NextScheduledDueAt()
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || !got.Equal(now) {
		t.Fatalf("next due = %v, want %v", got, now)
	}
}
