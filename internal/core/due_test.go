package core

import (
	"context"
	"testing"
	"time"

	"github.com/nigel-42/klaxoff/internal/storage"
)

func TestProcessDueScheduledMessagesSkipsRowsThatAreNoLongerLive(t *testing.T) {
	h, store := newTestHandler(t)
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	live, err := store.AddScheduledMessage(storage.ScheduledMessage{
		DueAt: now, Payload: "live", Adapter: "slog", Target: "ops",
	})
	if err != nil {
		t.Fatal(err)
	}
	h.Store = staleAfterListStore{Storage: store, staleID: live.ID + 1}

	var sent []int64
	h.sendScheduled = func(ctx context.Context, msg storage.ScheduledMessage, at time.Time) error {
		sent = append(sent, msg.ID)
		return nil
	}
	if err := h.ProcessDueScheduledMessages(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 || sent[0] != live.ID {
		t.Fatalf("sent = %#v, want only live row %d", sent, live.ID)
	}
}

type staleAfterListStore struct {
	storage.Storage
	staleID int64
}

func (s staleAfterListStore) ListDueScheduledMessages(now time.Time) ([]storage.ScheduledMessage, error) {
	due, err := s.Storage.ListDueScheduledMessages(now)
	if err != nil {
		return nil, err
	}
	due = append(due, storage.ScheduledMessage{ID: s.staleID, DueAt: now, Payload: "stale"})
	return due, nil
}

func TestNextDueWaitUsesEarliestScheduledMessage(t *testing.T) {
	h, store := newTestHandler(t)
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	if _, err := store.AddScheduledMessage(storage.ScheduledMessage{
		DueAt: now.Add(2 * time.Minute), Payload: "later",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddScheduledMessage(storage.ScheduledMessage{
		DueAt: now.Add(30 * time.Second), Payload: "soon",
	}); err != nil {
		t.Fatal(err)
	}
	wait := h.nextDueWait(now)
	if wait != 30*time.Second {
		t.Fatalf("wait = %s, want 30s", wait)
	}
}

func TestAdvanceEscalationsIgnoresCasesThatAreNotDue(t *testing.T) {
	h, store := newTestHandler(t)
	d10 := 600
	repeat := 60
	addTopicRoutes(t, store, "infra.storage", storage.RoutingRule{
		Severity: "critical",
		Levels: []storage.EscalationLevel{
			{Level: 0, DurationSeconds: &d10, Targets: []storage.LevelTarget{{Adapter: "slog", Target: "ops", RepeatSeconds: &repeat}}},
			{Level: 1, Targets: []storage.LevelTarget{{Adapter: "slog", Target: "lead", RepeatSeconds: &repeat}}},
		},
	})
	notice := testNotify("n-1", "critical")
	if err := h.Submit(context.Background(), notice); err != nil {
		t.Fatal(err)
	}
	opened, err := store.FindOpenCase(notice.Source, notice.Subject)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateEscalationState(opened.ID, storage.EscalationState{
		Level:            0,
		NextEscalationAt: notice.Time.Add(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}

	later := notice.Time.Add(11 * time.Minute)
	if err := h.AdvanceEscalations(context.Background(), later); err != nil {
		t.Fatal(err)
	}
	after, err := store.FindOpenCase(notice.Source, notice.Subject)
	if err != nil {
		t.Fatal(err)
	}
	if after == nil || after.EscalationLevel != 0 {
		t.Fatalf("case escalated without a due next_escalation_at: %#v", after)
	}
}
