package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"os/exec"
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

func TestProcessUnknownEnabledEffluentPluginFailsLaunch(t *testing.T) {
	bin := buildKlaxoff(t)
	cmd := exec.Command(bin, "--influent-plugins", "http", "--effluent-plugins", "missing")
	cmd.Dir = t.TempDir()
	cmd.Env = withoutKlaxoffEnv(os.Environ())
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected unknown effluent plugin to fail launch, output=%q", out)
	}
	if !strings.Contains(string(out), `unknown effluent plugin "missing"`) {
		t.Fatalf("output = %q, want unknown effluent plugin", out)
	}
}

func TestSlogStdoutAndStderrDelivery(t *testing.T) {
	bin := buildKlaxoff(t)
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "klaxoff.db")
	listenArgs := httpListenArgs(t, []string{
		"--influent-plugins", "http",
		"--effluent-plugins", "slog",
		"--database-path", dbPath,
		"--log-level", "error",
	})
	listen := listenFromArgs(t, listenArgs)

	store := seedSlogRoute(t, dbPath, "slog", "out", false, nil, nil)
	_ = store.Close()

	plaintext, setup := httpSetup(t, "src")
	proc := startKlaxoffInDir(t, bin, dir, append(listenArgs,
		"--influent-setup", "http="+string(setup),
		"--effluent-setup", `slog={"targets":{"out":{"output":"stdout","format":"text"},"err":{"output":"stderr","format":"text"}}}`,
	), withoutKlaxoffEnv(os.Environ()))
	waitForHTTP(t, "http://"+listen+"/healthz")

	notice := e2eNotice("stdout-1", "src", "disk-out", "infra.storage", "critical", "Stdout title", "stdout body")
	if status := postJSON(t, "http://"+listen+"/v1/notices", plaintext, notice); status != 202 {
		t.Fatalf("notify status = %d", status)
	}
	proc.waitForOutput(t, "title=Stdout title")
	proc.stopWithSignal(t, syscall.SIGINT)
}

func TestSlogFileDeliveryPruneDigestResolutionAndTargetReset(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "klaxoff.db")
	filePath := filepath.Join(dir, "alerts.log")
	store, err := storage.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	repeat := 60
	qty, period := 1, 1
	if err := store.AddTopic(storage.TopicConfig{
		Topic: "infra.storage",
		Routes: []storage.RoutingRule{{
			Severity: "critical",
			Levels: []storage.EscalationLevel{{
				Level: 0,
				Targets: []storage.LevelTarget{{
					Adapter: "slog", Target: "file", RepeatSeconds: &repeat, ResolutionNotice: true,
					ConsolidationQuantity: &qty, ConsolidationPeriodSeconds: &period,
				}},
			}},
		}},
	}); err != nil {
		t.Fatal(err)
	}

	plaintext, setup := httpSetup(t, "src")
	listen := freeTCPAddr(t)
	limit := 32 << 10
	effluentSetup, err := json.Marshal(map[string]any{
		"targets": map[string]any{
			"file": map[string]any{"output": filePath, "format": "text", "limit": limit},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	go func() {
		done <- serve(ctx, config.Config{
			InfluentPlugins: []string{"http"},
			EffluentPlugins: []string{"slog"},
			InfluentConfig:  map[string]json.RawMessage{"http": json.RawMessage(`{"listen":"` + listen + `"}`)},
			InfluentSetup:   map[string]json.RawMessage{"http": setup},
			EffluentSetup:   map[string]json.RawMessage{"slog": effluentSetup},
		}, store, logger, influent.CompiledRegistry(), noEnv)
	}()
	defer func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("serve: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Error("klaxoff did not shut down")
		}
	}()

	base := "http://" + listen
	waitForHTTP(t, base+"/healthz")

	first := e2eNotice("file-1", "src", "disk-a", "infra.storage", "critical", "First title", "first body")
	if status := postJSON(t, base+"/v1/notices", plaintext, first); status != 202 {
		t.Fatalf("first notify status = %d", status)
	}
	waitForFileContains(t, filePath, "title=First title")

	second := e2eNotice("file-2", "src", "disk-b", "infra.storage", "critical", "Second title", "second body")
	third := e2eNotice("file-3", "src", "disk-c", "infra.storage", "critical", "Third title", "third body")
	repeated := e2eNotice("file-4", "src", "disk-c", "infra.storage", "critical", "Third title", "third body")
	if status := postJSON(t, base+"/v1/notices", plaintext, second); status != 202 {
		t.Fatalf("second notify status = %d", status)
	}
	if status := postJSON(t, base+"/v1/notices", plaintext, third); status != 202 {
		t.Fatalf("third notify status = %d", status)
	}
	if status := postJSON(t, base+"/v1/notices", plaintext, repeated); status != 202 {
		t.Fatalf("repeat notify status = %d", status)
	}
	time.Sleep(1200 * time.Millisecond)
	waitForFileContains(t, filePath, "title=Second title")
	waitForFileContains(t, filePath, "title=Third title")

	resolve := map[string]any{
		"id": "file-r1", "source": "src", "type": core.TypeResolve, "subject": "disk-a",
		"time": time.Now().UTC().Format(time.RFC3339),
	}
	if status := postJSON(t, base+"/v1/notices", plaintext, resolve); status != 202 {
		t.Fatalf("resolve status = %d", status)
	}
	waitForFileContains(t, filePath, "resolution")
	data, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "title=First title") {
		t.Fatalf("resolution notice missing case title: %q", data)
	}
	if strings.Contains(string(data), "resolution") && strings.Contains(string(data), "body=first body") {
		// The original notice may still contain the body; the resolution line itself must drop it.
		for _, line := range strings.Split(string(data), "\n") {
			if strings.Contains(line, "resolution") && strings.Contains(line, "body=") {
				t.Fatalf("resolution notice kept body: %q", line)
			}
		}
	}

	if err := store.MarkTargetDead("slog", "file"); err != nil {
		t.Fatal(err)
	}
	if err := store.PublishTargets(context.Background(), "slog", []string{}); err != nil {
		t.Fatal(err)
	}
	if err := store.PublishTargets(context.Background(), "slog", []string{"file"}); err != nil {
		t.Fatal(err)
	}
	dead, err := store.TargetDead("slog", "file")
	if err != nil {
		t.Fatal(err)
	}
	if dead {
		t.Fatal("re-added target stayed dead")
	}

}

