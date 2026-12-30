package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nigel-42/klaxoff/internal/config"
	"github.com/nigel-42/klaxoff/internal/influent"
	"github.com/nigel-42/klaxoff/internal/storage"
)

func TestAdminAPILifecycleEndToEnd(t *testing.T) {
	store, err := storage.Open(filepath.Join(t.TempDir(), "klaxoff.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	httpListen := freeTCPAddr(t)
	ackListen := freeTCPAddr(t)
	apiListen := freeTCPAddr(t)
	plaintext, _, err := influent.GenerateAPIKey([]string{"src"})
	if err != nil {
		t.Fatal(err)
	}
	httpSetup, err := json.Marshal(map[string]any{
		"keys": []map[string]any{{"key": plaintext, "sources": []string{"src"}}},
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	go func() {
		done <- serve(ctx, config.Config{
			InfluentPlugins: []string{"http", "http-ack"},
			EffluentPlugins: []string{"slog"},
			InfluentConfig: map[string]json.RawMessage{
				"http":     json.RawMessage(`{"listen":"` + httpListen + `"}`),
				"http-ack": json.RawMessage(`{"listen":"` + ackListen + `"}`),
			},
			InfluentSetup: map[string]json.RawMessage{
				"http":     httpSetup,
				"http-ack": json.RawMessage(`{"keys":[],"ack_sources":{}}`),
			},
			EffluentSetup: map[string]json.RawMessage{
				"slog": json.RawMessage(`{"targets":{"ops":{"output":"stderr","format":"text"}}}`),
			},
			APIListen: apiListen,
			APIToken:  "admin-token",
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
			t.Error("serve did not shut down")
		}
	}()

	apiBase := "http://" + apiListen
	waitForHTTP(t, apiBase+"/core/health")

	health, err := http.Get(apiBase + "/core/health")
	if err != nil {
		t.Fatal(err)
	}
	health.Body.Close()
	if health.StatusCode != http.StatusOK {
		t.Fatalf("unauthenticated health = %d", health.StatusCode)
	}

	if status := apiJSON(t, http.MethodGet, apiBase+"/core/settings", "", nil); status != http.StatusUnauthorized {
		t.Fatalf("settings without token = %d", status)
	}

	if status := apiJSON(t, http.MethodPatch, apiBase+"/core/settings", "admin-token", map[string]any{"timezone": "UTC", "message_log_max_days": 14}); status != http.StatusOK {
		t.Fatalf("patch settings = %d", status)
	}

	repeat := 60
	topic := map[string]any{
		"topic": "infra.storage",
		"routes": []map[string]any{{
			"severity": "critical",
			"levels": []map[string]any{{
				"level":               0,
				"ack_timeout_seconds": 3600,
				"targets": []map[string]any{{
					"adapter": "slog", "target": "ops", "repeat_seconds": repeat,
				}},
			}},
		}},
	}
	if status := apiJSON(t, http.MethodPut, apiBase+"/core/topics/infra.storage", "admin-token", topic); status != http.StatusOK {
		t.Fatalf("put topic = %d", status)
	}

	if status := apiJSON(t, http.MethodPost, apiBase+"/core/targets", "admin-token", map[string]any{"kind": "slog", "name": "alerts", "settings": map[string]any{"output": "stdout", "format": "text"}}); status != http.StatusCreated {
		t.Fatalf("put slog target = %d", status)
	}

	if status := apiJSON(t, http.MethodPost, apiBase+"/core/sources", "admin-token", map[string]any{"kind": "http", "name": "src-live", "secrets": map[string]any{"key": "live-key"}}); status != http.StatusCreated {
		t.Fatalf("create http key = %d", status)
	}
	if status := apiJSON(t, http.MethodPost, apiBase+"/core/ack-sources", "admin-token", map[string]any{"kind": "http-ack", "name": "mail", "settings": map[string]any{"base_url": "http://" + ackListen}}); status != http.StatusCreated {
		t.Fatalf("put ack source = %d", status)
	}

	when := time.Now().UTC().Format(time.RFC3339)
	notice := map[string]any{
		"id": "api-e2e-1", "source": "src", "type": "klaxoff.notify", "subject": "disk",
		"time": when, "topic": "infra.storage", "severity": "critical",
		"data": map[string]any{"title": "Disk", "body": "low"},
	}
	if status := postJSON(t, "http://"+httpListen+"/v1/notices", plaintext, notice); status != http.StatusAccepted {
		t.Fatalf("notice status = %d", status)
	}

	var caseID int64
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		opened, err := store.FindOpenCase("src", "disk")
		if err != nil {
			t.Fatal(err)
		}
		if opened != nil {
			caseID = opened.ID
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if caseID == 0 {
		t.Fatal("notice did not open a case")
	}

	if status := apiJSON(t, http.MethodPost, apiBase+"/core/cases/"+strconv.FormatInt(caseID, 10)+"/ack", "admin-token", map[string]any{"adapter": "slog", "target": "ops", "actor": "ops"}); status != http.StatusOK {
		t.Fatalf("ack = %d", status)
	}
	if status := apiJSON(t, http.MethodGet, apiBase+"/core/logs/input?limit=20", "admin-token", nil); status != http.StatusOK {
		t.Fatalf("input logs = %d", status)
	}
	if status := apiJSON(t, http.MethodPost, apiBase+"/core/logs/prune", "admin-token", nil); status != http.StatusOK {
		t.Fatalf("prune = %d", status)
	}
	if status := apiJSON(t, http.MethodGet, apiBase+"/core/kinds", "admin-token", nil); status != http.StatusOK {
		t.Fatalf("kinds = %d", status)
	}
	if status := apiJSON(t, http.MethodPost, apiBase+"/core/kinds/http/actions/restart", "admin-token", map[string]any{}); status != http.StatusOK {
		t.Fatalf("restart adapter = %d", status)
	}
	waitForHTTP(t, "http://"+httpListen+"/healthz")

	if status := apiJSON(t, http.MethodPost, apiBase+"/core/cases/"+strconv.FormatInt(caseID, 10)+"/resolve", "admin-token", map[string]any{"actor": "ops"}); status != http.StatusOK {
		t.Fatalf("resolve = %d", status)
	}
	closed, err := store.GetCase(caseID)
	if err != nil {
		t.Fatal(err)
	}
	if closed != nil {
		t.Fatalf("case still open: %#v", closed)
	}
}

func TestAdminAPIDisabledListen(t *testing.T) {
	store, err := storage.Open(filepath.Join(t.TempDir(), "klaxoff.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	listen := freeTCPAddr(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	go func() {
		done <- serve(ctx, config.Config{
			InfluentPlugins: []string{"http"},
			EffluentPlugins: []string{"slog"},
			InfluentConfig:  map[string]json.RawMessage{"http": json.RawMessage(`{"listen":"` + listen + `"}`)},
			EffluentSetup:   map[string]json.RawMessage{"slog": json.RawMessage(`{"targets":{"ops":{"output":"stderr","format":"text"}}}`)},
			APIListen:       "",
		}, store, logger, influent.CompiledRegistry(), noEnv)
	}()
	defer func() {
		cancel()
		<-done
	}()
	waitForHTTP(t, "http://"+listen+"/healthz")
	client := http.Client{Timeout: 200 * time.Millisecond}
	_, err = client.Get("http://127.0.0.1:8082/core/health")
	if err == nil {
		t.Fatal("disabled API should not serve health on the default address")
	}
}

func apiJSON(t *testing.T, method, url, token string, body any) int {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, url, reader)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(resp.Body)
		t.Logf("%s %s -> %d %s", method, url, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return resp.StatusCode
}
