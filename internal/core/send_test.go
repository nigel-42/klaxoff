package core

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/nigel-42/klaxoff/internal/effluent"
	"github.com/nigel-42/klaxoff/internal/storage"
)

type testEffluent struct {
	mu       sync.Mutex
	name     string
	receipts bool
	fail     error
	sends    []effluent.Delivery
}

func (a *testEffluent) Name() string { return a.name }

func (a *testEffluent) Prepare(ctx context.Context, opts effluent.Options) error { return nil }

func (a *testEffluent) Start(ctx context.Context) error {
	<-ctx.Done()
	return nil
}

func (a *testEffluent) Health(ctx context.Context) error { return nil }

func (a *testEffluent) ValidateConfig(raw json.RawMessage) (json.RawMessage, error) {
	return raw, nil
}

func (a *testEffluent) SupportsDeliveryReceipts() bool { return a.receipts }

func (a *testEffluent) Backoff(attempt int) time.Duration { return time.Minute }

func (a *testEffluent) GiveUpAfter() time.Duration { return time.Hour }

func (a *testEffluent) DeadAfterConsecutiveFailures() int { return 100 }

func (a *testEffluent) Send(ctx context.Context, delivery effluent.Delivery) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sends = append(a.sends, delivery)
	return a.fail
}

func (a *testEffluent) sent() []effluent.Delivery {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]effluent.Delivery, len(a.sends))
	copy(out, a.sends)
	return out
}

func TestDueMessageMovesToOutboxBeforeBestEffortSend(t *testing.T) {
	h, store := newTestHandler(t)
	adapter := &testEffluent{name: "slog"}
	h.Adapters = map[string]effluent.Adapter{"slog": adapter}
	seedCaseRoute(t, store, "infra.storage", "critical")

	notice := testNotify("n-1", "critical")
	if err := h.Submit(context.Background(), notice); err != nil {
		t.Fatal(err)
	}
	if err := h.ProcessDueScheduledMessages(context.Background(), notice.Time); err != nil {
		t.Fatal(err)
	}

	sends := adapter.sent()
	if len(sends) != 1 || sends[0].Target != "ops" {
		t.Fatalf("sends = %#v", sends)
	}
	due, err := store.ListDueScheduledMessages(notice.Time.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 0 {
		t.Fatalf("scheduled messages still due after send: %#v", due)
	}
	outbox, err := store.ListOutboxEntries()
	if err != nil {
		t.Fatal(err)
	}
	if len(outbox) != 0 {
		t.Fatalf("best-effort send left outbox entries: %#v", outbox)
	}
	opened := mustOpenCase(t, store, notice)
	pending, err := store.ListScheduledMessagesForCase(opened.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 {
		t.Fatalf("repeat after send = %#v, want 1", pending)
	}
}

func TestConfirmingAdapterLeavesOutboxUntilReceipt(t *testing.T) {
	h, store := newTestHandler(t)
	adapter := &testEffluent{name: "slog", receipts: true}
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
		t.Fatalf("confirming adapter outbox = %#v, want 1", outbox)
	}

	if err := h.DeliveryReceipt(context.Background(), effluent.Receipt{OutboxID: outbox[0].ID, Value: "ok"}); err != nil {
		t.Fatal(err)
	}
	outbox, err = store.ListOutboxEntries()
	if err != nil {
		t.Fatal(err)
	}
	if len(outbox) != 0 {
		t.Fatalf("receipt left outbox entries: %#v", outbox)
	}

	if err := h.DeliveryReceipt(context.Background(), effluent.Receipt{OutboxID: 99, Value: "late"}); err != nil {
		t.Fatalf("late receipt: %v", err)
	}
}

func TestFailedSendLeavesOutboxEntry(t *testing.T) {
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
	due, err := store.ListDueScheduledMessages(notice.Time.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 0 {
		t.Fatalf("failed send left scheduled messages: %#v", due)
	}
	outbox, err := store.ListOutboxEntries()
	if err != nil {
		t.Fatal(err)
	}
	if len(outbox) != 1 {
		t.Fatalf("failed send outbox = %#v, want 1", outbox)
	}
}

func TestRestartResendsUnconfirmedOutboxEntries(t *testing.T) {
	h, store := newTestHandler(t)
	adapter := &testEffluent{name: "slog", receipts: true}
	h.Adapters = map[string]effluent.Adapter{"slog": adapter}
	seedCaseRoute(t, store, "infra.storage", "critical")

	notice := testNotify("n-1", "critical")
	if err := h.Submit(context.Background(), notice); err != nil {
		t.Fatal(err)
	}
	if err := h.ProcessDueScheduledMessages(context.Background(), notice.Time); err != nil {
		t.Fatal(err)
	}
	if len(adapter.sent()) != 1 {
		t.Fatalf("first send count = %d", len(adapter.sent()))
	}

	restarted := &testEffluent{name: "slog", receipts: true}
	h.Adapters = map[string]effluent.Adapter{"slog": restarted}
	if err := h.recoverOutbox(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(restarted.sent()) != 1 {
		t.Fatalf("restart send count = %d, want 1", len(restarted.sent()))
	}
	outbox, err := store.ListOutboxEntries()
	if err != nil {
		t.Fatal(err)
	}
	if len(outbox) != 1 {
		t.Fatalf("restart cleared unconfirmed outbox: %#v", outbox)
	}
}

func mustOpenCase(t *testing.T, store *storage.Store, notice Notice) *storage.Case {
	t.Helper()
	opened, err := store.FindOpenCase(notice.Source, notice.Subject)
	if err != nil {
		t.Fatal(err)
	}
	if opened == nil {
		t.Fatal("expected open case")
	}
	return opened
}
