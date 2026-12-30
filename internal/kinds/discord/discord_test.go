package discord

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nigel-42/klaxoff/internal/effluent"
	"github.com/nigel-42/klaxoff/internal/kind"
)

func TestDiscordSchemaAndValidation(t *testing.T) {
	k := &Kind{}
	if errs := kind.CompletenessErrors("discord.settings", k.Settings(), k.DescribeSettings()); len(errs) > 0 {
		t.Fatal(errs)
	}
	if errs := kind.CompletenessErrors("discord.target", k.Row("target"), k.DescribeRow("target")); len(errs) > 0 {
		t.Fatal(errs)
	}
	row := &targetSettings{WebhookURL: "https://discord.example/api/webhooks/1/token", Mention: "abc", MentionType: "user"}
	if errs := k.ValidateRow("target", row); len(errs) == 0 {
		t.Fatal("expected invalid mention")
	}
	row = &targetSettings{WebhookURL: "https://discord.example/api/webhooks/1/token", Mention: "123"}
	if errs := k.ValidateRow("target", row); len(errs) == 0 {
		t.Fatal("expected mention type")
	}
}

func TestDiscordSecretIsMarked(t *testing.T) {
	schema, err := kind.SchemaOf((&Kind{}).Row("target"), (&Kind{}).DescribeRow("target"))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, field := range schema {
		if field.Name == "webhook_url" {
			found = field.Secret
		}
	}
	if !found {
		t.Fatal("webhook_url must be a secret")
	}
}

func TestDiscordDeliveryRetryAndRateLimit(t *testing.T) {
	var posts atomic.Int32
	var saw429 atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method %s", r.Method)
		}
		n := posts.Add(1)
		if n == 1 {
			http.Error(w, "nope", http.StatusBadGateway)
			return
		}
		if n == 2 {
			saw429.Store(true)
			w.Header().Set("Retry-After", "0.05")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"retry_after":0.05}`))
			return
		}
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "discord.example") {
			t.Errorf("payload leaked url: %s", body)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	k := &Kind{client: server.Client()}
	row := kind.Row{Name: "ops", Settings: map[string]any{}, Secrets: map[string]any{"webhook_url": server.URL + "/api/webhooks/1/secret-token"}}
	delivery := effluent.Delivery{Title: "Disk", Body: "low", Subject: "disk", Source: "ops", Topic: "servers.nas", Severity: "critical"}
	if err := k.Send(context.Background(), row, delivery); err == nil || !strings.Contains(err.Error(), "retryable") {
		t.Fatalf("first send = %v", err)
	}
	start := time.Now()
	if err := k.Send(context.Background(), row, delivery); err == nil || !strings.Contains(err.Error(), "429") {
		t.Fatalf("rate limited send = %v", err)
	}
	if time.Since(start) < 40*time.Millisecond {
		t.Fatal("429 did not wait for Retry-After")
	}
	if err := k.Send(context.Background(), row, delivery); err != nil {
		t.Fatal(err)
	}
	if !saw429.Load() || posts.Load() != 3 {
		t.Fatalf("posts = %d", posts.Load())
	}
}

func TestDiscordActions(t *testing.T) {
	var posts atomic.Int32
	var gets atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			gets.Add(1)
			w.WriteHeader(http.StatusOK)
		case http.MethodPost:
			posts.Add(1)
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("method %s", r.Method)
		}
	}))
	defer server.Close()
	k := &Kind{client: server.Client()}
	row := kind.Row{Name: "ops", Secrets: map[string]any{"webhook_url": server.URL}}
	if got := k.RunAction(context.Background(), "verify_connection", &row, nil); !got.OK {
		t.Fatalf("verify = %#v", got)
	}
	if posts.Load() != 0 || gets.Load() != 1 {
		t.Fatalf("verify posted: posts=%d gets=%d", posts.Load(), gets.Load())
	}
	if got := k.RunAction(context.Background(), "send_test", &row, nil); !got.OK {
		t.Fatalf("send test = %#v", got)
	}
	if posts.Load() != 1 {
		t.Fatalf("send test posts = %d", posts.Load())
	}
}

func TestDiscordErrorHidesWebhook(t *testing.T) {
	k := &Kind{client: http.DefaultClient}
	row := kind.Row{Name: "ops", Secrets: map[string]any{"webhook_url": "http://127.0.0.1:1/api/webhooks/1/secret-token"}}
	err := k.Send(context.Background(), row, effluent.Delivery{Title: "x", Severity: "info"})
	if err == nil {
		t.Fatal("expected error")
	}
	if strings.Contains(err.Error(), "secret-token") || strings.Contains(err.Error(), "http://") {
		t.Fatalf("error leaked webhook: %v", err)
	}
	_ = json.RawMessage(nil)
}
