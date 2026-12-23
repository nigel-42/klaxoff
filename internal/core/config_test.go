package core

import (
	"context"
	"testing"
	"time"

	"github.com/nigel-42/klaxoff/internal/storage"
)

func TestConfigChangeSameLevelDoesNotNotifyImmediately(t *testing.T) {
	h, store := newTestHandler(t)
	repeat := 60
	seed := storage.RoutingRule{
		Severity: "critical",
		Levels: []storage.EscalationLevel{{
			Level:   0,
			Targets: []storage.LevelTarget{{Adapter: "slog", Target: "ops", RepeatSeconds: &repeat}},
		}},
	}
	addTopicRoutes(t, store, "infra.storage", seed)
	notice := testNotify("n-1", "critical")
	if err := h.Submit(context.Background(), notice); err != nil {
		t.Fatal(err)
	}
	opened, err := store.FindOpenCase(notice.Source, notice.Subject)
	if err != nil {
		t.Fatal(err)
	}

	repeat = 120
	if err := h.SaveTopicConfig(storage.TopicConfig{
		Topic: "infra.storage",
		Routes: []storage.RoutingRule{{
			Severity: "critical",
			Levels: []storage.EscalationLevel{{
				Level: 0,
				Targets: []storage.LevelTarget{{
					Adapter:       "slog",
					Target:        "ops",
					RepeatSeconds: &repeat,
				}},
			}},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	after, err := store.FindOpenCase(notice.Source, notice.Subject)
	if err != nil {
		t.Fatal(err)
	}
	if after == nil || !after.StartedAt.Equal(opened.StartedAt) {
		t.Fatalf("start time changed: %#v", after)
	}
	dueNow, err := store.ListDueScheduledMessages(notice.Time.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if len(dueNow) != 0 {
		t.Fatalf("same-level config change notified immediately: %#v", dueNow)
	}
	later, err := store.ListDueScheduledMessages(notice.Time.Add(3 * time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if len(later) != 1 || !later[0].DueAt.Equal(notice.Time.Add(2*time.Minute)) {
		t.Fatalf("next repeat = %#v, want new interval", later)
	}
}

func TestConfigChangeAddsTargetAndRemovesOldPending(t *testing.T) {
	h, store := newTestHandler(t)
	repeat := 60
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
	due, err := store.ListDueScheduledMessages(notice.Time.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.MoveScheduledMessageToOutbox(due[0].ID, notice.Time); err != nil {
		t.Fatal(err)
	}

	if _, err := store.CreateTarget(storage.Target{Adapter: "slog", Name: "lead"}); err != nil {
		t.Fatal(err)
	}
	if err := h.SaveTopicConfig(storage.TopicConfig{
		Topic: "infra.storage",
		Routes: []storage.RoutingRule{{
			Severity: "critical",
			Levels: []storage.EscalationLevel{{
				Level: 0,
				Targets: []storage.LevelTarget{{
					Adapter:       "slog",
					Target:        "lead",
					RepeatSeconds: &repeat,
				}},
			}},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	pending, err := store.ListScheduledMessagesForCase(opened.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 || pending[0].Target != "lead" {
		t.Fatalf("pending after target change = %#v", pending)
	}
	outbox, err := store.ListDueOutboxEntries(notice.Time.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if len(outbox) != 1 {
		t.Fatalf("outbox after config change = %#v, want left alone", outbox)
	}
}

func TestRemovedSeverityClosesOpenCasesWithoutResolutionNotices(t *testing.T) {
	h, store := newTestHandler(t)
	repeat := 60
	addTopicRoutes(t, store, "infra.storage", storage.RoutingRule{
		Severity: "critical",
		Levels: []storage.EscalationLevel{{
			Level: 0,
			Targets: []storage.LevelTarget{{
				Adapter:          "slog",
				Target:           "ops",
				RepeatSeconds:    &repeat,
				ResolutionNotice: true,
			}},
		}},
	})
	notice := testNotify("n-1", "critical")
	if err := h.Submit(context.Background(), notice); err != nil {
		t.Fatal(err)
	}

	if err := h.SaveTopicConfig(storage.TopicConfig{
		Topic: "infra.storage",
		Routes: []storage.RoutingRule{{
			Severity: "warning",
			Levels: []storage.EscalationLevel{{
				Level:   0,
				Targets: []storage.LevelTarget{{Adapter: "slog", Target: "ops", RepeatSeconds: &repeat}},
			}},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	found, err := store.FindOpenCase(notice.Source, notice.Subject)
	if err != nil {
		t.Fatal(err)
	}
	if found != nil {
		t.Fatalf("removed severity left case open: %#v", found)
	}
	due, err := store.ListDueScheduledMessages(notice.Time.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	for _, msg := range due {
		if msg.ResolutionNotice {
			t.Fatalf("closing after removed config sent a resolution notice: %#v", due)
		}
	}
}

func TestNormalResolveStillSendsResolutionNotice(t *testing.T) {
	h, store := newTestHandler(t)
	repeat := 60
	addTopicRoutes(t, store, "infra.storage", storage.RoutingRule{
		Severity: "critical",
		Levels: []storage.EscalationLevel{{
			Level: 0,
			Targets: []storage.LevelTarget{{
				Adapter:          "slog",
				Target:           "ops",
				RepeatSeconds:    &repeat,
				ResolutionNotice: true,
			}},
		}},
	})
	notice := testNotify("n-1", "critical")
	if err := h.Submit(context.Background(), notice); err != nil {
		t.Fatal(err)
	}
	resolve := Notice{
		ID:      "r-1",
		Source:  notice.Source,
		Type:    TypeResolve,
		Subject: notice.Subject,
		Time:    notice.Time.Add(time.Minute),
	}
	if err := h.Submit(context.Background(), resolve); err != nil {
		t.Fatal(err)
	}
	due, err := store.ListDueScheduledMessages(resolve.Time.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	var sawResolution bool
	for _, msg := range due {
		if msg.ResolutionNotice {
			sawResolution = true
		}
	}
	if !sawResolution {
		t.Fatalf("normal resolve did not send a resolution notice: %#v", due)
	}
}
