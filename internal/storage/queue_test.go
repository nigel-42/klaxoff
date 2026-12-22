package storage

import (
	"testing"
	"time"
)

func TestDueScheduledMessagesAndOutboxEntriesAreFound(t *testing.T) {
	store := openTestStore(t)
	now := time.Date(2026, 12, 20, 15, 0, 0, 0, time.UTC)

	due, err := store.AddScheduledMessage(ScheduledMessage{
		DueAt:   now.Add(-time.Minute),
		Payload: "due-now",
	})
	if err != nil {
		t.Fatal(err)
	}
	later, err := store.AddScheduledMessage(ScheduledMessage{
		DueAt:   now.Add(time.Hour),
		Payload: "later",
	})
	if err != nil {
		t.Fatal(err)
	}

	listed, err := store.ListDueScheduledMessages(now)
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 || listed[0].ID != due.ID {
		t.Fatalf("due scheduled messages = %#v, want only %d", listed, due.ID)
	}

	live, err := store.ScheduledMessageLive(due.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !live {
		t.Fatal("due scheduled message should still be live")
	}
	live, err = store.ScheduledMessageLive(later.ID + 99)
	if err != nil {
		t.Fatal(err)
	}
	if live {
		t.Fatal("missing scheduled message reported live")
	}

	moved, err := store.MoveScheduledMessageToOutbox(due.ID, now.Add(-time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateOutboxNextAttempt(moved.ID, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	dueOutbox, err := store.ListDueOutboxEntries(now)
	if err != nil {
		t.Fatal(err)
	}
	if len(dueOutbox) != 0 {
		t.Fatalf("outbox due list = %#v, want none after next attempt moved later", dueOutbox)
	}
	if err := store.UpdateOutboxNextAttempt(moved.ID, now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	dueOutbox, err = store.ListDueOutboxEntries(now)
	if err != nil {
		t.Fatal(err)
	}
	if len(dueOutbox) != 1 || dueOutbox[0].ID != moved.ID {
		t.Fatalf("due outbox entries = %#v, want %d", dueOutbox, moved.ID)
	}

	if err := store.AcknowledgeReceipt(moved.ID); err != nil {
		t.Fatal(err)
	}
	dueOutbox, err = store.ListDueOutboxEntries(now)
	if err != nil {
		t.Fatal(err)
	}
	if len(dueOutbox) != 0 {
		t.Fatalf("outbox still has entries after receipt: %#v", dueOutbox)
	}

	next, err := store.RecordNextScheduledMessage(ScheduledMessage{
		DueAt:   now.Add(2 * time.Hour),
		Payload: "next-after-send",
	})
	if err != nil {
		t.Fatal(err)
	}
	live, err = store.ScheduledMessageLive(next.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !live {
		t.Fatal("recorded next scheduled message is not live")
	}
}

func TestResolveCaseClearsScheduledMessagesAndOutbox(t *testing.T) {
	store := openTestStore(t)
	now := time.Date(2026, 12, 20, 16, 0, 0, 0, time.UTC)
	opened, err := store.OpenCase(Case{
		Source:    "src",
		Subject:   "subj",
		Severity:  "warning",
		StartedAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	other, err := store.OpenCase(Case{
		Source:    "src",
		Subject:   "other",
		Severity:  "info",
		StartedAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}

	scheduled, err := store.AddScheduledMessage(ScheduledMessage{
		CaseID:  &opened.ID,
		DueAt:   now,
		Payload: "escalate",
	})
	if err != nil {
		t.Fatal(err)
	}
	keep, err := store.AddScheduledMessage(ScheduledMessage{
		CaseID:  &other.ID,
		DueAt:   now,
		Payload: "keep",
	})
	if err != nil {
		t.Fatal(err)
	}
	moved, err := store.MoveScheduledMessageToOutbox(scheduled.ID, now)
	if err != nil {
		t.Fatal(err)
	}
	extra, err := store.AddScheduledMessage(ScheduledMessage{
		CaseID:  &opened.ID,
		DueAt:   now.Add(time.Hour),
		Payload: "later-escalate",
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := store.RemoveCase(opened.ID); err != nil {
		t.Fatal(err)
	}

	live, err := store.ScheduledMessageLive(extra.ID)
	if err != nil {
		t.Fatal(err)
	}
	if live {
		t.Fatal("resolved case still has a scheduled message")
	}
	live, err = store.ScheduledMessageLive(keep.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !live {
		t.Fatal("other case lost its scheduled message")
	}

	dueOutbox, err := store.ListDueOutboxEntries(now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range dueOutbox {
		if entry.ID == moved.ID {
			t.Fatal("resolved case still has an outbox entry")
		}
	}

	if err := store.RemoveScheduledMessagesForCase(other.ID); err != nil {
		t.Fatal(err)
	}
	live, err = store.ScheduledMessageLive(keep.ID)
	if err != nil {
		t.Fatal(err)
	}
	if live {
		t.Fatal("RemoveScheduledMessagesForCase left a row")
	}

	outboxCase, err := store.OpenCase(Case{Source: "src", Subject: "outbox", Severity: "info", StartedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	outScheduled, err := store.AddScheduledMessage(ScheduledMessage{CaseID: &outboxCase.ID, DueAt: now, Payload: "receipt"})
	if err != nil {
		t.Fatal(err)
	}
	outEntry, err := store.MoveScheduledMessageToOutbox(outScheduled.ID, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.RemoveOutboxEntriesForCase(outboxCase.ID); err != nil {
		t.Fatal(err)
	}
	dueOutbox, err = store.ListDueOutboxEntries(now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range dueOutbox {
		if entry.ID == outEntry.ID {
			t.Fatal("RemoveOutboxEntriesForCase left a row")
		}
	}
}

func TestMoveScheduledMessageToOutboxIsAtomic(t *testing.T) {
	store := openTestStore(t)
	now := time.Date(2026, 12, 20, 17, 0, 0, 0, time.UTC)
	scheduled, err := store.AddScheduledMessage(ScheduledMessage{
		DueAt:   now,
		Payload: "send-me",
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := store.MoveScheduledMessageToOutbox(scheduled.ID+99, now); err == nil {
		t.Fatal("expected missing scheduled message to fail")
	}
	live, err := store.ScheduledMessageLive(scheduled.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !live {
		t.Fatal("failed move removed the scheduled message")
	}
	dueOutbox, err := store.ListDueOutboxEntries(now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if len(dueOutbox) != 0 {
		t.Fatalf("failed move created outbox rows: %#v", dueOutbox)
	}

	moved, err := store.MoveScheduledMessageToOutbox(scheduled.ID, now)
	if err != nil {
		t.Fatal(err)
	}
	live, err = store.ScheduledMessageLive(scheduled.ID)
	if err != nil {
		t.Fatal(err)
	}
	if live {
		t.Fatal("moved scheduled message is still live")
	}
	dueOutbox, err = store.ListDueOutboxEntries(now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if len(dueOutbox) != 1 || dueOutbox[0].ID != moved.ID || dueOutbox[0].Payload != "send-me" {
		t.Fatalf("outbox after move = %#v, want moved payload", dueOutbox)
	}

	var scheduledCount, outboxCount int
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM scheduled_messages`).Scan(&scheduledCount); err != nil {
		t.Fatal(err)
	}
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM outbox`).Scan(&outboxCount); err != nil {
		t.Fatal(err)
	}
	if scheduledCount != 0 || outboxCount != 1 {
		t.Fatalf("after move scheduled=%d outbox=%d, want 0 and 1", scheduledCount, outboxCount)
	}
}
