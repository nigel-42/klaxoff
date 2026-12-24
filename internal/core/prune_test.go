package core

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nigel-42/klaxoff/internal/storage"
)

func TestLogPrunerRunsImmediatelyOnStartup(t *testing.T) {
	h, store := newTestHandler(t)
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	h.Now = func() time.Time { return now }
	if _, err := store.AppendInputLog(storage.InputLogEntry{ReceivedAt: now.Add(-40 * 24 * time.Hour), Payload: "old"}); err != nil {
		t.Fatal(err)
	}

	started := make(chan struct{})
	h.logPruneWait = func(ctx context.Context, d time.Duration) bool {
		close(started)
		<-ctx.Done()
		return false
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.RunLogPruner(ctx)
	}()

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("startup prune pass did not run")
	}
	inputs, err := store.ReadInputLog()
	if err != nil {
		t.Fatal(err)
	}
	if len(inputs) != 0 {
		t.Fatalf("startup prune left %#v", inputs)
	}
	cancel()
	<-done
}

func TestLogPrunerRereadsStoredIntervalEachCycle(t *testing.T) {
	h, store := newTestHandler(t)
	if err := store.SetMessageLogPruneIntervalSeconds(7); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var waits []time.Duration
	cycle := 0
	h.logPruneWait = func(ctx context.Context, d time.Duration) bool {
		mu.Lock()
		waits = append(waits, d)
		cycle++
		n := cycle
		mu.Unlock()
		if n == 1 {
			if err := store.SetMessageLogPruneIntervalSeconds(3); err != nil {
				t.Errorf("SetMessageLogPruneIntervalSeconds: %v", err)
			}
			return true
		}
		<-ctx.Done()
		return false
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.RunLogPruner(ctx)
	}()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(waits)
		mu.Unlock()
		if n >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done

	mu.Lock()
	defer mu.Unlock()
	if len(waits) < 2 {
		t.Fatalf("waits = %v, want at least two interval reads", waits)
	}
	if waits[0] != 7*time.Second {
		t.Fatalf("first interval = %s, want 7s", waits[0])
	}
	if waits[1] != 3*time.Second {
		t.Fatalf("second interval = %s, want 3s after runtime update", waits[1])
	}
}

func TestLogPrunePassRunsIndependentOperations(t *testing.T) {
	h, store := newTestHandler(t)
	wrapped := &pruneProbeStore{Storage: store, failInput: true}
	h.Store = wrapped

	h.runLogPrunePass(context.Background())
	if wrapped.inputCalls.Load() != 1 || wrapped.outputCalls.Load() != 1 || wrapped.tokenCalls.Load() != 1 {
		t.Fatalf("calls input=%d output=%d tokens=%d, want each once", wrapped.inputCalls.Load(), wrapped.outputCalls.Load(), wrapped.tokenCalls.Load())
	}
}

func TestLogPrunerPanicRestartsWithBackoff(t *testing.T) {
	h, store := newTestHandler(t)
	h.SupervisionRestartBackoffInitial = 20 * time.Millisecond
	h.SupervisionRestartBackoffMax = 40 * time.Millisecond
	h.SupervisionDeadAfterFailures = 5
	wrapped := &pruneProbeStore{Storage: store, panicInputOnce: true}
	h.Store = wrapped

	var mu sync.Mutex
	var backoffs []time.Duration
	h.logPruneBackoffWait = func(ctx context.Context, d time.Duration) bool {
		mu.Lock()
		backoffs = append(backoffs, d)
		mu.Unlock()
		return true
	}
	startedWait := make(chan struct{})
	var waitOnce sync.Once
	h.logPruneWait = func(ctx context.Context, d time.Duration) bool {
		waitOnce.Do(func() { close(startedWait) })
		<-ctx.Done()
		return false
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.RunLogPruner(ctx)
	}()

	select {
	case <-startedWait:
	case <-time.After(2 * time.Second):
		t.Fatal("pruner did not restart after panic")
	}
	cancel()
	<-done

	if wrapped.inputCalls.Load() < 2 {
		t.Fatalf("input prune calls = %d, want restart after panic", wrapped.inputCalls.Load())
	}
	mu.Lock()
	defer mu.Unlock()
	if len(backoffs) == 0 || backoffs[0] != 20*time.Millisecond {
		t.Fatalf("backoff = %v, want initial 20ms", backoffs)
	}
	logs, err := store.ReadInputLog()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, entry := range logs {
		if bytes.Contains([]byte(entry.Payload), []byte("klaxoffCore.logPruningFailed")) && bytes.Contains([]byte(entry.Payload), []byte(`"severity":"warning"`)) {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected warning notice after supervised restart, logs=%#v", logs)
	}
}

func TestLogPrunerCriticalWhenRetriesExhausted(t *testing.T) {
	h, store := newTestHandler(t)
	h.SupervisionRestartBackoffInitial = time.Millisecond
	h.SupervisionRestartBackoffMax = time.Millisecond
	h.SupervisionDeadAfterFailures = 2
	h.Store = &pruneProbeStore{Storage: store, panicInputAlways: true}
	h.logPruneBackoffWait = func(ctx context.Context, d time.Duration) bool { return true }

	done := make(chan struct{})
	go func() {
		defer close(done)
		h.RunLogPruner(context.Background())
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("pruner did not stop after exhausted retries")
	}

	logs, err := store.ReadInputLog()
	if err != nil {
		t.Fatal(err)
	}
	var sawWarning, sawCritical bool
	for _, entry := range logs {
		if !bytes.Contains([]byte(entry.Payload), []byte("klaxoffCore.logPruningFailed")) {
			continue
		}
		if !bytes.Contains([]byte(entry.Payload), []byte(`"source":"klaxoffCore"`)) || !bytes.Contains([]byte(entry.Payload), []byte(`"subject":"logPruning"`)) {
			t.Fatalf("notice payload = %s", entry.Payload)
		}
		if bytes.Contains([]byte(entry.Payload), []byte(`"severity":"warning"`)) {
			sawWarning = true
		}
		if bytes.Contains([]byte(entry.Payload), []byte(`"severity":"critical"`)) {
			sawCritical = true
		}
	}
	if !sawWarning {
		t.Fatal("expected warning on supervised restart")
	}
	if !sawCritical {
		t.Fatal("expected critical when retries are exhausted")
	}
}

func TestLogPrunerShutdownWaitsForInProgressPass(t *testing.T) {
	h, store := newTestHandler(t)
	release := make(chan struct{})
	entered := make(chan struct{})
	wrapped := &pruneProbeStore{Storage: store, blockInput: entered, releaseInput: release}
	h.Store = wrapped
	h.logPruneWait = func(ctx context.Context, d time.Duration) bool {
		<-ctx.Done()
		return false
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.RunLogPruner(ctx)
	}()

	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("prune pass did not start")
	}
	cancel()
	select {
	case <-done:
		t.Fatal("pruner returned before the in-progress pass finished")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("pruner did not finish after the in-progress pass completed")
	}
}

