package core

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/nigel-42/klaxoff/internal/effluent"
)

func TestConsecutiveSendFailuresMarkTargetDead(t *testing.T) {
	h, store := newTestHandler(t)
	adapter := &deadAfterEffluent{testEffluent: testEffluent{name: "slog", fail: fmt.Errorf("smtp down")}, deadAfter: 2}
	h.Adapters = map[string]effluent.Adapter{"slog": adapter}
	seedCaseRoute(t, store, "infra.storage", "critical")

	notice := testNotify("n-1", "critical")
	if err := h.Submit(context.Background(), notice); err != nil {
		t.Fatal(err)
	}
	if err := h.ProcessDueScheduledMessages(context.Background(), notice.Time); err != nil {
		t.Fatal(err)
	}
	dead, err := store.TargetDead("slog", "ops")
	if err != nil {
		t.Fatal(err)
	}
	if dead {
		t.Fatal("target died after one failure")
	}

	later := notice.Time.Add(time.Minute)
	h.Now = func() time.Time { return later }
	if err := h.ProcessDueOutboxEntries(context.Background(), later); err != nil {
		t.Fatal(err)
	}
	dead, err = store.TargetDead("slog", "ops")
	if err != nil {
		t.Fatal(err)
	}
	if !dead {
		t.Fatal("target was not marked dead after consecutive failures")
	}
	pending, err := store.ListScheduledMessagesForTarget("slog", "ops")
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 0 {
		t.Fatalf("dead target still has scheduled messages: %#v", pending)
	}
	outbox, err := store.ListOutboxEntries()
	if err != nil {
		t.Fatal(err)
	}
	if len(outbox) != 0 {
		t.Fatalf("dead target still has outbox entries: %#v", outbox)
	}

	restarted := &Handler{Store: store, Now: h.Now, Adapters: h.Adapters}
	dead, err = restarted.Store.TargetDead("slog", "ops")
	if err != nil {
		t.Fatal(err)
	}
	if !dead {
		t.Fatal("dead target did not survive a restart")
	}
}

func TestDeadTargetIsNotScheduledOrConsolidated(t *testing.T) {
	h, store := newTestHandler(t)
	adapter := &testEffluent{name: "slog"}
	h.Adapters = map[string]effluent.Adapter{"slog": adapter}
	seedCaseRoute(t, store, "infra.storage", "critical")
	if err := store.MarkTargetDead("slog", "ops"); err != nil {
		t.Fatal(err)
	}

	notice := testNotify("n-1", "critical")
	if err := h.Submit(context.Background(), notice); err != nil {
		t.Fatal(err)
	}
	due, err := store.ListDueScheduledMessages(notice.Time.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 0 {
		t.Fatalf("dead target was scheduled: %#v", due)
	}
}

func TestRestartedTargetWaitsForNextRepeat(t *testing.T) {
	h, store := newTestHandler(t)
	adapter := &testEffluent{name: "slog"}
	h.Adapters = map[string]effluent.Adapter{"slog": adapter}
	seedCaseRoute(t, store, "infra.storage", "critical")

	notice := testNotify("n-1", "critical")
	if err := h.Submit(context.Background(), notice); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkTargetDead("slog", "ops"); err != nil {
		t.Fatal(err)
	}
	opened := mustOpenCase(t, store, notice)
	if err := store.RemoveScheduledMessagesForCase(opened.ID); err != nil {
		t.Fatal(err)
	}

	if err := h.RestartTarget("slog", "ops"); err != nil {
		t.Fatal(err)
	}
	dead, err := store.TargetDead("slog", "ops")
	if err != nil {
		t.Fatal(err)
	}
	if dead {
		t.Fatal("restarted target is still dead")
	}
	pending, err := store.ListScheduledMessagesForCase(opened.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 {
		t.Fatalf("restart pending = %#v, want next repeat", pending)
	}
	if !pending[0].DueAt.Equal(notice.Time.Add(60 * time.Second)) {
		t.Fatalf("restart due = %v, want next repeat at %v", pending[0].DueAt, notice.Time.Add(60*time.Second))
	}
	if err := h.ProcessDueScheduledMessages(context.Background(), notice.Time); err != nil {
		t.Fatal(err)
	}
	if len(adapter.sent()) != 0 {
		t.Fatalf("restarted target was sent immediately: %#v", adapter.sent())
	}
}

type deadAfterEffluent struct {
	testEffluent
	deadAfter int
}

func (a *deadAfterEffluent) Backoff(attempt int) time.Duration { return time.Minute }
func (a *deadAfterEffluent) GiveUpAfter() time.Duration        { return time.Hour }
func (a *deadAfterEffluent) DeadAfterConsecutiveFailures() int { return a.deadAfter }
func (a *deadAfterEffluent) Send(ctx context.Context, delivery effluent.Delivery) error {
	return a.testEffluent.Send(ctx, delivery)
}
