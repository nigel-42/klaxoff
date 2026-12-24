package influent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nigel-42/klaxoff/internal/storage"
)

type stubActionSink struct {
	actions []UserAction
	err     error
}

func (s *stubActionSink) SubmitAction(ctx context.Context, action UserAction) error {
	s.actions = append(s.actions, action)
	return s.err
}

func TestHTTPAckAdapterConfirmAndPostActions(t *testing.T) {
	store, err := storage.Open(filepath.Join(t.TempDir(), "klaxoff.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	plaintext, _, err := GenerateAPIKey([]string{"src-a"})
	if err != nil {
		t.Fatal(err)
	}
	listen := "127.0.0.1:0"
	setup, err := json.Marshal(map[string]any{
		"keys": []map[string]any{{"key": plaintext, "sources": []string{"src-a"}}},
		"ack_sources": map[string]any{
			"web": map[string]any{"base_url": "http://example.test"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	adapter := &httpAckAdapter{}
	sink := &stubSink{}
	actions := &stubActionSink{}
	if err := adapter.Prepare(context.Background(), Options{
		Config:     json.RawMessage(`{"listen":"` + listen + `"}`),
		Setup:      setup,
		Store:      store,
		Sink:       sink,
		ActionSink: actions,
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- adapter.Start(ctx) }()

	base := "http://" + adapter.addr()
	waitHTTP(t, base+"/healthz")

	resp, err := http.Get(base + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("healthz = %d", resp.StatusCode)
	}

	formatted, err := adapter.FormatAction(context.Background(), ActionFormatRequest{
		Kind: ActionKindAck, Token: "tok-1", AckSource: "web",
	})
	if err != nil {
		t.Fatal(err)
	}
	if formatted != "http://example.test/v1/ack/tok-1" {
		t.Fatalf("FormatAction = %q", formatted)
	}

	confirm, err := http.Get(base + "/v1/ack/tok-1")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(confirm.Body)
	confirm.Body.Close()
	if confirm.StatusCode != http.StatusOK || !strings.Contains(string(body), `method="POST"`) {
		t.Fatalf("confirm page = %d %s", confirm.StatusCode, body)
	}
	if len(actions.actions) != 0 {
		t.Fatal("GET confirmation mutated state")
	}

	post, err := http.Post(base+"/v1/ack/tok-1?actor=will", "application/x-www-form-urlencoded", nil)
	if err != nil {
		t.Fatal(err)
	}
	post.Body.Close()
	if post.StatusCode != http.StatusOK {
		t.Fatalf("POST ack = %d", post.StatusCode)
	}
	if len(actions.actions) != 1 || actions.actions[0].Kind != ActionKindAck || actions.actions[0].Token != "tok-1" || actions.actions[0].Actor != "will" {
		t.Fatalf("actions = %#v", actions.actions)
	}

	sources, err := store.ListSources(httpAckAdapterName)
	if err != nil {
		t.Fatal(err)
	}
	if len(sources) != 1 || sources[0] != "src-a" {
		t.Fatalf("sources = %#v", sources)
	}
	ackSources, err := store.ListAckSources(httpAckAdapterName)
	if err != nil {
		t.Fatal(err)
	}
	if len(ackSources) != 1 || ackSources[0] != "web" {
		t.Fatalf("ack sources = %#v", ackSources)
	}

	cancel()
	<-done
}

func TestHTTPAdapterStaysSourceOnly(t *testing.T) {
	var adapter Adapter = &httpAdapter{}
	if _, ok := adapter.(UserActionAdapter); ok {
		t.Fatal("http adapter should remain source-only")
	}
	var dual Adapter = &httpAckAdapter{}
	if _, ok := dual.(UserActionAdapter); !ok {
		t.Fatal("http-ack adapter should implement UserActionAdapter")
	}
}

func TestCompiledRegistryIncludesHTTPAck(t *testing.T) {
	enabled, err := CompiledRegistry().Enable([]string{"http-ack"})
	if err != nil {
		t.Fatal(err)
	}
	if len(enabled) != 1 || enabled[0].Name() != "http-ack" {
		t.Fatalf("enabled = %#v", enabled)
	}
}

func (a *httpAckAdapter) addr() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.listener == nil {
		return a.listen
	}
	return a.listener.Addr().String()
}
