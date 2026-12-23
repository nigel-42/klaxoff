package core

import (
	"context"
	"testing"
	"time"

	"github.com/nigel-42/klaxoff/internal/storage"
)

func TestAdvanceEscalationStartsNextLevel(t *testing.T) {
	h, store := newTestHandler(t)
	d10 := 600
	repeat0, repeat1 := 60, 30
	addTopicRoutes(t, store, "infra.storage", storage.RoutingRule{
		Severity: "critical",
		Levels: []storage.EscalationLevel{
			{Level: 0, DurationSeconds: &d10, Targets: []storage.LevelTarget{{Adapter: "slog", Target: "ops", RepeatSeconds: &repeat0}}},
			{Level: 1, Targets: []storage.LevelTarget{{Adapter: "slog", Target: "lead", RepeatSeconds: &repeat1}}},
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
	if opened == nil || opened.EscalationLevel != 0 {
		t.Fatalf("opened = %#v", opened)
	}

	later := notice.Time.Add(11 * time.Minute)
	h.Now = func() time.Time { return later }
	if err := h.AdvanceEscalations(context.Background(), later); err != nil {
		t.Fatal(err)
	}
	after, err := store.FindOpenCase(notice.Source, notice.Subject)
	if err != nil {
		t.Fatal(err)
	}
	if after == nil || after.EscalationLevel != 1 {
		t.Fatalf("advanced case = %#v, want level 1", after)
	}
	if !after.StartedAt.Equal(opened.StartedAt) {
		t.Fatalf("StartedAt changed: %v -> %v", opened.StartedAt, after.StartedAt)
	}
	pending, err := store.ListScheduledMessagesForCase(after.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 || pending[0].Target != "lead" {
		t.Fatalf("pending after advance = %#v, want lead target", pending)
	}
}

func TestBlankDurationDoesNotEscalate(t *testing.T) {
	h, store := newTestHandler(t)
	repeat := 60
	addTopicRoutes(t, store, "infra.storage", storage.RoutingRule{
		Severity: "critical",
		Levels: []storage.EscalationLevel{
			{Level: 0, Targets: []storage.LevelTarget{{Adapter: "slog", Target: "ops", RepeatSeconds: &repeat}}},
			{Level: 1, Targets: []storage.LevelTarget{{Adapter: "slog", Target: "lead", RepeatSeconds: &repeat}}},
		},
	})
	notice := testNotify("n-1", "critical")
	if err := h.Submit(context.Background(), notice); err != nil {
		t.Fatal(err)
	}
	later := notice.Time.Add(2 * time.Hour)
	if err := h.AdvanceEscalations(context.Background(), later); err != nil {
		t.Fatal(err)
	}
	after, err := store.FindOpenCase(notice.Source, notice.Subject)
	if err != nil {
		t.Fatal(err)
	}
	if after == nil || after.EscalationLevel != 0 {
		t.Fatalf("blank duration escalated: %#v", after)
	}
}

func TestRecoverOpenCasesAfterRestart(t *testing.T) {
	h, store := newTestHandler(t)
	d5 := 300
	repeat := 60
	addTopicRoutes(t, store, "infra.storage", storage.RoutingRule{
		Severity: "warning",
		Levels: []storage.EscalationLevel{
			{Level: 0, DurationSeconds: &d5, Targets: []storage.LevelTarget{{Adapter: "slog", Target: "ops", RepeatSeconds: &repeat}}},
			{Level: 1, Targets: []storage.LevelTarget{{Adapter: "slog", Target: "ops", RepeatSeconds: &repeat}}},
		},
	})
	notice := testNotify("n-1", "warning")
	if err := h.Submit(context.Background(), notice); err != nil {
		t.Fatal(err)
	}

	later := notice.Time.Add(6 * time.Minute)
	h.Now = func() time.Time { return later }
	if err := h.RecoverOpenCases(context.Background()); err != nil {
		t.Fatal(err)
	}
	after, err := store.FindOpenCase(notice.Source, notice.Subject)
	if err != nil {
		t.Fatal(err)
	}
	if after == nil || after.EscalationLevel != 1 {
		t.Fatalf("recovered case = %#v, want level 1", after)
	}
}

func TestMissingPendingMessageSchedulesRepeat(t *testing.T) {
	h, store := newTestHandler(t)
	repeat := 90
	addTopicRoutes(t, store, "infra.storage", storage.RoutingRule{
		Severity: "critical",
		Levels: []storage.EscalationLevel{{
			Level:   0,
			Targets: []storage.LevelTarget{{Adapter: "slog", Target: "ops", RepeatSeconds: &repeat}},
		}},
	})
	notice := testNotify("n-1", "critical")
	if err := h.Submit(context.Background(), notice); err != nil {
		t.Fatal(err)
	}
	opened, err := store.FindOpenCase(notice.Source, notice.Subject)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.RemoveScheduledMessagesForCase(opened.ID); err != nil {
		t.Fatal(err)
	}
	later := notice.Time.Add(time.Minute)
	h.Now = func() time.Time { return later }
	if err := h.RecoverOpenCases(context.Background()); err != nil {
		t.Fatal(err)
	}
	pending, err := store.ListScheduledMessagesForCase(opened.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 || !pending[0].DueAt.Equal(later.Add(90*time.Second)) {
		t.Fatalf("repeat = %#v, want due at %v", pending, later.Add(90*time.Second))
	}
}
