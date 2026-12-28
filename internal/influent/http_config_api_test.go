package influent

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nigel-42/klaxoff/internal/storage"
)

func TestHTTPConfigAPICreatesPatchesAndReloadsKeys(t *testing.T) {
	store := openInfluentStore(t)
	adapter := &httpAdapter{}
	listen := "127.0.0.1:0"
	if err := adapter.Prepare(context.Background(), Options{
		Config: json.RawMessage(`{"listen":"` + listen + `"}`),
		Store:  store,
		Sink:   &stubSink{},
	}); err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	adapter.RegisterConfigRoutes(mux)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/keys", bytes.NewBufferString(`{"sources":["src-a"]}`))
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create key = %d %s", rec.Code, rec.Body.String())
	}
	var created createdKeyResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.ID == "" || created.Key == "" {
		t.Fatalf("created = %#v", created)
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/keys", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("list keys = %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), created.Key) || strings.Contains(rec.Body.String(), `"salt"`) || strings.Contains(rec.Body.String(), `"hash"`) {
		t.Fatalf("keys leaked secrets: %s", rec.Body.String())
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/config", nil))
	if strings.Contains(rec.Body.String(), `"salt"`) || strings.Contains(rec.Body.String(), created.Key) {
		t.Fatalf("config leaked secrets: %s", rec.Body.String())
	}

	rec = httptest.NewRecorder()
	patch := httptest.NewRequest(http.MethodPatch, "/keys/"+created.ID, bytes.NewBufferString(`{"sources":["src-b"]}`))
	mux.ServeHTTP(rec, patch)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch key = %d %s", rec.Code, rec.Body.String())
	}

	sources, err := store.ListSources(httpAdapterName)
	if err != nil {
		t.Fatal(err)
	}
	if len(sources) != 1 || sources[0] != "src-b" {
		t.Fatalf("published sources = %#v", sources)
	}

	noticeBody := `{"id":"n-1","source":"src-b","type":"klaxoff.notify","subject":"disk","time":"2026-12-22T12:00:00Z","topic":"infra.storage","severity":"critical","data":{"title":"Disk","body":"low"}}`
	noticeReq := httptest.NewRequest(http.MethodPost, "/v1/notices", bytes.NewBufferString(noticeBody))
	noticeReq.Header.Set("Authorization", "Bearer "+created.Key)
	adapter.mu.Lock()
	keys := adapter.keys
	sink := adapter.sink
	adapter.mu.Unlock()
	noticeRec := httptest.NewRecorder()
	handleNoticePOST(noticeRec, noticeReq, sink, keys)
	if noticeRec.Code != http.StatusAccepted {
		t.Fatalf("notice after reload = %d %s", noticeRec.Code, noticeRec.Body.String())
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/keys/"+created.ID, nil))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete key = %d %s", rec.Code, rec.Body.String())
	}
}

func TestHTTPLoadsBlobWithoutKeyID(t *testing.T) {
	store := openInfluentStore(t)
	_, entry, err := GenerateAPIKey([]string{"src"})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{
		"keys": []map[string]any{{
			"salt": entry.Salt, "hash": entry.Hash, "sources": entry.Sources,
		}},
	})
	if err := store.SaveInfluentAdapterConfig(storage.AdapterConfig{Name: "http", Settings: string(raw), BlobVersion: 1}); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadHTTPRuntimeConfig(store)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Keys) != 1 || cfg.Keys[0].ID == "" {
		t.Fatalf("loaded keys = %#v", cfg.Keys)
	}
	stored, err := store.GetInfluentAdapterConfig("http")
	if err != nil {
		t.Fatal(err)
	}
	if stored.BlobVersion != 1 {
		t.Fatalf("blob_version = %d", stored.BlobVersion)
	}
	if !strings.Contains(stored.Settings, `"id"`) {
		t.Fatalf("stored blob missing generated id: %s", stored.Settings)
	}
}

func TestHTTPAckConfigAPIAckSources(t *testing.T) {
	store := openInfluentStore(t)
	adapter := &httpAckAdapter{}
	if err := adapter.Prepare(context.Background(), Options{
		Config: json.RawMessage(`{"listen":"127.0.0.1:0"}`),
		Store:  store,
		Sink:   &stubSink{},
	}); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	adapter.RegisterConfigRoutes(mux)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/ack-sources/mail", bytes.NewBufferString(`{"base_url":"https://ack.example"}`))
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("put ack source = %d %s", rec.Code, rec.Body.String())
	}
	published, err := store.ListAckSources(httpAckAdapterName)
	if err != nil {
		t.Fatal(err)
	}
	if len(published) != 1 || published[0] != "mail" {
		t.Fatalf("published ack sources = %#v", published)
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ack-sources", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "https://ack.example") {
		t.Fatalf("list ack sources = %d %s", rec.Code, rec.Body.String())
	}
}

func openInfluentStore(t *testing.T) *storage.Store {
	t.Helper()
	store, err := storage.Open(filepath.Join(t.TempDir(), "klaxoff.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}