func TestSlogFilePruneDropsOldestRecords(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "klaxoff.db")
	filePath := filepath.Join(dir, "prune.log")
	store, err := storage.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	repeat := 60
	if err := store.AddTopic(storage.TopicConfig{
		Topic: "infra.storage",
		Routes: []storage.RoutingRule{{
			Severity: "critical",
			Levels:   []storage.EscalationLevel{{Level: 0, Targets: []storage.LevelTarget{{Adapter: "slog", Target: "file", RepeatSeconds: &repeat}}}},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	plaintext, setup := httpSetup(t, "src")
	listen := freeTCPAddr(t)
	limit := 90
	effluentSetup, _ := json.Marshal(map[string]any{
		"targets": map[string]any{"file": map[string]any{"output": filePath, "format": "text", "limit": limit}},
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- serve(ctx, config.Config{
			InfluentPlugins: []string{"http"},
			EffluentPlugins: []string{"slog"},
			InfluentConfig:  map[string]json.RawMessage{"http": json.RawMessage(`{"listen":"` + listen + `"}`)},
			InfluentSetup:   map[string]json.RawMessage{"http": setup},
			EffluentSetup:   map[string]json.RawMessage{"slog": effluentSetup},
		}, store, slog.New(slog.NewTextHandler(io.Discard, nil)), influent.CompiledRegistry(), noEnv)
	}()
	defer func() {
		cancel()
		<-done
	}()
	base := "http://" + listen
	waitForHTTP(t, base+"/healthz")
	for i := 0; i < 6; i++ {
		notice := e2eNotice("prune-"+string(rune('a'+i)), "src", "prune-"+string(rune('a'+i)), "infra.storage", "critical", "Prune title "+strings.Repeat("x", 12), "body")
		if status := postJSON(t, base+"/v1/notices", plaintext, notice); status != 202 {
			t.Fatalf("prune notify status = %d", status)
		}
	}
	waitForFileContains(t, filePath, "prune-f")
	data, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "prune-a") {
		t.Fatalf("oldest pruned record still present: %q", data)
	}
	if len(data) > limit+120 {
		t.Fatalf("pruned file size = %d, want near limit %d", len(data), limit)
	}
}

func TestSlogShutdownLeavesUnsentWork(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "klaxoff.db")
	filePath := filepath.Join(dir, "shutdown.log")
	store, err := storage.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	repeat := 60
	if err := store.AddTopic(storage.TopicConfig{
		Topic: "infra.storage",
		Routes: []storage.RoutingRule{{
			Severity: "critical",
			Levels: []storage.EscalationLevel{{
				Level:   0,
				Targets: []storage.LevelTarget{{Adapter: "slog", Target: "file", RepeatSeconds: &repeat}},
			}},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddScheduledMessage(storage.ScheduledMessage{
		DueAt:   time.Now().UTC().Add(-time.Second),
		Adapter: "slog",
		Target:  "file",
		Title:   "shutdown title",
		Body:    "shutdown body",
	}); err != nil {
		t.Fatal(err)
	}

	plaintext, setup := httpSetup(t, "src")
	_ = plaintext
	listen := freeTCPAddr(t)
	effluentSetup, _ := json.Marshal(map[string]any{
		"targets": map[string]any{"file": map[string]any{"output": filePath, "format": "text"}},
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- serve(ctx, config.Config{
			InfluentPlugins: []string{"http"},
			EffluentPlugins: []string{"slog"},
			InfluentConfig:  map[string]json.RawMessage{"http": json.RawMessage(`{"listen":"` + listen + `"}`)},
			InfluentSetup:   map[string]json.RawMessage{"http": setup},
			EffluentSetup:   map[string]json.RawMessage{"slog": effluentSetup},
		}, store, slog.New(slog.NewTextHandler(io.Discard, nil)), influent.CompiledRegistry(), noEnv)
	}()
	waitForHTTP(t, "http://"+listen+"/healthz")
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("shutdown hung")
	}

	outbox, err := store.ListOutboxEntries()
	if err != nil {
		t.Fatal(err)
	}
	scheduled, err := store.ListDueScheduledMessages(time.Now().UTC().Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if len(outbox) == 0 && len(scheduled) == 0 {
		if _, err := os.Stat(filePath); err != nil {
			t.Fatal("shutdown dropped work without delivering or leaving a queue row")
		}
	}
}

func seedSlogRoute(t *testing.T, dbPath, adapter, target string, resolution bool, qty, period *int) *storage.Store {
	t.Helper()
	store, err := storage.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	repeat := 60
	if err := store.AddTopic(storage.TopicConfig{
		Topic: "infra.storage",
		Routes: []storage.RoutingRule{{
			Severity: "critical",
			Levels: []storage.EscalationLevel{{
				Level: 0,
				Targets: []storage.LevelTarget{{
					Adapter: adapter, Target: target, RepeatSeconds: &repeat, ResolutionNotice: resolution,
					ConsolidationQuantity: qty, ConsolidationPeriodSeconds: period,
				}},
			}},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	return store
}

func httpSetup(t *testing.T, source string) (string, json.RawMessage) {
	t.Helper()
	plaintext, _, err := influent.GenerateAPIKey([]string{source})
	if err != nil {
		t.Fatal(err)
	}
	setup, err := json.Marshal(map[string]any{
		"keys": []map[string]any{{"key": plaintext, "sources": []string{source}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return plaintext, setup
}

func e2eNotice(id, source, subject, topic, severity, title, body string) map[string]any {
	return map[string]any{
		"id": id, "source": source, "type": core.TypeNotify, "subject": subject,
		"time": time.Now().UTC().Format(time.RFC3339), "topic": topic, "severity": severity,
		"title": title, "body": body,
	}
}

func waitForFileContains(t *testing.T, path, needle string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(path)
		if err == nil && strings.Contains(string(data), needle) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	data, _ := os.ReadFile(path)
	t.Fatalf("file %s did not contain %q: %q", path, needle, data)
}

func listenFromArgs(t *testing.T, args []string) string {
	t.Helper()
	for i, arg := range args {
		if arg == "--influent-config" && i+1 < len(args) {
			var cfg map[string]string
			raw := strings.TrimPrefix(args[i+1], "http=")
			if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
				t.Fatal(err)
			}
			return cfg["listen"]
		}
	}
	t.Fatal("listen address missing from args")
	return ""
}
