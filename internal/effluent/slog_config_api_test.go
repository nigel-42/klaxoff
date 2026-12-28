package effluent

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/nigel-42/klaxoff/internal/storage"
)

func TestSlogConfigAPIAddsAndRemovesTargetsLive(t *testing.T) {
	store, err := storage.Open(filepath.Join(t.TempDir(), "klaxoff.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	adapter := &slogAdapter{}
	if err := adapter.Prepare(context.Background(), Options{
		Store: store,
		Setup: json.RawMessage(`{"targets":{"ops":{"output":"stderr","format":"text"}}}`),
	}); err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	adapter.RegisterConfigRoutes(mux)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/config", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("get config = %d %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	put := httptest.NewRequest(http.MethodPut, "/targets/alerts", bytes.NewBufferString(`{"output":"stdout","format":"json"}`))
	mux.ServeHTTP(rec, put)
	if rec.Code != http.StatusOK {
		t.Fatalf("put target = %d %s", rec.Code, rec.Body.String())
	}

	if err := adapter.Send(context.Background(), Delivery{Target: "alerts", Title: "Disk", Body: "low"}); err != nil {
		t.Fatalf("send to new target: %v", err)
	}

	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	if _, err := store.AddScheduledMessage(storage.ScheduledMessage{
		DueAt: now, Adapter: "slog", Target: "alerts",
		DeliveryContent: storage.DeliveryContent{Title: "Disk"},
	}); err != nil {
		t.Fatal(err)
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/targets/alerts", nil))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete target = %d %s", rec.Code, rec.Body.String())
	}
	if err := adapter.Send(context.Background(), Delivery{Target: "alerts", Title: "Disk"}); err == nil {
		t.Fatal("expected send to removed target to fail")
	}
	left, err := store.ListScheduledMessagesForTarget("slog", "alerts")
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 0 {
		t.Fatalf("scheduled rows remained: %#v", left)
	}
	published, err := store.GetTarget("slog", "alerts")
	if err != nil {
		t.Fatal(err)
	}
	if published != nil {
		t.Fatalf("removed target still published: %#v", published)
	}
}
