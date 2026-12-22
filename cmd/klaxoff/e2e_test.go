package main

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nigel-42/klaxoff/internal/config"
	"github.com/nigel-42/klaxoff/internal/core"
	"github.com/nigel-42/klaxoff/internal/influent"
	"github.com/nigel-42/klaxoff/internal/storage"
)

func TestProcessLaunchesWithNoCompiledInfluentAdapter(t *testing.T) {
	bin := buildKlaxoff(t)
	proc := startKlaxoff(t, bin, []string{
		"--influent-plugins", "http",
		"--effluent-plugins", "slog",
		"--log-level", "info",
	}, withoutKlaxoffEnv(os.Environ()))
	proc.waitForOutput(t, "influent plugin not available")
	proc.assertStillRunning(t)
	proc.stopWithSignal(t, syscall.SIGTERM)
	out := proc.output.String()
	if strings.Contains(out, "starting influent adapter") {
		t.Fatalf("production build started an influent adapter: %q", out)
	}
}

func TestProcessDoesNotEnableTestAdapter(t *testing.T) {
	bin := buildKlaxoff(t)
	proc := startKlaxoff(t, bin, []string{
		"--influent-plugins", "test",
		"--effluent-plugins", "slog",
		"--log-level", "info",
	}, withoutKlaxoffEnv(os.Environ()))
	proc.waitForOutput(t, "influent plugin not available")
	proc.assertStillRunning(t)
	proc.stopWithSignal(t, syscall.SIGTERM)
	out := proc.output.String()
	if strings.Contains(out, "starting influent adapter") {
		t.Fatalf("production build enabled the test adapter: %q", out)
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
		done <- serve(ctx, config.Config{InfluentPlugins: []string{testAdapterName}}, store, logger, registerTestAdapter(adapter))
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

func TestEndToEndSubmitThroughTestAdapter(t *testing.T) {
	adapter := newTestAdapter()
	dbPath := filepath.Join(t.TempDir(), "klaxoff.db")
	store, err := storage.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	if err := store.AddTopic(storage.TopicConfig{
		Topic:         "wife.chores",
		Configuration: "{}",
		Escalations:   map[string]string{"info": `{"one_time":true}`},
		AckLimits:     "{}",
	}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	go func() {
		done <- serve(ctx, config.Config{InfluentPlugins: []string{testAdapterName}}, store, logger, registerTestAdapter(adapter))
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
	due, err := store.ListDueScheduledMessages(when.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 1 {
		t.Fatalf("scheduled after notify = %#v", due)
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
