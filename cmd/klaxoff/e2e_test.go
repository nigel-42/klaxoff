package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nigel-42/klaxoff/internal/config"
	"github.com/nigel-42/klaxoff/internal/core"
	"github.com/nigel-42/klaxoff/internal/influent"
	"github.com/nigel-42/klaxoff/internal/storage"
)

func TestProcessUnknownEnabledPluginFailsLaunch(t *testing.T) {
	bin := buildKlaxoff(t)
	cmd := exec.Command(bin, "--influent-plugins", "missing", "--effluent-plugins", "slog")
	cmd.Dir = t.TempDir()
	cmd.Env = withoutKlaxoffEnv(os.Environ())
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected unknown influent plugin to fail launch, output=%q", out)
	}
	if !strings.Contains(string(out), `unknown influent plugin "missing"`) {
		t.Fatalf("output = %q, want unknown influent plugin", out)
	}
}

func TestProcessDoesNotEnableTestAdapter(t *testing.T) {
	bin := buildKlaxoff(t)
	cmd := exec.Command(bin, "--influent-plugins", "test", "--effluent-plugins", "slog")
	cmd.Dir = t.TempDir()
	cmd.Env = withoutKlaxoffEnv(os.Environ())
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected test adapter to fail launch, output=%q", out)
	}
	if !strings.Contains(string(out), `unknown influent plugin "test"`) {
		t.Fatalf("output = %q, want unknown influent plugin", out)
	}
}