func TestLogPruningFailedRoutesAndFallsBackToSlog(t *testing.T) {
	h, store := newTestHandler(t)
	seedCaseRoute(t, store, "klaxoffCore.logPruningFailed", "warning")
	h.Store = &pruneProbeStore{Storage: store, failInput: true}

	h.runLogPrunePass(context.Background())
	due, err := store.ListDueScheduledMessages(h.now().Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if len(due) == 0 {
		t.Fatal("expected routed klaxoffCore.logPruningFailed notice to schedule a send")
	}
	if due[0].Topic != "klaxoffCore.logPruningFailed" || due[0].Subject != "logPruning" {
		t.Fatalf("scheduled = %#v", due[0])
	}

	h2, store2 := newTestHandler(t)
	var buf bytes.Buffer
	h2.Logger = slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn}))
	h2.Store = &pruneProbeStore{Storage: store2, failOutput: true}
	h2.runLogPrunePass(context.Background())
	if !bytes.Contains(buf.Bytes(), []byte("internal topic has no matching route")) {
		t.Fatalf("unrouted topic log = %q", buf.String())
	}
	if bytes.Contains(buf.Bytes(), []byte("klaxoffCore.missingTopic")) {
		t.Fatalf("unrouted internal topic emitted missingTopic: %q", buf.String())
	}
}

func TestLogPrunePassErrorEmitsWarning(t *testing.T) {
	h, store := newTestHandler(t)
	seedCaseRoute(t, store, "klaxoffCore.logPruningFailed", "warning")
	h.Store = &pruneProbeStore{Storage: store, failTokens: true}
	h.runLogPrunePass(context.Background())
	due, err := store.ListDueScheduledMessages(h.now().Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 1 || due[0].Severity != SeverityWarning {
		t.Fatalf("scheduled = %#v, want one warning", due)
	}
}

type pruneProbeStore struct {
	storage.Storage
	failInput        bool
	failOutput       bool
	failTokens       bool
	panicInputOnce   bool
	panicInputAlways bool
	blockInput       chan struct{}
	releaseInput     chan struct{}
	inputCalls       atomic.Int32
	outputCalls      atomic.Int32
	tokenCalls       atomic.Int32
	panicked         atomic.Bool
}

func (s *pruneProbeStore) PruneInputLog(now time.Time) error {
	s.inputCalls.Add(1)
	if s.blockInput != nil {
		close(s.blockInput)
		<-s.releaseInput
	}
	if s.panicInputAlways {
		panic("input prune boom")
	}
	if s.panicInputOnce && s.panicked.CompareAndSwap(false, true) {
		panic("input prune boom")
	}
	if s.failInput {
		return errors.New("input prune failed")
	}
	return s.Storage.PruneInputLog(now)
}

func (s *pruneProbeStore) PruneOutputLog(now time.Time) error {
	s.outputCalls.Add(1)
	if s.failOutput {
		return errors.New("output prune failed")
	}
	return s.Storage.PruneOutputLog(now)
}

func (s *pruneProbeStore) PruneExpiredActionTokens(now time.Time) error {
	s.tokenCalls.Add(1)
	if s.failTokens {
		return errors.New("token prune failed")
	}
	return s.Storage.PruneExpiredActionTokens(now)
}
