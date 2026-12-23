package core

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/nigel-42/klaxoff/internal/effluent"
	"github.com/nigel-42/klaxoff/internal/storage"
)

func TestFailedSendSchedulesAdapterBackoffAndLogsAttempt(t *testing.T) {
	h, store := newTestHandler(t)
	adapter := &testEffluent{name: "slog", fail: fmt.Errorf("smtp down")}
	h.Adapters = map[string]effluent.Adapter{"slog": adapter}
	seedCaseRoute(t, store, "infra.storage", "critical")

	notice := testNotify("n-1", "critical")
	if err := h.Submit(context.Background(), notice); err != nil {
		t.Fatal(err)
	}
	if err := h.ProcessDueScheduledMessages(context.Background(), notice.Time); err != nil {
		t.Fatal(err)
	}
	outbox, err := store.ListOutboxEntries()
	if err != nil {
		t.Fatal(err)
	}
	if len(outbox) != 1 {
		t.Fatalf("outbox = %#v", outbox)
	}
	if outbox[0].AttemptCount != 1 {
		t.Fatalf("attempt count = %d, want 1", outbox[0].AttemptCount)
	}
	if !outbox[0].NextAttemptAt.Equal(notice.Time.Add(time.Minute)) {
		t.Fatalf("next attempt = %v, want %v", outbox[0].NextAttemptAt, notice.Time.Add(time.Minute))
	}
	logs, err := store.ReadOutputLog()
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) != 1 || logs[0].Result != "failed" {
		t.Fatalf("output log = %#v", logs)
	}
}

func TestGiveUpWritesDeliveryFailedAndSlogsWhenUnrouted(t *testing.T) {
	h, store := newTestHandler(t)
	var buf bytes.Buffer
	h.Logger = slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn}))
	adapter := &giveUpEffluent{testEffluent: testEffluent{name: "slog", fail: fmt.Errorf("smtp down")}}
	h.Adapters = map[string]effluent.Adapter{"slog": adapter}
	seedCaseRoute(t, store, "infra.storage", "critical")

	notice := testNotify("n-1", "critical")
	if err := h.Submit(context.Background(), notice); err != nil {
		t.Fatal(err)
	}
	if err := h.ProcessDueScheduledMessages(context.Background(), notice.Time); err != nil {
		t.Fatal(err)
	}
	later := notice.Time.Add(time.Second)
	h.Now = func() time.Time { return later }
	if err := h.ProcessDueOutboxEntries(context.Background(), later); err != nil {
		t.Fatal(err)
	}
	outbox, err := store.ListOutboxEntries()
	if err != nil {
		t.Fatal(err)
	}
	if len(outbox) != 0 {
		t.Fatalf("give-up left outbox: %#v", outbox)
	}
	if !bytes.Contains(buf.Bytes(), []byte("klaxoffCore.deliveryFailed")) {
		t.Fatalf("unrouted deliveryFailed was not written to slog: %s", buf.String())
	}
}

func TestMuteDropsOutboxReattempt(t *testing.T) {
	h, store := newTestHandler(t)
	adapter := &testEffluent{name: "slog", fail: fmt.Errorf("smtp down")}
	h.Adapters = map[string]effluent.Adapter{"slog": adapter}
	repeat := 60
	addTopicRoutes(t, store, "infra.storage", storage.RoutingRule{
		Severity: "critical",
		Levels: []storage.EscalationLevel{{
			Level: 0,
			Targets: []storage.LevelTarget{{
				Adapter: "slog", Target: "ops", RepeatSeconds: &repeat,
				Mutes: []storage.MuteRule{{StartTime: "12:01", EndTime: "13:00"}},
			}},
		}},
	})
	notice := testNotify("n-1", "critical")
	if err := h.Submit(context.Background(), notice); err != nil {
		t.Fatal(err)
	}
	if err := h.ProcessDueScheduledMessages(context.Background(), notice.Time); err != nil {
		t.Fatal(err)
	}
	adapter.fail = nil
	later := notice.Time.Add(time.Minute)
	h.Now = func() time.Time { return later }
	if err := h.ProcessDueOutboxEntries(context.Background(), later); err != nil {
		t.Fatal(err)
	}
	if len(adapter.sent()) != 1 {
		t.Fatalf("muted reattempt still sent: %#v", adapter.sent())
	}
	outbox, err := store.ListOutboxEntries()
	if err != nil {
		t.Fatal(err)
	}
	if len(outbox) != 0 {
		t.Fatalf("muted reattempt left outbox: %#v", outbox)
	}
	logs, err := store.ReadOutputLog()
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) != 2 || logs[1].Result != "dropped" {
		t.Fatalf("output log = %#v", logs)
	}
}

type giveUpEffluent struct {
	testEffluent
}

func (a *giveUpEffluent) Backoff(attempt int) time.Duration { return time.Millisecond }
func (a *giveUpEffluent) GiveUpAfter() time.Duration        { return time.Millisecond }
func (a *giveUpEffluent) DeadAfterConsecutiveFailures() int { return 100 }