func TestEnabledAdaptersStartAndStop(t *testing.T) {
	adapter := newTestAdapter()
	store, err := storage.Open(filepath.Join(t.TempDir(), "klaxoff.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	go func() {
		done <- serve(ctx, config.Config{InfluentPlugins: []string{testAdapterName}}, store, logger, registerTestAdapter(adapter), noEnv)
	}()

	select {
	case <-adapter.Started():
	case <-time.After(2 * time.Second):
		cancel()
		t.Fatal("enabled adapter did not start")
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serve: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("enabled adapter did not stop")
	}
}

func TestUnknownEnabledPluginFailsServe(t *testing.T) {
	store, err := storage.Open(filepath.Join(t.TempDir(), "klaxoff.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	err = serve(context.Background(), config.Config{InfluentPlugins: []string{"missing"}}, store, logger, influent.NewRegistry(), noEnv)
	if err == nil || !strings.Contains(err.Error(), `unknown influent plugin "missing"`) {
		t.Fatalf("serve err = %v, want unknown influent plugin", err)
	}
}

func TestPrepareErrorFailsLaunch(t *testing.T) {
	adapter := newTestAdapter()
	adapter.prepareErr = errors.New("bind failed")
	store, err := storage.Open(filepath.Join(t.TempDir(), "klaxoff.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	err = serve(context.Background(), config.Config{InfluentPlugins: []string{testAdapterName}}, store, logger, registerTestAdapter(adapter), noEnv)
	if err == nil || !strings.Contains(err.Error(), "bind failed") {
		t.Fatalf("serve err = %v, want prepare failure", err)
	}
}

func TestAdapterPanicRestarts(t *testing.T) {
	adapter := newTestAdapter()
	adapter.panicOnStart = true
	_, _, cancel, done := startServe(t, adapter)
	defer stopServe(t, cancel, done)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if adapter.startCount.Load() >= 2 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("adapter start count = %d, want restart after panic", adapter.startCount.Load())
}

func TestAdapterErrorRestarts(t *testing.T) {
	adapter := newTestAdapter()
	adapter.startErr = errors.New("runtime failed")
	_, _, cancel, done := startServe(t, adapter)
	defer stopServe(t, cancel, done)

	select {
	case <-adapter.Started():
	case <-time.After(2 * time.Second):
		t.Fatal("adapter did not restart after runtime error")
	}
	if adapter.startCount.Load() < 2 {
		t.Fatalf("adapter start count = %d, want restart after error", adapter.startCount.Load())
	}
}

func TestAdapterHealthcheckRestarts(t *testing.T) {
	adapter := newTestAdapter()
	_, _, cancel, done := startServe(t, adapter)
	defer stopServe(t, cancel, done)

	select {
	case <-adapter.Started():
	case <-time.After(2 * time.Second):
		t.Fatal("adapter did not start")
	}

	adapter.setHealthErr(errors.New("unhealthy"))
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if adapter.startCount.Load() >= 2 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("adapter start count = %d, want restart after healthcheck failures", adapter.startCount.Load())
}

func TestEndToEndSubmitThroughTestAdapter(t *testing.T) {
	adapter := newTestAdapter()
	dbPath := filepath.Join(t.TempDir(), "klaxoff.db")
	store, err := storage.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	repeat := 60
	if err := store.AddTopic(storage.TopicConfig{
		Topic: "wife.chores",
		Routes: []storage.RoutingRule{{
			Severity: "info",
			OneTime:  true,
			Levels:   []storage.EscalationLevel{{Level: 0, Targets: []storage.LevelTarget{{Adapter: "slog", Target: "ops"}}}},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.AddTopic(storage.TopicConfig{
		Topic: "infra.storage",
		Routes: []storage.RoutingRule{{
			Severity: "critical",
			Levels:   []storage.EscalationLevel{{Level: 0, Targets: []storage.LevelTarget{{Adapter: "slog", Target: "ops", RepeatSeconds: &repeat}}}},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateTarget(storage.Target{Adapter: "slog", Name: "ops"}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	go func() {
		done <- serve(ctx, config.Config{InfluentPlugins: []string{testAdapterName}}, store, logger, registerTestAdapter(adapter), noEnv)
	}()
	defer func() {
		cancel()
		<-done
	}()

	select {
	case <-adapter.Started():
	case <-time.After(2 * time.Second):
		t.Fatal("test adapter did not start")
	}

	when := time.Date(2026, 12, 22, 18, 0, 0, 0, time.UTC)
	notify := core.Notice{
		ID:       "e2e-1",
		Source:   "https://status.example/hypervisor1",
		Type:     core.TypeNotify,
		Subject:  "hypervisor1/disk6/low-space",
		Time:     when,
		Topic:    "infra.storage",
		Severity: "critical",
	}
	if err := adapter.Submit(context.Background(), notify); err != nil {
		t.Fatalf("submit notify: %v", err)
	}

	opened, err := store.FindOpenCase(notify.Source, notify.Subject)
	if err != nil {
		t.Fatal(err)
	}
	if opened == nil || opened.Severity != "critical" {
		t.Fatalf("saved case = %#v", opened)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		due, err := store.ListDueScheduledMessages(time.Now().UTC().Add(time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		outbox, err := store.ListOutboxEntries()
		if err != nil {
			t.Fatal(err)
		}
		if len(due) == 0 && len(outbox) >= 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("due message did not move to the outbox: scheduled=%#v outbox=%#v", due, outbox)
		}
		time.Sleep(10 * time.Millisecond)
	}

	oneTime := notify
	oneTime.ID = "e2e-2"
	oneTime.Subject = "dishes"
	oneTime.Topic = "wife.chores"
	oneTime.Severity = "info"
	if err := adapter.Submit(context.Background(), oneTime); err != nil {
		t.Fatalf("submit one-time: %v", err)
	}
	found, err := store.FindOpenCase(oneTime.Source, oneTime.Subject)
	if err != nil {
		t.Fatal(err)
	}
	if found != nil {
		t.Fatalf("one-time notice wrote a case: %#v", found)
	}

	resolve := core.Notice{
		ID:      "e2e-3",
		Source:  notify.Source,
		Type:    core.TypeResolve,
		Subject: notify.Subject,
		Time:    when.Add(time.Minute),
	}
	if err := adapter.Submit(context.Background(), resolve); err != nil {
		t.Fatalf("submit resolve: %v", err)
	}
	found, err = store.FindOpenCase(notify.Source, notify.Subject)
	if err != nil {
		t.Fatal(err)
	}
	if found != nil {
		t.Fatalf("case still open after resolve: %#v", found)
	}

	logs, err := store.ReadInputLog()
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) != 3 {
		t.Fatalf("input log count = %d, want 3", len(logs))
	}
}

func TestCompiledRegistryHasNoTestAdapter(t *testing.T) {
	enabled, err := influent.CompiledRegistry().Enable([]string{testAdapterName})
	if err == nil {
		t.Fatalf("production registry enabled test adapter: %#v", enabled)
	}
}

func fastSupervisionConfig() config.Config {
	cfg := config.Defaults()
	cfg.InfluentPlugins = []string{testAdapterName}
	cfg.SupervisionHealthPollInterval = 20 * time.Millisecond
	cfg.SupervisionHealthFailureThreshold = 3
	cfg.SupervisionRestartBackoffInitial = 20 * time.Millisecond
	cfg.SupervisionRestartBackoffMax = 40 * time.Millisecond
	cfg.SupervisionDeadAfterFailures = 10
	return cfg
}

func startServe(t *testing.T, adapter *testAdapter) (*storage.Store, *slog.Logger, context.CancelFunc, <-chan error) {
	t.Helper()
	store, supervisor, cancel, done := startSupervisedServe(t, adapter, fastSupervisionConfig())
	_ = supervisor
	return store, slog.New(slog.NewTextHandler(io.Discard, nil)), cancel, done
}

func startSupervisedServe(t *testing.T, adapter *testAdapter, cfg config.Config) (*storage.Store, *Supervisor, context.CancelFunc, <-chan error) {
	t.Helper()
	store, err := storage.Open(filepath.Join(t.TempDir(), "klaxoff.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	repeat := 60
	if err := store.AddTopic(storage.TopicConfig{
		Topic: core.AdapterFailureTopic(core.DirectionInfluent, testAdapterName),
		Routes: []storage.RoutingRule{
			{Severity: "warning", Levels: []storage.EscalationLevel{{Level: 0, Targets: []storage.LevelTarget{{Adapter: "slog", Target: "ops", RepeatSeconds: &repeat}}}}},
			{Severity: "critical", Levels: []storage.EscalationLevel{{Level: 0, Targets: []storage.LevelTarget{{Adapter: "slog", Target: "ops", RepeatSeconds: &repeat}}}}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateTarget(storage.Target{Adapter: "slog", Name: "ops"}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	supervisor, stop, err := startSupervisor(ctx, cfg, store, logger, registerTestAdapter(adapter), noEnv, nil)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		<-ctx.Done()
		stop()
		done <- nil
	}()
	return store, supervisor, cancel, done
}

func stopServe(t *testing.T, cancel context.CancelFunc, done <-chan error) {
	t.Helper()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serve: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("serve did not stop")
	}
}
