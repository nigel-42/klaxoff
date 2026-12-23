package core

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/nigel-42/klaxoff/internal/storage"
)

func TestConsolidationHoldsOverLimitAndFlushesDigest(t *testing.T) {
	h, store := newTestHandler(t)
	repeat := 60
	quantity, period := 1, 3600
	if _, err := store.CreateTarget(storage.Target{Adapter: "slog", Name: "ops"}); err != nil {
		t.Fatal(err)
	}
	addTopicRoutes(t, store, "infra.storage", storage.RoutingRule{
		Severity: "info",
		OneTime:  true,
		Levels: []storage.EscalationLevel{{
			Level: 0,
			Targets: []storage.LevelTarget{{
				Adapter:                    "slog",
				Target:                     "ops",
				ConsolidationQuantity:      &quantity,
				ConsolidationPeriodSeconds: &period,
			}},
		}},
	})
	_ = repeat

	first := testNotify("n-1", "info")
	if err := h.Submit(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	second := testNotify("n-2", "info")
	second.Subject = "other"
	if err := h.Submit(context.Background(), second); err != nil {
		t.Fatal(err)
	}

	due, err := store.ListDueScheduledMessages(first.Time.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 1 {
		t.Fatalf("under-limit scheduled = %#v, want 1", due)
	}
	held, err := store.ListHeldMessages()
	if err != nil {
		t.Fatal(err)
	}
	if len(held) != 1 {
		t.Fatalf("held = %#v, want 1", held)
	}

	later := first.Time.Add(time.Hour + time.Second)
	if err := h.FlushHeldMessages(context.Background(), later); err != nil {
		t.Fatal(err)
	}
	held, err = store.ListHeldMessages()
	if err != nil {
		t.Fatal(err)
	}
	if len(held) != 0 {
		t.Fatalf("held remained after window: %#v", held)
	}
	due, err = store.ListDueScheduledMessages(later)
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 2 {
		t.Fatalf("after flush scheduled = %#v, want original send plus released hold", due)
	}
}

func TestConsolidationDigestWhenTwoHeldRemain(t *testing.T) {
	h, store := newTestHandler(t)
	quantity, period := 1, 3600
	addTopicRoutes(t, store, "infra.storage", storage.RoutingRule{
		Severity: "info",
		OneTime:  true,
		Levels: []storage.EscalationLevel{{
			Level: 0,
			Targets: []storage.LevelTarget{{
				Adapter:                    "slog",
				Target:                     "ops",
				ConsolidationQuantity:      &quantity,
				ConsolidationPeriodSeconds: &period,
			}},
		}},
	})
	for i, subject := range []string{"a", "b", "c"} {
		notice := testNotify("n-"+subject, "info")
		notice.Subject = subject
		notice.ID = "n-" + subject
		if err := h.Submit(context.Background(), notice); err != nil {
			t.Fatal(err)
		}
		_ = i
	}
	held, err := store.ListHeldMessages()
	if err != nil {
		t.Fatal(err)
	}
	if len(held) != 2 {
		t.Fatalf("held = %#v, want 2", held)
	}
	later := testNotify("n-a", "info").Time.Add(time.Hour + time.Second)
	if err := h.FlushHeldMessages(context.Background(), later); err != nil {
		t.Fatal(err)
	}
	due, err := store.ListDueScheduledMessages(later)
	if err != nil {
		t.Fatal(err)
	}
	var digest digestPayload
	found := false
	for _, msg := range due {
		if err := json.Unmarshal([]byte(msg.Payload), &digest); err == nil && digest.Digest {
			found = true
			if len(digest.Messages) != 2 {
				t.Fatalf("digest messages = %#v", digest.Messages)
			}
		}
	}
	if !found {
		t.Fatalf("digest missing from %#v", due)
	}
}

func TestCrossTopicConsolidationOverridesScheduleRule(t *testing.T) {
	h, store := newTestHandler(t)
	scheduleQty, schedulePeriod := 10, 3600
	crossQty, crossPeriod := 1, 3600
	if _, err := store.CreateTarget(storage.Target{
		Adapter:                    "slog",
		Name:                       "ops",
		ConsolidationQuantity:      &crossQty,
		ConsolidationPeriodSeconds: &crossPeriod,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.AddTopic(storage.TopicConfig{
		Topic: "infra.storage",
		Routes: []storage.RoutingRule{{
			Severity: "info",
			OneTime:  true,
			Levels: []storage.EscalationLevel{{
				Level: 0,
				Targets: []storage.LevelTarget{{
					Adapter:                    "slog",
					Target:                     "ops",
					ConsolidationQuantity:      &scheduleQty,
					ConsolidationPeriodSeconds: &schedulePeriod,
				}},
			}},
		}},
	}); err != nil {
		t.Fatal(err)
	}

	first := testNotify("n-1", "info")
	if err := h.Submit(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	second := testNotify("n-2", "info")
	second.Subject = "other"
	if err := h.Submit(context.Background(), second); err != nil {
		t.Fatal(err)
	}
	held, err := store.ListHeldMessages()
	if err != nil {
		t.Fatal(err)
	}
	if len(held) != 1 {
		t.Fatalf("cross-topic limit did not hold: %#v", held)
	}
}

func TestSkipCrossTopicUsesScheduleRule(t *testing.T) {
	h, store := newTestHandler(t)
	scheduleQty, schedulePeriod := 10, 3600
	crossQty, crossPeriod := 1, 3600
	if _, err := store.CreateTarget(storage.Target{
		Adapter:                    "slog",
		Name:                       "ops",
		ConsolidationQuantity:      &crossQty,
		ConsolidationPeriodSeconds: &crossPeriod,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.AddTopic(storage.TopicConfig{
		Topic: "infra.storage",
		Routes: []storage.RoutingRule{{
			Severity: "info",
			OneTime:  true,
			Levels: []storage.EscalationLevel{{
				Level:          0,
				SkipCrossTopic: true,
				Targets: []storage.LevelTarget{{
					Adapter:                    "slog",
					Target:                     "ops",
					ConsolidationQuantity:      &scheduleQty,
					ConsolidationPeriodSeconds: &schedulePeriod,
				}},
			}},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	first := testNotify("n-1", "info")
	if err := h.Submit(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	second := testNotify("n-2", "info")
	second.Subject = "other"
	if err := h.Submit(context.Background(), second); err != nil {
		t.Fatal(err)
	}
	held, err := store.ListHeldMessages()
	if err != nil {
		t.Fatal(err)
	}
	if len(held) != 0 {
		t.Fatalf("skip cross-topic still held: %#v", held)
	}
}
