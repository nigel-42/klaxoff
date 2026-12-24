package core

import (
	"context"
	"testing"
	"time"

	"github.com/nigel-42/klaxoff/internal/effluent"
	"github.com/nigel-42/klaxoff/internal/storage"
)

func TestAckSilencesRepeatsWithoutPausingEscalation(t *testing.T) {
	h, store := newTestHandler(t)
	adapter := &testEffluent{name: "slog"}
	h.Adapters = map[string]effluent.Adapter{"slog": adapter}
	repeat := 60
	duration := 600
	addTopicRoutes(t, store, "infra.storage", storage.RoutingRule{
		Severity: "critical",
		Levels: []storage.EscalationLevel{
			{Level: 0, DurationSeconds: &duration, AckTimeoutSeconds: 3600, Targets: []storage.LevelTarget{repeatTarget()}},
			{Level: 1, AckTimeoutSeconds: 3600, Targets: []storage.LevelTarget{{Adapter: "slog", Target: "lead", RepeatSeconds: &repeat}}},
		},
	})

	notice := testNotify("n-1", "critical")
	if err := h.Submit(context.Background(), notice); err != nil {
		t.Fatal(err)
	}
	opened := mustOpenCase(t, store, notice)
	if err := h.ProcessDueScheduledMessages(context.Background(), notice.Time); err != nil {
		t.Fatal(err)
	}
	if len(adapter.sent()) != 1 {
		t.Fatalf("initial sends = %d, want 1", len(adapter.sent()))
	}

	if err := store.SaveCaseAck(storage.CaseAck{CaseID: opened.ID, Adapter: "slog", Target: "ops", AckedAt: notice.Time}); err != nil {
		t.Fatal(err)
	}

	later := notice.Time.Add(time.Minute)
	h.Now = func() time.Time { return later }
	if err := h.ProcessDueScheduledMessages(context.Background(), later); err != nil {
		t.Fatal(err)
	}
	if len(adapter.sent()) != 1 {
		t.Fatalf("acked repeat was sent: %#v", adapter.sent())
	}

	escalateAt := notice.Time.Add(11 * time.Minute)
	h.Now = func() time.Time { return escalateAt }
	if err := h.AdvanceEscalations(context.Background(), escalateAt); err != nil {
		t.Fatal(err)
	}
	after, err := store.FindOpenCase(notice.Source, notice.Subject)
	if err != nil {
		t.Fatal(err)
	}
	if after == nil || after.EscalationLevel != 1 {
		t.Fatalf("escalation paused: %#v", after)
	}
}

func TestAckTimeoutResumesRepeatsOnSameLevel(t *testing.T) {
	h, store := newTestHandler(t)
	adapter := &testEffluent{name: "slog"}
	h.Adapters = map[string]effluent.Adapter{"slog": adapter}
	addTopicRoutes(t, store, "infra.storage", storage.RoutingRule{
		Severity: "critical",
		Levels:   []storage.EscalationLevel{{Level: 0, AckTimeoutSeconds: 120, Targets: []storage.LevelTarget{repeatTarget()}}},
	})
	notice := testNotify("n-1", "critical")
	if err := h.Submit(context.Background(), notice); err != nil {
		t.Fatal(err)
	}
	opened := mustOpenCase(t, store, notice)
	if err := h.ProcessDueScheduledMessages(context.Background(), notice.Time); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveCaseAck(storage.CaseAck{CaseID: opened.ID, Adapter: "slog", Target: "ops", AckedAt: notice.Time}); err != nil {
		t.Fatal(err)
	}

	during := notice.Time.Add(time.Minute)
	if err := h.ProcessDueScheduledMessages(context.Background(), during); err != nil {
		t.Fatal(err)
	}
	if len(adapter.sent()) != 1 {
		t.Fatalf("repeat during ack timeout was sent")
	}

	after := notice.Time.Add(3 * time.Minute)
	if err := h.ProcessDueScheduledMessages(context.Background(), after); err != nil {
		t.Fatal(err)
	}
	if len(adapter.sent()) != 2 {
		t.Fatalf("sends after ack timeout = %d, want 2", len(adapter.sent()))
	}
}

func TestEscalationToShorterAckTimeoutNotifiesImmediately(t *testing.T) {
	h, store := newTestHandler(t)
	repeat := 60
	duration := 600
	addTopicRoutes(t, store, "infra.storage", storage.RoutingRule{
		Severity: "critical",
		Levels: []storage.EscalationLevel{
			{Level: 0, DurationSeconds: &duration, AckTimeoutSeconds: 3600, Targets: []storage.LevelTarget{repeatTarget()}},
			{Level: 1, AckTimeoutSeconds: 0, Targets: []storage.LevelTarget{{Adapter: "slog", Target: "ops", RepeatSeconds: &repeat}}},
		},
	})
	notice := testNotify("n-1", "critical")
	if err := h.Submit(context.Background(), notice); err != nil {
		t.Fatal(err)
	}
	opened := mustOpenCase(t, store, notice)
	if err := store.SaveCaseAck(storage.CaseAck{CaseID: opened.ID, Adapter: "slog", Target: "ops", AckedAt: notice.Time}); err != nil {
		t.Fatal(err)
	}

	later := notice.Time.Add(11 * time.Minute)
	if err := h.AdvanceEscalations(context.Background(), later); err != nil {
		t.Fatal(err)
	}
	pending, err := store.ListScheduledMessagesForCase(opened.ID)
	if err != nil {
		t.Fatal(err)
	}
	foundImmediate := false
	for _, msg := range pending {
		if msg.Target == "ops" && !msg.DueAt.After(later) {
			foundImmediate = true
		}
	}
	if !foundImmediate {
		t.Fatalf("expected immediate notify after escalating to ack_timeout 0, pending=%#v", pending)
	}
}

