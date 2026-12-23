package core

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nigel-42/klaxoff/internal/effluent"
	"github.com/nigel-42/klaxoff/internal/storage"
)

func TestDifferentTargetsSendConcurrently(t *testing.T) {
	h, store := newTestHandler(t)
	started := make(chan string, 2)
	release := make(chan struct{})
	adapter := &blockEffluent{testEffluent: testEffluent{name: "slog"}, started: started, release: release}
	h.Adapters = map[string]effluent.Adapter{"slog": adapter}
	h.SendConcurrency = 10
	repeat := 60
	addTopicRoutes(t, store, "infra.storage", storage.RoutingRule{
		Severity: "critical",
		Levels: []storage.EscalationLevel{{
			Level: 0,
			Targets: []storage.LevelTarget{
				{Adapter: "slog", Target: "ops", RepeatSeconds: &repeat},
				{Adapter: "slog", Target: "lead", RepeatSeconds: &repeat},
			},
		}},
	})

	notice := testNotify("n-1", "critical")
	if err := h.Submit(context.Background(), notice); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		done <- h.ProcessDueScheduledMessages(context.Background(), notice.Time)
	}()

	got := map[string]bool{}
	deadline := time.After(2 * time.Second)
	for len(got) < 2 {
		select {
		case target := <-started:
			got[target] = true
		case <-deadline:
			t.Fatalf("sends did not overlap, started=%v", got)
		}
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestOneTargetMessagesStayInOrder(t *testing.T) {
	h, store := newTestHandler(t)
	adapter := &orderEffluent{testEffluent: testEffluent{name: "slog"}}
	h.Adapters = map[string]effluent.Adapter{"slog": adapter}
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	if _, err := store.CreateTarget(storage.Target{Adapter: "slog", Name: "ops"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddScheduledMessage(storage.ScheduledMessage{
		DueAt: now, Payload: "one", Adapter: "slog", Target: "ops",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddScheduledMessage(storage.ScheduledMessage{
		DueAt: now, Payload: "two", Adapter: "slog", Target: "ops",
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.ProcessDueScheduledMessages(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	if got := adapter.payloads(); len(got) != 2 || got[0] != "one" || got[1] != "two" {
		t.Fatalf("send order = %#v, want one then two", got)
	}
}

func TestSendConcurrencyCapLimitsRunningSends(t *testing.T) {
	h, store := newTestHandler(t)
	var running, maxRunning atomic.Int32
	release := make(chan struct{})
	adapter := &countEffluent{
		testEffluent: testEffluent{name: "slog"},
		running:      &running,
		maxRunning:   &maxRunning,
		release:      release,
	}
	h.Adapters = map[string]effluent.Adapter{"slog": adapter}
	h.SendConcurrency = 1
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	for _, name := range []string{"a", "b"} {
		if _, err := store.CreateTarget(storage.Target{Adapter: "slog", Name: name}); err != nil {
			t.Fatal(err)
		}
		if _, err := store.AddScheduledMessage(storage.ScheduledMessage{
			DueAt: now, Payload: name, Adapter: "slog", Target: name,
		}); err != nil {
			t.Fatal(err)
		}
	}

	done := make(chan error, 1)
	go func() {
		done <- h.ProcessDueScheduledMessages(context.Background(), now)
	}()
	deadline := time.Now().Add(2 * time.Second)
	for running.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(30 * time.Millisecond)
	if maxRunning.Load() != 1 {
		t.Fatalf("max running sends = %d, want 1", maxRunning.Load())
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

type blockEffluent struct {
	testEffluent
	started chan string
	release chan struct{}
}

func (a *blockEffluent) Send(ctx context.Context, delivery effluent.Delivery) error {
	a.started <- delivery.Target
	select {
	case <-a.release:
	case <-ctx.Done():
		return ctx.Err()
	}
	return a.testEffluent.Send(ctx, delivery)
}

type orderEffluent struct {
	testEffluent
	mu    sync.Mutex
	order []string
}

func (a *orderEffluent) Send(ctx context.Context, delivery effluent.Delivery) error {
	a.mu.Lock()
	a.order = append(a.order, delivery.Payload)
	a.mu.Unlock()
	return a.testEffluent.Send(ctx, delivery)
}

func (a *orderEffluent) payloads() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]string, len(a.order))
	copy(out, a.order)
	return out
}

type countEffluent struct {
	testEffluent
	running    *atomic.Int32
	maxRunning *atomic.Int32
	release    chan struct{}
}

func (a *countEffluent) Send(ctx context.Context, delivery effluent.Delivery) error {
	n := a.running.Add(1)
	for {
		cur := a.maxRunning.Load()
		if n <= cur || a.maxRunning.CompareAndSwap(cur, n) {
			break
		}
	}
	defer a.running.Add(-1)
	select {
	case <-a.release:
	case <-ctx.Done():
		return ctx.Err()
	}
	return a.testEffluent.Send(ctx, delivery)
}
