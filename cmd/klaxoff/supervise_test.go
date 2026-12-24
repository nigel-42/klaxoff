package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/nigel-42/klaxoff/internal/core"
	"github.com/nigel-42/klaxoff/internal/influent"
	"github.com/nigel-42/klaxoff/internal/storage"
)

func TestAdapterDeclaredDeadStopsRestarting(t *testing.T) {
	adapter := newTestAdapter()
	adapter.panicOnStart = true
	cfg := fastSupervisionConfig()
	cfg.SupervisionDeadAfterFailures = 3
	_, supervisor, cancel, done := startSupervisedServe(t, adapter, cfg)
	defer stopServe(t, cancel, done)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if supervisor.Dead(testAdapterName) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !supervisor.Dead(testAdapterName) {
		t.Fatal("adapter was not declared dead")
	}
	count := adapter.startCount.Load()
	time.Sleep(150 * time.Millisecond)
	if adapter.startCount.Load() != count {
		t.Fatalf("dead adapter restarted: start count %d -> %d", count, adapter.startCount.Load())
	}
}

func TestManualRestartAfterDead(t *testing.T) {
	adapter := newTestAdapter()
	adapter.panicOnStart = true
	cfg := fastSupervisionConfig()
	cfg.SupervisionDeadAfterFailures = 2
	_, supervisor, cancel, done := startSupervisedServe(t, adapter, cfg)
	defer stopServe(t, cancel, done)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if supervisor.Dead(testAdapterName) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !supervisor.Dead(testAdapterName) {
		t.Fatal("adapter was not declared dead")
	}

	adapter.mu.Lock()
	adapter.panicOnStart = false
	adapter.mu.Unlock()
	before := adapter.startCount.Load()
	if err := supervisor.Restart(testAdapterName); err != nil {
		t.Fatal(err)
	}

	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if adapter.startCount.Load() > before && !supervisor.Dead(testAdapterName) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("manual restart did not revive dead adapter, starts=%d dead=%v", adapter.startCount.Load(), supervisor.Dead(testAdapterName))
}

func TestManualRestartStopsAndStartsRunningAdapter(t *testing.T) {
	adapter := newTestAdapter()
	_, supervisor, cancel, done := startSupervisedServe(t, adapter, fastSupervisionConfig())
	defer stopServe(t, cancel, done)

	select {
	case <-adapter.Started():
	case <-time.After(2 * time.Second):
		t.Fatal("adapter did not start")
	}
	before := adapter.startCount.Load()
	if err := supervisor.Restart(testAdapterName); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if adapter.startCount.Load() > before {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("manual restart did not start adapter again, starts=%d", adapter.startCount.Load())
}

func TestCoreFailureDeadAndRecoveryNotices(t *testing.T) {
	adapter := newTestAdapter()
	adapter.startErr = errors.New("runtime failed")
	store, _, cancel, done := startSupervisedServe(t, adapter, fastSupervisionConfig())
	defer stopServe(t, cancel, done)

	select {
	case <-adapter.Started():
	case <-time.After(2 * time.Second):
		t.Fatal("adapter did not recover after runtime error")
	}

	deadline := time.Now().Add(2 * time.Second)
	var opened *storage.Case
	for time.Now().Before(deadline) {
		var err error
		opened, err = store.FindOpenCase(core.CoreFailureSource, core.AdapterFailureSubject(core.DirectionInfluent, testAdapterName))
		if err != nil {
			t.Fatal(err)
		}
		if opened != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if opened == nil || opened.Severity != core.SeverityWarning {
		t.Fatalf("failure case = %#v, want warning", opened)
	}

	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		found, err := store.FindOpenCase(core.CoreFailureSource, core.AdapterFailureSubject(core.DirectionInfluent, testAdapterName))
		if err != nil {
			t.Fatal(err)
		}
		if found == nil {
			logs, err := store.ReadInputLog()
			if err != nil {
				t.Fatal(err)
			}
			if !logContains(logs, "klaxoff.notify") || !logContains(logs, "klaxoff.resolve") {
				t.Fatalf("input log missing failure or recovery notice: %#v", logs)
			}
			if !logContains(logs, "klaxoffCore.influent.test") {
				t.Fatalf("input log missing failure topic: %#v", logs)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("recovery resolve did not close the failure case")
}

func TestDeadAdapterWritesCriticalNotice(t *testing.T) {
	adapter := newTestAdapter()
	adapter.panicOnStart = true
	cfg := fastSupervisionConfig()
	cfg.SupervisionDeadAfterFailures = 2
	store, supervisor, cancel, done := startSupervisedServe(t, adapter, cfg)
	defer stopServe(t, cancel, done)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if supervisor.Dead(testAdapterName) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !supervisor.Dead(testAdapterName) {
		t.Fatal("adapter was not declared dead")
	}
	deadline = time.Now().Add(2 * time.Second)
	var logs []storage.InputLogEntry
	for time.Now().Before(deadline) {
		var err error
		logs, err = store.ReadInputLog()
		if err != nil {
			t.Fatal(err)
		}
		if logContains(logs, `"severity":"critical"`) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("dead notice missing critical severity: %#v", logs)
}

type failingSink struct{}

func (failingSink) Submit(ctx context.Context, notice core.Notice) error {
	return errors.New("notice store unavailable")
}

func TestCoreNoticeFailureDoesNotStopSupervisor(t *testing.T) {
	adapter := newTestAdapter()
	adapter.startErr = errors.New("runtime failed")

	ctx, cancel := context.WithCancel(context.Background())
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	supervisor := newSupervisor(fastSupervisionConfig(), failingSink{}, logger)
	item := preparedAdapter{
		name:    testAdapterName,
		factory: func() influent.Adapter { return adapter },
		adapter: adapter,
	}
	supervised := supervisor.Add(influentItem(item, failingSink{}))
	done := make(chan struct{})
	go func() {
		supervisor.Run(ctx, supervised)
		close(done)
	}()
	defer func() {
		cancel()
		<-done
	}()

	select {
	case <-adapter.Started():
	case <-time.After(2 * time.Second):
		t.Fatal("supervisor stopped after core notice failure")
	}
}

func TestHealthyCheckResetsSupervisionBackoff(t *testing.T) {
	adapter := newTestAdapter()
	adapter.failStarts = 2
	cfg := fastSupervisionConfig()
	_, supervisor, cancel, done := startSupervisedServe(t, adapter, cfg)
	defer stopServe(t, cancel, done)

	deadline := time.Now().Add(2 * time.Second)
	grew := false
	for time.Now().Before(deadline) {
		if supervisor.Backoff(testAdapterName) > cfg.SupervisionRestartBackoffInitial {
			grew = true
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !grew {
		t.Fatalf("backoff = %s, want growth above initial %s", supervisor.Backoff(testAdapterName), cfg.SupervisionRestartBackoffInitial)
	}

	select {
	case <-adapter.Started():
	case <-time.After(2 * time.Second):
		t.Fatal("adapter did not recover after failures")
	}

	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if supervisor.Backoff(testAdapterName) == cfg.SupervisionRestartBackoffInitial {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("backoff = %s, want reset to initial %s after healthy check", supervisor.Backoff(testAdapterName), cfg.SupervisionRestartBackoffInitial)
}

func logContains(logs []storage.InputLogEntry, needle string) bool {
	for _, entry := range logs {
		if strings.Contains(entry.Payload, needle) {
			return true
		}
	}
	return false
}
