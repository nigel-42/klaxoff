package effluent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nigel-42/klaxoff/internal/storage"
)

func TestSlogValidateConfigRejectsMissingAndInvalidFields(t *testing.T) {
	adapter := &slogAdapter{}
	if _, err := adapter.ValidateConfig(json.RawMessage(`{"targets":{"ops":{"format":"text"}}}`)); err == nil {
		t.Fatal("expected missing output to fail")
	}
	if _, err := adapter.ValidateConfig(json.RawMessage(`{"targets":{"ops":{"output":"stderr"}}}`)); err == nil {
		t.Fatal("expected missing format to fail")
	}
	if _, err := adapter.ValidateConfig(json.RawMessage(`{"targets":{"ops":{"output":"stderr","format":"yaml"}}}`)); err == nil {
		t.Fatal("expected invalid format to fail")
	}
}

func TestSlogValidateConfigAppliesDefaultFileLimit(t *testing.T) {
	adapter := &slogAdapter{}
	normalized, err := adapter.ValidateConfig(json.RawMessage(`{"targets":{"file":{"output":"/tmp/klaxoff.log","format":"json"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	var cfg slogRuntimeConfig
	if err := json.Unmarshal(normalized, &cfg); err != nil {
		t.Fatal(err)
	}
	target := cfg.Targets["file"]
	if target.Limit == nil || *target.Limit != defaultSlogFileLimit {
		t.Fatalf("file limit = %#v, want %d", target.Limit, defaultSlogFileLimit)
	}

	normalized, err = adapter.ValidateConfig(json.RawMessage(`{"targets":{"err":{"output":"stderr","format":"text"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(normalized, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Targets["err"].Limit != nil {
		t.Fatalf("stderr target should not get a prune limit: %#v", cfg.Targets["err"])
	}
}

func TestSlogLogsAckAndResolveActionsWhenPresent(t *testing.T) {
	text, err := formatSlogDelivery(Delivery{
		ID: "n-1", Title: "Disk low",
		AckActions:     []string{"http://ack.example/v1/ack/a"},
		ResolveActions: []string{"http://ack.example/v1/resolve/r"},
	}, "text")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "ack=http://ack.example/v1/ack/a") || !strings.Contains(text, "resolve=http://ack.example/v1/resolve/r") {
		t.Fatalf("text actions = %q", text)
	}

	digest, err := formatSlogDelivery(Delivery{
		Kind: storage.KindDigest,
		Digest: []DigestItem{
			{ID: "a", Title: "one"},
			{ID: "b", Title: "two", AckActions: []string{"http://ack.example/v1/ack/b"}, ResolveActions: []string{"http://ack.example/v1/resolve/s"}},
		},
	}, "text")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(digest, "title=one ack=") {
		t.Fatalf("older digest item logged actions: %q", digest)
	}
	if !strings.Contains(digest, "ack=http://ack.example/v1/ack/b") {
		t.Fatalf("newest digest item missing actions: %q", digest)
	}
}

func TestSlogFormatsNoticeAndDigestWithMessageBreaks(t *testing.T) {
	when := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	text, err := formatSlogDelivery(Delivery{
		ID: "n-1", Source: "src", Subject: "disk", Topic: "infra.storage", Severity: "critical",
		Time: when, Title: "Disk low", Body: "under 5%",
	}, "text")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "title=Disk low") || !strings.Contains(text, "body=under 5%") {
		t.Fatalf("text format = %q", text)
	}

	digest, err := formatSlogDelivery(Delivery{
		Kind:   storage.KindDigest,
		Target: "ops",
		Digest: []DigestItem{
			{ID: "a", Title: "one", Body: "first"},
			{ID: "b", Title: "two", Body: "second"},
		},
	}, "text")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(digest, slogDigestMessageBreak) {
		t.Fatalf("digest text missing message break: %q", digest)
	}
	if !strings.Contains(digest, "title=one") || !strings.Contains(digest, "title=two") {
		t.Fatalf("digest text = %q", digest)
	}

	jsonDigest, err := formatSlogDelivery(Delivery{
		Kind: storage.KindDigest,
		Digest: []DigestItem{
			{ID: "a", Title: "one"},
			{ID: "b", Title: "two"},
		},
	}, "json")
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(jsonDigest), &payload); err != nil {
		t.Fatal(err)
	}
	messages, _ := payload["messages"].([]any)
	if payload["kind"] != storage.KindDigest || len(messages) != 2 {
		t.Fatalf("json digest = %#v", payload)
	}
}

func TestSlogFileTargetAppendsAndPrunesOldestRecords(t *testing.T) {
	path := filepath.Join(t.TempDir(), "slog.log")
	limit := 40
	adapter := &slogAdapter{
		targets: map[string]slogTargetConfig{
			"file": {Output: path, Format: "text", Limit: &limit},
		},
		prepared: true,
		files:    map[string]*sync.Mutex{},
	}

	for _, title := range []string{"first-record", "second-record", "third-record"} {
		if err := adapter.Send(context.Background(), Delivery{Target: "file", Title: title}); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) > limit && !strings.Contains(string(data), "third-record") {
		t.Fatalf("pruned file lost newest record: %q", data)
	}
	if strings.Contains(string(data), "first-record") && len(data) > limit {
		t.Fatalf("file stayed over limit with oldest record: %q", data)
	}
}

func TestSlogFileKeepsSingleRecordLargerThanLimit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "slog.log")
	limit := 16
	adapter := &slogAdapter{
		targets:  map[string]slogTargetConfig{"file": {Output: path, Format: "text", Limit: &limit}},
		prepared: true,
		files:    map[string]*sync.Mutex{},
	}
	title := strings.Repeat("x", 40)
	if err := adapter.Send(context.Background(), Delivery{Target: "file", Title: title}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), title) {
		t.Fatalf("oversized record was dropped: %q", data)
	}
}

