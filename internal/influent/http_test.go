package influent

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/nigel-42/klaxoff/internal/core"
	"github.com/nigel-42/klaxoff/internal/storage"
)

type stubSink struct {
	err error
	got []core.Notice
}

func (s *stubSink) Submit(ctx context.Context, notice core.Notice) error {
	s.got = append(s.got, notice)
	return s.err
}

func TestHTTPAdapterHealthzAndNoticeResponses(t *testing.T) {
	store, err := storage.Open(filepath.Join(t.TempDir(), "klaxoff.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	plaintext, _, err := GenerateAPIKey([]string{"src-a"})
	if err != nil {
		t.Fatal(err)
	}
	setup, err := json.Marshal(map[string]any{
		"keys": []map[string]any{{"key": plaintext, "sources": []string{"src-a"}}},
	})
	if err != nil {
		t.Fatal(err)
	}

	sink := &stubSink{}
	adapter := &httpAdapter{}
	if err := adapter.Prepare(context.Background(), Options{
		Config: json.RawMessage(`{"listen":"127.0.0.1:0"}`),
		Setup:  setup,
		Store:  store,
		Sink:   sink,
	}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- adapter.Start(ctx) }()
	t.Cleanup(func() {
		cancel()
		<-done
	})

	base := "http://" + adapter.Addr()
	waitHTTP(t, base+"/healthz")

	resp, err := http.Get(base + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("healthz status = %d body=%s", resp.StatusCode, body)
	}
	if err := adapter.Health(context.Background()); err != nil {
		t.Fatalf("Health: %v", err)
	}

	notice := map[string]any{
		"id":       "n-1",
		"source":   "src-a",
		"type":     core.TypeNotify,
		"subject":  "disk",
		"time":     time.Date(2026, 12, 22, 18, 0, 0, 0, time.UTC).Format(time.RFC3339),
		"topic":    "infra.storage",
		"severity": "critical",
	}
	if status := postNotice(t, base, "", notice); status != http.StatusUnauthorized {
		t.Fatalf("missing key status = %d, want 401", status)
	}
	if status := postNotice(t, base, "wrong", notice); status != http.StatusUnauthorized {
		t.Fatalf("invalid key status = %d, want 401", status)
	}

	mismatch := cloneMap(notice)
	mismatch["source"] = "src-b"
	if status := postNotice(t, base, plaintext, mismatch); status != http.StatusForbidden {
		t.Fatalf("source mismatch status = %d, want 403", status)
	}

	bad := cloneMap(notice)
	delete(bad, "id")
	if status := postNotice(t, base, plaintext, bad); status != http.StatusBadRequest {
		t.Fatalf("invalid notice status = %d, want 400", status)
	}

	sink.err = core.Temporary(io.ErrUnexpectedEOF)
	if status := postNotice(t, base, plaintext, notice); status != http.StatusServiceUnavailable {
		t.Fatalf("temporary status = %d, want 503", status)
	}
	sink.err = nil
	if status := postNotice(t, base, plaintext, notice); status != http.StatusAccepted {
		t.Fatalf("accepted status = %d, want 202", status)
	}

	flagged := cloneMap(notice)
	flagged["id"] = "n-2"
	flagged["severitydecrease"] = true
	if status := postNotice(t, base, plaintext, flagged); status != http.StatusAccepted {
		t.Fatalf("severitydecrease status = %d, want 202", status)
	}
	if len(sink.got) == 0 || !sink.got[len(sink.got)-1].SeverityDecrease {
		t.Fatalf("severitydecrease was not decoded: %#v", sink.got)
	}

	alias := cloneMap(notice)
	alias["id"] = "n-3"
	alias["severity_decrease"] = true
	if status := postNotice(t, base, plaintext, alias); status != http.StatusBadRequest {
		t.Fatalf("severity_decrease alias status = %d, want 400", status)
	}

	unknown := cloneMap(notice)
	unknown["id"] = "n-4"
	unknown["severity"] = "fatal"
	if status := postNotice(t, base, plaintext, unknown); status != http.StatusBadRequest {
		t.Fatalf("unknown severity status = %d, want 400", status)
	}

	extra := cloneMap(notice)
	extra["id"] = "n-5"
	extra["extra"] = map[string]any{"host": "hypervisor1"}
	if status := postNotice(t, base, plaintext, extra); status != http.StatusBadRequest {
		t.Fatalf("extra field status = %d, want 400", status)
	}

	sources, err := store.ListSources("http")
	if err != nil {
		t.Fatal(err)
	}
	if len(sources) != 1 || sources[0] != "src-a" {
		t.Fatalf("published sources = %#v, want src-a", sources)
	}
}

func TestHTTPValidateConfigRejectsInvalidRuntimeBlob(t *testing.T) {
	adapter := &httpAdapter{}
	if _, err := adapter.ValidateConfig(json.RawMessage(`{"keys":[{"salt":"zz","hash":"aa","sources":["src"]}]}`)); err == nil {
		t.Fatal("expected invalid runtime config to fail")
	}
	normalized, err := adapter.ValidateConfig(json.RawMessage(`{"keys":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	if string(normalized) != `{"keys":[]}` {
		t.Fatalf("normalized config = %s", normalized)
	}
}

func TestHTTPListenBindErrorFailsPrepare(t *testing.T) {
	store, err := storage.Open(filepath.Join(t.TempDir(), "klaxoff.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	holder := &httpAdapter{}
	if err := holder.Prepare(context.Background(), Options{
		Config: json.RawMessage(`{"listen":"127.0.0.1:0"}`),
		Store:  store,
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = holder.listener.Close() })

	adapter := &httpAdapter{}
	cfg, _ := json.Marshal(map[string]string{"listen": holder.Addr()})
	if err := adapter.Prepare(context.Background(), Options{Config: cfg, Store: store}); err == nil {
		t.Fatal("expected bind error to fail prepare")
	}
}

func TestCompiledRegistryIncludesHTTP(t *testing.T) {
	enabled, err := CompiledRegistry().Enable([]string{"http"})
	if err != nil {
		t.Fatal(err)
	}
	if len(enabled) != 1 || enabled[0].Name() != "http" {
		t.Fatalf("enabled = %#v", enabled)
	}
}

func waitHTTP(t *testing.T, url string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := http.Get(url)
		if err == nil {
			resp.Body.Close()
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("server did not start at %s", url)
}

func postNotice(t *testing.T, base, key string, notice map[string]any) int {
	t.Helper()
	raw, err := json.Marshal(notice)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, base+"/v1/notices", bytes.NewReader(raw))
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
	return resp.StatusCode
}

func cloneMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
