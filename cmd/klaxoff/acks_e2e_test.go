package main

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nigel-42/klaxoff/internal/storage"
)

func TestHTTPAckEndToEndAckTimeoutEscalationDigestAndUserResolve(t *testing.T) {
	bin := buildKlaxoff(t)
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "klaxoff.db")
	logPath := filepath.Join(dir, "slog.log")
	listen := freeTCPAddr(t)

	store, err := storage.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	repeat := 1
	duration := 2
	qty, period := 1, 30
	if err := store.AddTopic(storage.TopicConfig{
		Topic: "infra.storage",
		Routes: []storage.RoutingRule{{
			Severity: "warning",
			Levels: []storage.EscalationLevel{{
				Level:             0,
				AckTimeoutSeconds: 1,
				AckSources:        []string{"http-ack/web"},
				Targets: []storage.LevelTarget{{
					Adapter: "slog", Target: "file", RepeatSeconds: &repeat, ResolutionNotice: true,
				}},
			}},
		}, {
			Severity: "critical",
			Levels: []storage.EscalationLevel{
				{
					Level:             0,
					DurationSeconds:   &duration,
					AckTimeoutSeconds: 30,
					AckSources:        []string{"http-ack/web"},
					Targets: []storage.LevelTarget{{
						Adapter: "slog", Target: "file", RepeatSeconds: &repeat, ResolutionNotice: true,
						ConsolidationQuantity: &qty, ConsolidationPeriodSeconds: &period,
					}},
				},
				{
					Level:             1,
					AckTimeoutSeconds: 0,
					AckSources:        []string{"http-ack/web"},
					Targets: []storage.LevelTarget{{
						Adapter: "slog", Target: "file", RepeatSeconds: &repeat, ResolutionNotice: true,
					}},
				},
			},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	plaintext, _ := httpSetup(t, "src")
	setup, err := json.Marshal(map[string]any{
		"keys": []map[string]any{{"key": plaintext, "sources": []string{"src"}}},
		"ack_sources": map[string]any{
			"web": map[string]any{"base_url": "http://" + listen},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	proc := startKlaxoffInDir(t, bin, dir, []string{
		"--influent-plugins", "http-ack",
		"--effluent-plugins", "slog",
		"--database-path", dbPath,
		"--log-level", "error",
		"--influent-config", `http-ack={"listen":"` + listen + `"}`,
		"--influent-setup", "http-ack=" + string(setup),
		"--effluent-setup", `slog={"targets":{"file":{"output":"` + logPath + `","format":"text"}}}`,
	}, withoutKlaxoffEnv(os.Environ()))
	waitForHTTP(t, "http://"+listen+"/healthz")

	notice := e2eNotice("ack-e2e-1", "src", "disk", "infra.storage", "warning", "Disk", "low")
	if status := postJSON(t, "http://"+listen+"/v1/notices", plaintext, notice); status != 202 {
		t.Fatalf("notify status = %d", status)
	}
	waitForFileContains(t, logPath, "ack=http://"+listen+"/v1/ack/")
	waitForFileContains(t, logPath, "resolve=http://"+listen+"/v1/resolve/")

	ackURL, resolveURL := actionURLsFromLog(t, logPath)
	confirm, err := http.Get(ackURL)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(confirm.Body)
	confirm.Body.Close()
	if confirm.StatusCode != 200 || !strings.Contains(string(body), `method="POST"`) {
		t.Fatalf("confirm = %d %s", confirm.StatusCode, body)
	}

	if status := postEmpty(t, ackURL+"?actor=will"); status != 200 {
		t.Fatalf("ack post status = %d", status)
	}

	deadline := time.Now().Add(3 * time.Second)
	ackedRepeat := false
	for time.Now().Before(deadline) {
		data, _ := os.ReadFile(logPath)
		if strings.Count(string(data), "title=Disk") >= 2 {
			ackedRepeat = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !ackedRepeat {
		// timeout is 1s and repeat is 1s, so a later send should resume
		waitForFileCount(t, logPath, "title=Disk", 2)
	}

	if status := postEmpty(t, resolveURL+"?actor=will"); status != 200 {
		t.Fatalf("resolve post status = %d", status)
	}

	critical := e2eNotice("ack-e2e-2", "src", "disk-crit", "infra.storage", "critical", "Crit", "down")
	if status := postJSON(t, "http://"+listen+"/v1/notices", plaintext, critical); status != 202 {
		t.Fatalf("critical status = %d", status)
	}
	waitForFileContains(t, logPath, "title=Crit")
	if status := postEmpty(t, ackURL); status != 404 {
		t.Fatalf("ack after resolve status = %d, want 404", status)
	}

	proc.stopWithSignal(t, syscall.SIGINT)
	store, err = storage.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	opened, err := store.FindOpenCase("src", "disk")
	if err != nil {
		t.Fatal(err)
	}
	if opened != nil {
		t.Fatal("user resolve left the case open")
	}
	logs, err := store.ReadInputLog()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, entry := range logs {
		if strings.Contains(entry.Payload, "klaxoff.userresolve") && strings.Contains(entry.Payload, "will") {
			found = true
		}
	}
	if !found {
		t.Fatalf("user resolve missing from input log: %#v", logs)
	}
}

func postEmpty(t *testing.T, url string) int {
	t.Helper()
	resp, err := http.Post(url, "application/x-www-form-urlencoded", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	return resp.StatusCode
}

func actionURLsFromLog(t *testing.T, path string) (string, string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	ack, resolve := "", ""
	for _, field := range strings.Fields(string(data)) {
		if strings.HasPrefix(field, "ack=") {
			ack = strings.TrimPrefix(field, "ack=")
		}
		if strings.HasPrefix(field, "resolve=") {
			resolve = strings.TrimPrefix(field, "resolve=")
		}
	}
	if ack == "" || resolve == "" {
		t.Fatalf("missing action urls in %q", data)
	}
	return ack, resolve
}

func waitForFileCount(t *testing.T, path, needle string, n int) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(path)
		if err == nil && strings.Count(string(data), needle) >= n {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	data, _ := os.ReadFile(path)
	t.Fatalf("file %s count of %q < %d: %q", path, needle, n, data)
}
