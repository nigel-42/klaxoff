package storage

import (
	"testing"
	"time"
)

func TestSaveIncomingNoticeWritesSucceedTogether(t *testing.T) {
	store := openTestStore(t)
	now := time.Date(2026, 12, 22, 15, 0, 0, 0, time.UTC)

	err := store.SaveIncomingNotice(IncomingNoticeWrite{
		Log: InputLogEntry{ReceivedAt: now, Payload: "notify-1"},
		OpenCase: &Case{
			Source:    "src",
			Subject:   "subj",
			Severity:  "critical",
			StartedAt: now,
		},
		Scheduled: []ScheduledMessage{{
			DueAt:   now,
			Payload: "send-1",
		}},
	})
	if err != nil {
		t.Fatalf("SaveIncomingNotice: %v", err)
	}

	logs, err := store.ReadInputLog()
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) != 1 || logs[0].Payload != "notify-1" {
		t.Fatalf("input log = %#v", logs)
	}

	opened, err := store.FindOpenCase("src", "subj")
	if err != nil {
		t.Fatal(err)
	}
	if opened == nil || opened.Severity != "critical" {
		t.Fatalf("open case = %#v", opened)
	}

	due, err := store.ListDueScheduledMessages(now)
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 1 || due[0].Payload != "send-1" {
		t.Fatalf("scheduled = %#v", due)
	}
	if due[0].CaseID == nil || *due[0].CaseID != opened.ID {
		t.Fatalf("scheduled case id = %#v, want %d", due[0].CaseID, opened.ID)
	}
}

func TestSaveIncomingNoticeMidwayFailureLeavesNothingBehind(t *testing.T) {
	store := openTestStore(t)
	now := time.Date(2026, 12, 22, 15, 0, 0, 0, time.UTC)

	if _, err := store.OpenCase(Case{
		Source:    "src",
		Subject:   "subj",
		Severity:  "warning",
		StartedAt: now,
	}); err != nil {
		t.Fatal(err)
	}

	err := store.SaveIncomingNotice(IncomingNoticeWrite{
		Log: InputLogEntry{ReceivedAt: now, Payload: "should-roll-back"},
		OpenCase: &Case{
			Source:    "src",
			Subject:   "subj",
			Severity:  "critical",
			StartedAt: now,
		},
		Scheduled: []ScheduledMessage{{
			DueAt:   now,
			Payload: "should-not-exist",
		}},
	})
	if err == nil {
		t.Fatal("expected mid-way failure when opening a duplicate case")
	}

	logs, err := store.ReadInputLog()
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) != 0 {
		t.Fatalf("input log after rollback = %#v, want empty", logs)
	}

	found, err := store.FindOpenCase("src", "subj")
	if err != nil {
		t.Fatal(err)
	}
	if found == nil || found.Severity != "warning" {
		t.Fatalf("existing case after rollback = %#v", found)
	}

	due, err := store.ListDueScheduledMessages(now)
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 0 {
		t.Fatalf("scheduled after rollback = %#v, want empty", due)
	}
}

func TestSaveIncomingNoticeUpdatesOpenCaseSeverity(t *testing.T) {
	store := openTestStore(t)
	now := time.Date(2026, 12, 22, 15, 30, 0, 0, time.UTC)

	opened, err := store.OpenCase(Case{
		Source:    "src",
		Subject:   "subj",
		Severity:  "warning",
		StartedAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}

	updated := *opened
	updated.Severity = "critical"
	updated.EscalationLevel = 1
	if err := store.SaveIncomingNotice(IncomingNoticeWrite{
		Log:        InputLogEntry{ReceivedAt: now, Payload: "raise-1"},
		UpdateCase: &updated,
	}); err != nil {
		t.Fatalf("SaveIncomingNotice update: %v", err)
	}

	found, err := store.FindOpenCase("src", "subj")
	if err != nil {
		t.Fatal(err)
	}
	if found == nil || found.Severity != "critical" || found.EscalationLevel != 1 || !found.StartedAt.Equal(now) {
		t.Fatalf("updated case = %#v", found)
	}
}

func TestSaveIncomingNoticeResolveClearsPendingInSameTransaction(t *testing.T) {
	store := openTestStore(t)
	now := time.Date(2026, 12, 22, 16, 0, 0, 0, time.UTC)

	opened, err := store.OpenCase(Case{
		Source:    "src",
		Subject:   "subj",
		Severity:  "critical",
		StartedAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddScheduledMessage(ScheduledMessage{
		CaseID:  &opened.ID,
		DueAt:   now,
		Payload: "pending-send",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec(`INSERT INTO outbox (case_id, next_attempt_at, payload) VALUES (?, ?, ?)`, opened.ID, formatTime(now), "pending-receipt"); err != nil {
		t.Fatal(err)
	}

	if err := store.SaveIncomingNotice(IncomingNoticeWrite{
		Log:       InputLogEntry{ReceivedAt: now, Payload: "resolve-1"},
		CloseCase: &opened.ID,
	}); err != nil {
		t.Fatalf("SaveIncomingNotice resolve: %v", err)
	}

	found, err := store.FindOpenCase("src", "subj")
	if err != nil {
		t.Fatal(err)
	}
	if found != nil {
		t.Fatalf("case still open after resolve: %#v", found)
	}
	due, err := store.ListDueScheduledMessages(now)
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 0 {
		t.Fatalf("scheduled after resolve = %#v", due)
	}
	outbox, err := store.ListDueOutboxEntries(now)
	if err != nil {
		t.Fatal(err)
	}
	if len(outbox) != 0 {
		t.Fatalf("outbox after resolve = %#v", outbox)
	}
	logs, err := store.ReadInputLog()
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) != 1 || logs[0].Payload != "resolve-1" {
		t.Fatalf("input log = %#v", logs)
	}
}

func TestCloseKeepsHeldResolutionNotice(t *testing.T) {
	store := openTestStore(t)
	now := time.Date(2026, 12, 22, 16, 0, 0, 0, time.UTC)

	held, err := store.OpenCase(Case{
		Source:    "src",
		Subject:   "held",
		Severity:  "warning",
		StartedAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddScheduledMessage(ScheduledMessage{
		CaseID:           &held.ID,
		DueAt:            now,
		Payload:          "held-resolution",
		ResolutionNotice: true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveIncomingNotice(IncomingNoticeWrite{
		Log:       InputLogEntry{ReceivedAt: now, Payload: "resolve-held"},
		CloseCase: &held.ID,
	}); err != nil {
		t.Fatalf("SaveIncomingNotice held resolution: %v", err)
	}
	due, err := store.ListDueScheduledMessages(now)
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 1 || !due[0].ResolutionNotice || due[0].CaseID != nil || due[0].Payload != "held-resolution" {
		t.Fatalf("held resolution after close = %#v", due)
	}
}
