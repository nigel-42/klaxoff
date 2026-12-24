package core

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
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

func TestShutdownInterruptedSendLeavesOutboxUntouched(t *testing.T) {
	h, store := newTestHandler(t)
	started := make(chan struct{})
	adapter := &blockEffluent{
		testEffluent: testEffluent{name: "slog"},
		started:      make(chan string, 1),
		release:      make(chan struct{}),
	}
	_ = started
	h.Adapters = map[string]effluent.Adapter{"slog": adapter}
	seedCaseRoute(t, store, "infra.storage", "critical")

	notice := testNotify("n-1", "critical")
	if err := h.Submit(context.Background(), notice); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- h.ProcessDueScheduledMessages(ctx, notice.Time)
	}()
	select {
	case <-adapter.started:
	case <-time.After(2 * time.Second):
		t.Fatal("send did not start")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	outbox, err := store.ListOutboxEntries()
	if err != nil {
		t.Fatal(err)
	}
	if len(outbox) != 1 {
		t.Fatalf("shutdown left outbox = %#v, want the interrupted send", outbox)
	}
	logs, err := store.ReadOutputLog()
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) != 0 {
		t.Fatalf("shutdown wrote output log rows: %#v", logs)
	}
}

func TestFailedDeliveryReceiptCountsTowardTargetDeath(t *testing.T) {
	h, store := newTestHandler(t)
	adapter := &deadAfterEffluent{testEffluent: testEffluent{name: "slog", receipts: true}, deadAfter: 2}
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
	if err := h.DeliveryReceipt(context.Background(), effluent.Receipt{OutboxID: outbox[0].ID, Failed: true, Value: "bounce"}); err != nil {
		t.Fatal(err)
	}
	dead, err := store.TargetDead("slog", "ops")
	if err != nil {
		t.Fatal(err)
	}
	if dead {
		t.Fatal("target died after one failed receipt")
	}

	later := notice.Time.Add(time.Minute)
	h.Now = func() time.Time { return later }
	if err := h.ProcessDueOutboxEntries(context.Background(), later); err != nil {
		t.Fatal(err)
	}
	outbox, err = store.ListOutboxEntries()
	if err != nil {
		t.Fatal(err)
	}
	if len(outbox) != 1 {
		t.Fatalf("retry outbox = %#v", outbox)
	}
	if err := h.DeliveryReceipt(context.Background(), effluent.Receipt{OutboxID: outbox[0].ID, Failed: true, Value: "bounce"}); err != nil {
		t.Fatal(err)
	}
	dead, err = store.TargetDead("slog", "ops")
	if err != nil {
		t.Fatal(err)
	}
	if !dead {
		t.Fatal("failed receipts did not mark the target dead")
	}
}

func TestDigestOutputLogLeavesCaseIDEmpty(t *testing.T) {
	h, store := newTestHandler(t)
	adapter := &testEffluent{name: "slog"}
	h.Adapters = map[string]effluent.Adapter{"slog": adapter}
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	if _, err := store.CreateTarget(storage.Target{Adapter: "slog", Name: "ops"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddScheduledMessage(storage.ScheduledMessage{
		DueAt:   now,
		Adapter: "slog",
		Target:  "ops",
		DeliveryContent: storage.DeliveryContent{
			Kind: storage.KindDigest,
			Digest: []storage.DigestItem{
				{NoticeID: "a", Title: "one", Times: []time.Time{now}},
				{NoticeID: "b", Title: "two", Times: []time.Time{now}},
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.ProcessDueScheduledMessages(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	logs, err := store.ReadOutputLog()
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) != 1 || logs[0].CaseID != nil {
		t.Fatalf("digest output log = %#v, want empty case_id", logs)
	}
}

func TestPublishHandlersReplaceLists(t *testing.T) {
	h, store := newTestHandler(t)
	if err := h.PublishSources(context.Background(), "http", []string{"src-a"}); err != nil {
		t.Fatal(err)
	}
	sources, err := store.ListSources("http")
	if err != nil {
		t.Fatal(err)
	}
	if len(sources) != 1 || sources[0] != "src-a" {
		t.Fatalf("sources = %#v", sources)
	}
	if err := h.PublishTargets(context.Background(), "slog", []string{"ops"}); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetTarget("slog", "ops")
	if err != nil {
		t.Fatal(err)
	}
	if got == nil {
		t.Fatal("published target missing")
	}
	if err := h.PublishAckSources(context.Background(), "http-ack", []string{"web"}); err != nil {
		t.Fatal(err)
	}
	ackSources, err := store.ListAckSources("http-ack")
	if err != nil {
		t.Fatal(err)
	}
	if len(ackSources) != 1 || ackSources[0] != "web" {
		t.Fatalf("ack sources = %#v", ackSources)
	}
}

func TestPublishAckSourcesFailureEmitsWarning(t *testing.T) {
	h, store := newTestHandler(t)
	err := BoundAckSourcePublisher{Handler: h, Adapter: ""}.PublishAckSources(context.Background(), []string{"web"})
	if err == nil {
		t.Fatal("expected publish ack sources to fail")
	}
	logs, err := store.ReadInputLog()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, entry := range logs {
		if strings.Contains(entry.Payload, ackSourceUpdateFailure) {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected %s warning in input log, got %#v", ackSourceUpdateFailure, logs)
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