func TestAckDoesNotBlockResolutionNoticeAndDropsHeld(t *testing.T) {
	h, store := newTestHandler(t)
	repeat := 60
	addTopicRoutes(t, store, "infra.storage", storage.RoutingRule{
		Severity: "warning",
		Levels: []storage.EscalationLevel{{
			Level:             0,
			AckTimeoutSeconds: 3600,
			Targets: []storage.LevelTarget{{
				Adapter:          "slog",
				Target:           "ops",
				RepeatSeconds:    &repeat,
				ResolutionNotice: true,
			}},
		}},
	})
	notice := testNotify("n-1", "warning")
	if err := h.Submit(context.Background(), notice); err != nil {
		t.Fatal(err)
	}
	opened := mustOpenCase(t, store, notice)
	if _, err := store.AddHeldMessage(storage.HeldMessage{
		CaseID: &opened.ID, Adapter: "slog", Target: "ops", WindowEndsAt: notice.Time.Add(time.Hour), HeldAt: notice.Time, Title: "held",
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveCaseAck(storage.CaseAck{CaseID: opened.ID, Adapter: "slog", Target: "ops", AckedAt: notice.Time}); err != nil {
		t.Fatal(err)
	}
	if err := h.dropHeldForAckedTarget("slog", "ops"); err != nil {
		t.Fatal(err)
	}
	held, err := store.ListHeldMessages()
	if err != nil {
		t.Fatal(err)
	}
	if len(held) != 0 {
		t.Fatalf("held messages remained after ack: %#v", held)
	}

	resolve := notice
	resolve.ID = "r-1"
	resolve.Type = TypeResolve
	resolve.Time = notice.Time.Add(time.Minute)
	if err := h.Submit(context.Background(), resolve); err != nil {
		t.Fatal(err)
	}
	due, err := store.ListDueScheduledMessages(resolve.Time.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, msg := range due {
		if msg.ResolutionNotice {
			found = true
		}
	}
	if !found {
		t.Fatalf("ack blocked resolution notice: %#v", due)
	}
}

func TestSeverityIncreaseClearsAcksAndDecreaseKeepsThem(t *testing.T) {
	h, store := newTestHandler(t)
	repeat := 60
	addTopicRoutes(t, store, "infra.storage",
		storage.RoutingRule{Severity: "warning", Levels: []storage.EscalationLevel{{Level: 0, AckTimeoutSeconds: 3600, Targets: []storage.LevelTarget{{Adapter: "slog", Target: "ops", RepeatSeconds: &repeat}}}}},
		storage.RoutingRule{Severity: "critical", Levels: []storage.EscalationLevel{{Level: 0, AckTimeoutSeconds: 3600, Targets: []storage.LevelTarget{{Adapter: "slog", Target: "ops", RepeatSeconds: &repeat}}}}},
		storage.RoutingRule{Severity: "info", Levels: []storage.EscalationLevel{{Level: 0, AckTimeoutSeconds: 3600, Targets: []storage.LevelTarget{{Adapter: "slog", Target: "ops", RepeatSeconds: &repeat}}}}},
	)

	notice := testNotify("n-1", "warning")
	if err := h.Submit(context.Background(), notice); err != nil {
		t.Fatal(err)
	}
	opened := mustOpenCase(t, store, notice)
	if err := store.SaveCaseAck(storage.CaseAck{CaseID: opened.ID, Adapter: "slog", Target: "ops", AckedAt: notice.Time}); err != nil {
		t.Fatal(err)
	}

	down := testNotify("n-2", "info")
	down.SeverityDecrease = true
	down.Time = notice.Time.Add(time.Minute)
	if err := h.Submit(context.Background(), down); err != nil {
		t.Fatal(err)
	}
	acks, err := store.ListCaseAcks(opened.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(acks) != 1 {
		t.Fatalf("severity decrease cleared acks: %#v", acks)
	}

	up := testNotify("n-3", "critical")
	up.Time = notice.Time.Add(2 * time.Minute)
	if err := h.Submit(context.Background(), up); err != nil {
		t.Fatal(err)
	}
	acks, err = store.ListCaseAcks(opened.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(acks) != 0 {
		t.Fatalf("severity increase kept acks: %#v", acks)
	}
}
