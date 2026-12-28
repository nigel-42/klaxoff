package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/nigel-42/klaxoff/internal/config"
	"github.com/nigel-42/klaxoff/internal/core"
	"github.com/nigel-42/klaxoff/internal/influent"
	"github.com/nigel-42/klaxoff/internal/storage"
)

func TestHTTPEndToEndStartupHealthAuthValidationAndSave(t *testing.T) {
	store, err := storage.Open(filepath.Join(t.TempDir(), "klaxoff.db"))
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

	plaintext, _, err := influent.GenerateAPIKey([]string{"https://status.example/hypervisor1"})
	if err != nil {
		t.Fatal(err)
	}
	setup, err := json.Marshal(map[string]any{
		"keys": []map[string]any{{
			"key":     plaintext,
			"sources": []string{"https://status.example/hypervisor1"},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}

	listen := freeTCPAddr(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	go func() {
		done <- serve(ctx, config.Config{
			InfluentPlugins: []string{"http"},
			InfluentConfig:  map[string]json.RawMessage{"http": json.RawMessage(`{"listen":"` + listen + `"}`)},
			InfluentSetup:   map[string]json.RawMessage{"http": setup},
		}, store, logger, influent.CompiledRegistry(), noEnv)
	}()
	defer func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("serve: %v", err)
			}
		case <-time.After(8 * time.Second):
			t.Error("http adapter did not shut down")
		}
	}()

	base := "http://" + listen
	waitForHTTP(t, base+"/healthz")

	resp, err := http.Get(base + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("healthz status = %d body=%s", resp.StatusCode, body)
	}

	when := time.Date(2026, 12, 22, 18, 0, 0, 0, time.UTC).Format(time.RFC3339)
	notify := map[string]any{
		"id":       "http-e2e-1",
		"source":   "https://status.example/hypervisor1",
		"type":     core.TypeNotify,
		"subject":  "hypervisor1/disk6/low-space",
		"time":     when,
		"topic":    "infra.storage",
		"severity": "critical",
	}

	if status := postJSON(t, base+"/v1/notices", "", notify); status != http.StatusUnauthorized {
		t.Fatalf("missing key status = %d, want 401", status)
	}
	if status := postJSON(t, base+"/v1/notices", "bad-key", notify); status != http.StatusUnauthorized {
		t.Fatalf("invalid key status = %d, want 401", status)
	}

	mismatch := cloneJSON(notify)
	mismatch["source"] = "https://other.example"
	if status := postJSON(t, base+"/v1/notices", plaintext, mismatch); status != http.StatusForbidden {
		t.Fatalf("source mismatch status = %d, want 403", status)
	}

	invalid := cloneJSON(notify)
	delete(invalid, "severity")
	if status := postJSON(t, base+"/v1/notices", plaintext, invalid); status != http.StatusBadRequest {
		t.Fatalf("invalid notice status = %d, want 400", status)
	}
	if status := postRaw(t, base+"/v1/notices", plaintext, []byte("{")); status != http.StatusBadRequest {
		t.Fatalf("bad json status = %d, want 400", status)
	}

	status, accepted := postJSONBody(t, base+"/v1/notices", plaintext, notify)
	if status != http.StatusAccepted {
		t.Fatalf("notify status = %d, want 202", status)
	}
	if string(accepted) != `{"status":"accepted"}` {
		t.Fatalf("202 body = %s", accepted)
	}
	opened, err := store.FindOpenCase(notify["source"].(string), notify["subject"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if opened == nil {
		t.Fatal("notify did not open a case")
	}

	oneTime := cloneJSON(notify)
	oneTime["id"] = "http-e2e-2"
	oneTime["subject"] = "dishes"
	oneTime["topic"] = "wife.chores"
	oneTime["severity"] = "info"
	if status := postJSON(t, base+"/v1/notices", plaintext, oneTime); status != http.StatusAccepted {
		t.Fatalf("one-time status = %d, want 202", status)
	}
	found, err := store.FindOpenCase(oneTime["source"].(string), oneTime["subject"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if found != nil {
		t.Fatalf("one-time notice wrote a case: %#v", found)
	}

	resolve := map[string]any{
		"id":      "http-e2e-3",
		"source":  notify["source"],
		"type":    core.TypeResolve,
		"subject": notify["subject"],
		"time":    when,
	}
	if status := postJSON(t, base+"/v1/notices", plaintext, resolve); status != http.StatusAccepted {
		t.Fatalf("resolve status = %d, want 202", status)
	}
	found, err = store.FindOpenCase(notify["source"].(string), notify["subject"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if found != nil {
		t.Fatalf("case still open after resolve: %#v", found)
	}
}

func TestHTTPTemporarySubmitReturns503(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "klaxoff.db")
	store, err := storage.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	repeat := 60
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

	plaintext, _, err := influent.GenerateAPIKey([]string{"src"})
	if err != nil {
		t.Fatal(err)
	}
	setup, err := json.Marshal(map[string]any{
		"keys": []map[string]any{{"key": plaintext, "sources": []string{"src"}}},
	})
	if err != nil {
		t.Fatal(err)
	}

	listen := freeTCPAddr(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	go func() {
		done <- serve(ctx, config.Config{
			InfluentPlugins: []string{"http"},
			InfluentConfig:  map[string]json.RawMessage{"http": json.RawMessage(`{"listen":"` + listen + `"}`)},
			InfluentSetup:   map[string]json.RawMessage{"http": setup},
		}, store, logger, influent.CompiledRegistry(), noEnv)
	}()
	defer func() {
		cancel()
		<-done
		_ = store.Close()
	}()

	base := "http://" + listen
	waitForHTTP(t, base+"/healthz")

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`PRAGMA busy_timeout = 5000`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DROP TABLE cases`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	notice := map[string]any{
		"id":       "http-e2e-temp",
		"source":   "src",
		"type":     core.TypeNotify,
		"subject":  "disk",
		"time":     time.Date(2026, 12, 22, 18, 0, 0, 0, time.UTC).Format(time.RFC3339),
		"topic":    "infra.storage",
		"severity": "critical",
	}
	if status := postJSON(t, base+"/v1/notices", plaintext, notice); status != http.StatusServiceUnavailable {
		t.Fatalf("temporary status = %d, want 503", status)
	}
}

func freeTCPAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	return addr
}

func waitForHTTP(t *testing.T, url string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := http.Get(url)
		if err == nil {
			resp.Body.Close()
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("server did not start at %s", url)
}

func postJSON(t *testing.T, url, key string, payload map[string]any) int {
	t.Helper()
	status, _ := postJSONBody(t, url, key, payload)
	return status
}

func postJSONBody(t *testing.T, url, key string, payload map[string]any) (int, []byte) {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return postRawBody(t, url, key, raw)
}

func postRaw(t *testing.T, url, key string, raw []byte) int {
	t.Helper()
	status, _ := postRawBody(t, url, key, raw)
	return status
}

func postRawBody(t *testing.T, url, key string, raw []byte) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, body
}

func cloneJSON(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
