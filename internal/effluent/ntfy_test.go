package effluent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nigel-42/klaxoff/internal/storage"
)

func TestNtfyValidateConfigDefaultsAndRejects(t *testing.T) {
	adapter := &ntfyAdapter{}
	normalized, err := adapter.ValidateConfig(json.RawMessage(`{"targets":{"will":{"topic":"will-alerts"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	var cfg ntfyRuntimeConfig
	if err := json.Unmarshal(normalized, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Targets["will"].ServerURL != defaultNtfyServerURL {
		t.Fatalf("server_url = %q", cfg.Targets["will"].ServerURL)
	}
	if _, err := adapter.ValidateConfig(json.RawMessage(`{"targets":{"will":{}}}`)); err == nil {
		t.Fatal("expected missing topic to fail")
	}
	if _, err := adapter.ValidateConfig(json.RawMessage(`{"targets":{"will":{"topic":"bad topic"}}}`)); err == nil {
		t.Fatal("expected invalid topic to fail")
	}
	if _, err := adapter.ValidateConfig(json.RawMessage(`{"targets":{"will":{"topic":"ok","server_url":"ftp://x"}}}`)); err == nil {
		t.Fatal("expected invalid server_url to fail")
	}
}

func TestNtfyPublishJSONAndBearerToken(t *testing.T) {
	var gotAuth, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			t.Errorf("path = %q", r.URL.Path)
		}
		gotAuth = r.Header.Get("Authorization")
		body, _ := io.ReadAll(r.Body)
		gotBody = string(body)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	adapter := preparedNtfy(t, srv.URL, "tok-1")
	if err := adapter.Send(context.Background(), Delivery{Target: "will", Title: "Disk", Body: "low"}); err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer tok-1" {
		t.Fatalf("auth = %q", gotAuth)
	}
	if !strings.Contains(gotBody, `"topic":"will-alerts"`) || !strings.Contains(gotBody, `"title":"Disk"`) {
		t.Fatalf("body = %s", gotBody)
	}
}

func TestNtfyPublishMapsHTTPErrors(t *testing.T) {
	cases := []struct {
		status int
		want   string
	}{
		{status: http.StatusBadRequest, want: "permanent"},
		{status: http.StatusUnauthorized, want: "permanent"},
		{status: http.StatusTooManyRequests, want: "retryable"},
		{status: http.StatusBadGateway, want: "retryable"},
	}
	for _, tc := range cases {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.status)
		}))
		adapter := preparedNtfy(t, srv.URL, "")
		err := adapter.Send(context.Background(), Delivery{Target: "will", Title: "Disk", Body: "low"})
		srv.Close()
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("status %d err = %v, want %s", tc.status, err, tc.want)
		}
	}
}

func TestNtfyConfigAPIRedactsAndKeepsSecret(t *testing.T) {
	store, err := storage.Open(filepath.Join(t.TempDir(), "klaxoff.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	adapter := &ntfyAdapter{}
	if err := adapter.Prepare(context.Background(), Options{Store: store}); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	adapter.RegisterConfigRoutes(mux)

	put := httptest.NewRequest(http.MethodPut, "/targets/will", strings.NewReader(`{"topic":"will-alerts","access_token":"secret"}`))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, put)
	if rec.Code != http.StatusOK {
		t.Fatalf("put = %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "secret") {
		t.Fatalf("put leaked token: %s", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"set":true`) {
		t.Fatalf("put redaction = %s", rec.Body.String())
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/targets/will", strings.NewReader(`{"topic":"will-alerts","actor":"will"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("update = %d %s", rec.Code, rec.Body.String())
	}
	adapter.mu.Lock()
	token := adapter.targets["will"].AccessToken
	adapter.mu.Unlock()
	if token != "secret" {
		t.Fatalf("omitted token = %q, want stored value", token)
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/targets/will", strings.NewReader(`{"topic":"will-alerts","access_token":""}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("clear = %d %s", rec.Code, rec.Body.String())
	}
	adapter.mu.Lock()
	token = adapter.targets["will"].AccessToken
	adapter.mu.Unlock()
	if token != "" {
		t.Fatalf("cleared token = %q", token)
	}
}

func preparedNtfy(t *testing.T, serverURL, token string) *ntfyAdapter {
	t.Helper()
	store, err := storage.Open(filepath.Join(t.TempDir(), "klaxoff.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	setup, err := json.Marshal(map[string]any{
		"targets": map[string]any{
			"will": map[string]any{
				"server_url":   serverURL,
				"topic":        "will-alerts",
				"access_token": token,
				"actor":        "will",
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	adapter := &ntfyAdapter{}
	if err := adapter.Prepare(context.Background(), Options{Store: store, Setup: setup}); err != nil {
		t.Fatal(err)
	}
	return adapter
}