func TestSlogPreparePublishesConfiguredTargets(t *testing.T) {
	store, err := storage.Open(filepath.Join(t.TempDir(), "klaxoff.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	adapter := &slogAdapter{}
	if err := adapter.Prepare(context.Background(), Options{
		Store: store,
		Setup: json.RawMessage(`{"targets":{"stderr":{"output":"stderr","format":"text"},"file":{"output":"/tmp/klaxoff-slog.log","format":"json"}}}`),
	}); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetTarget("slog", "stderr")
	if err != nil {
		t.Fatal(err)
	}
	if got == nil {
		t.Fatal("stderr target was not published")
	}
	got, err = store.GetTarget("slog", "file")
	if err != nil {
		t.Fatal(err)
	}
	if got == nil {
		t.Fatal("file target was not published")
	}
}

func TestSlogLaunchDefaultsAndBackoff(t *testing.T) {
	adapter := &slogAdapter{}
	if err := adapter.Prepare(context.Background(), Options{}); err != nil {
		t.Fatal(err)
	}
	if adapter.Backoff(1) != time.Second {
		t.Fatalf("backoff(1) = %s, want 1s", adapter.Backoff(1))
	}
	if adapter.Backoff(2) != 2*time.Second {
		t.Fatalf("backoff(2) = %s, want 2s", adapter.Backoff(2))
	}
	if adapter.Backoff(10) != 30*time.Second {
		t.Fatalf("backoff(10) = %s, want 30s", adapter.Backoff(10))
	}
	if adapter.GiveUpAfter() != time.Minute {
		t.Fatalf("give up = %s, want 1m", adapter.GiveUpAfter())
	}
	if adapter.DeadAfterConsecutiveFailures() != 10 {
		t.Fatalf("dead after = %d, want 10", adapter.DeadAfterConsecutiveFailures())
	}
	if adapter.SupportsDeliveryReceipts() {
		t.Fatal("slog should not support delivery receipts")
	}
}

func TestCompiledRegistryIncludesSlog(t *testing.T) {
	enabled, err := CompiledRegistry().Enable([]string{"slog"})
	if err != nil {
		t.Fatal(err)
	}
	if len(enabled) != 1 || enabled[0].Name() != "slog" {
		t.Fatalf("enabled = %#v", enabled)
	}
}
