package storage

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestCaseMethods(t *testing.T) {
	store := openTestStore(t)
	started := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	next := started.Add(15 * time.Minute)

	opened, err := store.OpenCase(Case{
		Source:           "https://status.example/hypervisor1",
		Subject:          "hypervisor1/disk6/low-space",
		Severity:         "warning",
		EscalationLevel:  0,
		NextEscalationAt: next,
		StartedAt:        started,
	})
	if err != nil {
		t.Fatalf("OpenCase: %v", err)
	}
	if opened.ID == 0 {
		t.Fatal("OpenCase did not assign an id")
	}

	found, err := store.FindOpenCase(opened.Source, opened.Subject)
	if err != nil {
		t.Fatalf("FindOpenCase: %v", err)
	}
	if found == nil {
		t.Fatal("FindOpenCase returned no case")
	}
	if found.ID != opened.ID || found.Severity != "warning" || found.EscalationLevel != 0 {
		t.Fatalf("FindOpenCase = %#v, want opened case", found)
	}
	if !found.StartedAt.Equal(started) {
		t.Fatalf("StartedAt = %v, want %v", found.StartedAt, started)
	}

	missing, err := store.FindOpenCase(opened.Source, "other-subject")
	if err != nil {
		t.Fatal(err)
	}
	if missing != nil {
		t.Fatalf("FindOpenCase for missing subject = %#v, want nil", missing)
	}

	if err := store.UpdateSeverity(opened.ID, "critical"); err != nil {
		t.Fatalf("UpdateSeverity: %v", err)
	}
	found, err = store.FindOpenCase(opened.Source, opened.Subject)
	if err != nil {
		t.Fatal(err)
	}
	if found.Severity != "critical" {
		t.Fatalf("severity = %q, want critical", found.Severity)
	}
	if found.EscalationLevel != 0 {
		t.Fatalf("escalation level changed with severity: %d", found.EscalationLevel)
	}

	later := started.Add(time.Hour)
	if err := store.UpdateEscalationState(opened.ID, EscalationState{Level: 2, NextEscalationAt: later}); err != nil {
		t.Fatalf("UpdateEscalationState: %v", err)
	}
	found, err = store.FindOpenCase(opened.Source, opened.Subject)
	if err != nil {
		t.Fatal(err)
	}
	if found.EscalationLevel != 2 {
		t.Fatalf("escalation level = %d, want 2", found.EscalationLevel)
	}
	if !found.NextEscalationAt.Equal(later) {
		t.Fatalf("NextEscalationAt = %v, want %v", found.NextEscalationAt, later)
	}
	if found.Severity != "critical" {
		t.Fatalf("severity changed with escalation: %q", found.Severity)
	}

	second, err := store.OpenCase(Case{
		Source:    "https://reminders.example/chores",
		Subject:   "kitchen",
		Severity:  "info",
		StartedAt: started,
	})
	if err != nil {
		t.Fatal(err)
	}

	listed, err := store.ListOpenCases()
	if err != nil {
		t.Fatalf("ListOpenCases: %v", err)
	}
	if len(listed) != 2 {
		t.Fatalf("ListOpenCases len = %d, want 2", len(listed))
	}

	if err := store.RemoveCase(opened.ID); err != nil {
		t.Fatalf("RemoveCase: %v", err)
	}
	found, err = store.FindOpenCase(opened.Source, opened.Subject)
	if err != nil {
		t.Fatal(err)
	}
	if found != nil {
		t.Fatalf("resolved case still present: %#v", found)
	}
	listed, err = store.ListOpenCases()
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 || listed[0].ID != second.ID {
		t.Fatalf("ListOpenCases after resolve = %#v, want remaining case %d", listed, second.ID)
	}
}

func TestOpenCaseRejectsDuplicateSourceAndSubject(t *testing.T) {
	store := openTestStore(t)
	c := Case{Source: "src", Subject: "subj", Severity: "info", StartedAt: time.Now().UTC()}
	if _, err := store.OpenCase(c); err != nil {
		t.Fatal(err)
	}
	if _, err := store.OpenCase(c); err == nil {
		t.Fatal("expected duplicate source and subject to fail")
	}
}

func TestOpenMigratesVersion1DatabaseToCurrent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "klaxoff.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
		CREATE TABLE schema_version (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			version INTEGER NOT NULL
		)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO schema_version (id, version) VALUES (1, 1)`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	store := openTestStoreAt(t, path)
	version, err := store.SchemaVersion()
	if err != nil {
		t.Fatal(err)
	}
	if version != CurrentSchemaVersion {
		t.Fatalf("schema version = %d, want %d", version, CurrentSchemaVersion)
	}
	if _, err := store.ListOpenCases(); err != nil {
		t.Fatalf("cases table missing after migration: %v", err)
	}
}

func openTestStore(t *testing.T) *Store {
	t.Helper()
	return openTestStoreAt(t, filepath.Join(t.TempDir(), "klaxoff.db"))
}

func openTestStoreAt(t *testing.T, path string) *Store {
	t.Helper()
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

var _ Storage = (*Store)(nil)
