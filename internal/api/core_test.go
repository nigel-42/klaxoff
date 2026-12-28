package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/nigel-42/klaxoff/internal/config"
	"github.com/nigel-42/klaxoff/internal/core"
	"github.com/nigel-42/klaxoff/internal/storage"
)

func TestCoreRoutesSettingsTopicsCasesLogsAndConfig(t *testing.T) {
	store, handler := openAPIStore(t)
	cfg := config.Defaults()
	cfg.InfluentPlugins = []string{"http"}
	cfg.EffluentPlugins = []string{"slog"}
	cfg.APIToken = "launch-secret"
	server := New(Options{Config: cfg, Handler: handler, Store: store})
	h := server.Handler()

	rec := doJSON(t, h, http.MethodGet, "/core/config", nil, "launch-secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("config status = %d body=%s", rec.Code, rec.Body.String())
	}
	if bytes.Contains(rec.Body.Bytes(), []byte("launch-secret")) || bytes.Contains(rec.Body.Bytes(), []byte(`"api_token"`)) {
		t.Fatalf("config leaked token: %s", rec.Body.String())
	}
	var launch map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &launch); err != nil {
		t.Fatal(err)
	}
	if launch["api_token_configured"] != true {
		t.Fatalf("api_token_configured = %#v", launch["api_token_configured"])
	}

	rec = doJSON(t, h, http.MethodGet, "/core/settings", nil, "launch-secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("settings status = %d %s", rec.Code, rec.Body.String())
	}

	rec = doJSON(t, h, http.MethodPatch, "/core/settings", map[string]any{"timezone": "America/New_York", "message_log_max_days": 9}, "launch-secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("patch settings = %d %s", rec.Code, rec.Body.String())
	}

	rec = doJSON(t, h, http.MethodPatch, "/core/settings", map[string]any{"timezone": "Not/AZone"}, "launch-secret")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid timezone = %d", rec.Code)
	}

	repeat := 60
	topicBody := map[string]any{
		"topic": "infra.storage",
		"routes": []map[string]any{{
			"severity": "critical",
			"levels": []map[string]any{{
				"level": 0,
				"targets": []map[string]any{{
					"adapter": "slog", "target": "ops", "repeat_seconds": repeat,
				}},
			}},
		}},
	}
	if _, err := store.CreateTarget(storage.Target{Adapter: "slog", Name: "ops"}); err != nil {
		t.Fatal(err)
	}
	rec = doJSON(t, h, http.MethodPut, "/core/topics/infra.storage", topicBody, "launch-secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("put topic = %d %s", rec.Code, rec.Body.String())
	}

	rec = doJSON(t, h, http.MethodGet, "/core/topics", nil, "launch-secret")
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte("infra.storage")) {
		t.Fatalf("list topics = %d %s", rec.Code, rec.Body.String())
	}

	rec = doJSON(t, h, http.MethodGet, "/core/topics/infra.storage/routes/critical", nil, "launch-secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("get route = %d %s", rec.Code, rec.Body.String())
	}

	notice := core.Notice{
		ID: "n-1", Source: "src", Type: core.TypeNotify, Subject: "disk",
		Time: time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC), Topic: "infra.storage",
		Severity: "critical", Data: core.NoticeData{Title: "Disk", Body: "low"},
	}
	if err := handler.Submit(context.Background(), notice); err != nil {
		t.Fatal(err)
	}
	opened, err := store.FindOpenCase(notice.Source, notice.Subject)
	if err != nil || opened == nil {
		t.Fatalf("open case: %v %#v", err, opened)
	}

	rec = doJSON(t, h, http.MethodGet, "/core/cases", nil, "launch-secret")
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte(`"subject":"disk"`)) {
		t.Fatalf("list cases = %d %s", rec.Code, rec.Body.String())
	}

	rec = doJSON(t, h, http.MethodPost, "/core/cases/"+strconv.FormatInt(opened.ID, 10)+"/ack", map[string]any{"adapter": "slog", "target": "ops", "actor": "ops"}, "launch-secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("ack = %d %s", rec.Code, rec.Body.String())
	}

	rec = doJSON(t, h, http.MethodGet, "/core/cases/"+strconv.FormatInt(opened.ID, 10), nil, "launch-secret")
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte(`"acks"`)) {
		t.Fatalf("get case = %d %s", rec.Code, rec.Body.String())
	}

	rec = doJSON(t, h, http.MethodGet, "/core/scheduled", nil, "launch-secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("scheduled = %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodGet, "/core/held", nil, "launch-secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("held = %d", rec.Code)
	}
	rec = doJSON(t, h, http.MethodGet, "/core/outbox", nil, "launch-secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("outbox = %d", rec.Code)
	}
	rec = doJSON(t, h, http.MethodGet, "/core/targets", nil, "launch-secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("targets = %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodPut, "/core/targets/slog/ops/consolidation", map[string]any{"consolidation_quantity": 3, "consolidation_period_seconds": 3600}, "launch-secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("consolidation = %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodPost, "/core/targets/slog/ops/restart", nil, "launch-secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("restart target = %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodGet, "/core/sources", nil, "launch-secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("sources = %d", rec.Code)
	}
	rec = doJSON(t, h, http.MethodGet, "/core/ack-sources", nil, "launch-secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("ack-sources = %d", rec.Code)
	}
	rec = doJSON(t, h, http.MethodGet, "/core/adapters", nil, "launch-secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("adapters = %d", rec.Code)
	}
	rec = doJSON(t, h, http.MethodGet, "/core/logs/input?limit=10", nil, "launch-secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("input logs = %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodGet, "/core/logs/output?limit=10", nil, "launch-secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("output logs = %d", rec.Code)
	}
	rec = doJSON(t, h, http.MethodPost, "/core/logs/prune", nil, "launch-secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("prune = %d %s", rec.Code, rec.Body.String())
	}

	rec = doJSON(t, h, http.MethodPost, "/core/cases/"+strconv.FormatInt(opened.ID, 10)+"/resolve", map[string]any{"actor": "ops"}, "launch-secret")
	if rec.Code != http.StatusOK {
		t.Fatalf("resolve = %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodGet, "/core/cases/"+strconv.FormatInt(opened.ID, 10), nil, "launch-secret")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("closed case = %d", rec.Code)
	}

	rec = doJSON(t, h, http.MethodDelete, "/core/topics/infra.storage/routes/critical", nil, "launch-secret")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("delete last route = %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodDelete, "/core/topics/infra.storage", nil, "launch-secret")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete topic = %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodGet, "/core/topics/missing", nil, "launch-secret")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing topic = %d", rec.Code)
	}
}

func doJSON(t *testing.T, h http.Handler, method, path string, body any, token string) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}
