package influent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/nigel-42/klaxoff/internal/core"
	"github.com/nigel-42/klaxoff/internal/storage"
)

type redactedKey struct {
	ID      string   `json:"id"`
	Sources []string `json:"sources"`
}

type keyWriteRequest struct {
	ID      string   `json:"id"`
	Key     string   `json:"key"`
	Salt    string   `json:"salt"`
	Hash    string   `json:"hash"`
	Sources []string `json:"sources"`
}

type createdKeyResponse struct {
	ID      string   `json:"id"`
	Key     string   `json:"key,omitempty"`
	Sources []string `json:"sources"`
}

func (a *httpAdapter) RegisterConfigRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /config", a.handleGetConfig)
	mux.HandleFunc("GET /keys", a.handleListKeys)
	mux.HandleFunc("POST /keys", a.handleCreateKey)
	mux.HandleFunc("PATCH /keys/{id}", a.handlePatchKey)
	mux.HandleFunc("DELETE /keys/{id}", a.handleDeleteKey)
}

func (a *httpAckAdapter) RegisterConfigRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /config", a.handleGetConfig)
	mux.HandleFunc("GET /keys", a.handleListKeys)
	mux.HandleFunc("POST /keys", a.handleCreateKey)
	mux.HandleFunc("PATCH /keys/{id}", a.handlePatchKey)
	mux.HandleFunc("DELETE /keys/{id}", a.handleDeleteKey)
	mux.HandleFunc("GET /ack-sources", a.handleListAckSources)
	mux.HandleFunc("PUT /ack-sources/{name}", a.handlePutAckSource)
	mux.HandleFunc("DELETE /ack-sources/{name}", a.handleDeleteAckSource)
}

func (a *httpAdapter) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	listen := a.listen
	keys := a.keys
	a.mu.Unlock()
	writeAdapterJSON(w, http.StatusOK, map[string]any{
		"listen": listen,
		"keys":   redactKeys(keys.Keys),
	})
}

func (a *httpAckAdapter) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	listen := a.listen
	runtime := a.runtime
	a.mu.Unlock()
	writeAdapterJSON(w, http.StatusOK, map[string]any{
		"listen":      listen,
		"keys":        redactKeys(runtime.Keys),
		"ack_sources": runtime.AckSources,
	})
}

func (a *httpAdapter) handleListKeys(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	keys := a.keys
	a.mu.Unlock()
	writeAdapterJSON(w, http.StatusOK, redactKeys(keys.Keys))
}

func (a *httpAckAdapter) handleListKeys(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	keys := a.runtime.Keys
	a.mu.Unlock()
	writeAdapterJSON(w, http.StatusOK, redactKeys(keys))
}

func redactKeys(keys []HTTPKeyEntry) []redactedKey {
	out := make([]redactedKey, 0, len(keys))
	for _, key := range keys {
		out = append(out, redactedKey{ID: key.ID, Sources: append([]string(nil), key.Sources...)})
	}
	return out
}

func (a *httpAdapter) handleCreateKey(w http.ResponseWriter, r *http.Request) {
	entry, plaintext, err := decodeKeyWrite(r, true)
	if err != nil {
		writeAdapterError(w, http.StatusBadRequest, err.Error())
		return
	}
	a.mu.Lock()
	cfg := a.keys
	cfg.Keys = append(append([]HTTPKeyEntry{}, cfg.Keys...), entry)
	a.mu.Unlock()
	if err := a.saveAndReload(r.Context(), cfg); err != nil {
		writeAdapterError(w, statusForAdapterErr(err), err.Error())
		return
	}
	writeAdapterJSON(w, http.StatusCreated, createdKeyResponse{ID: entry.ID, Key: plaintext, Sources: entry.Sources})
}

func (a *httpAckAdapter) handleCreateKey(w http.ResponseWriter, r *http.Request) {
	entry, plaintext, err := decodeKeyWrite(r, true)
	if err != nil {
		writeAdapterError(w, http.StatusBadRequest, err.Error())
		return
	}
	a.mu.Lock()
	cfg := a.runtime
	cfg.Keys = append(append([]HTTPKeyEntry{}, cfg.Keys...), entry)
	a.mu.Unlock()
	if err := a.saveAndReload(r.Context(), cfg, true, false); err != nil {
		writeAdapterError(w, statusForAdapterErr(err), err.Error())
		return
	}
	writeAdapterJSON(w, http.StatusCreated, createdKeyResponse{ID: entry.ID, Key: plaintext, Sources: entry.Sources})
}

func (a *httpAdapter) handlePatchKey(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	req, err := decodeKeyPatch(r)
	if err != nil {
		writeAdapterError(w, http.StatusBadRequest, err.Error())
		return
	}
	a.mu.Lock()
	cfg := a.keys
	a.mu.Unlock()
	updated, found, err := applyKeyPatch(cfg.Keys, id, req)
	if err != nil {
		writeAdapterError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !found {
		writeAdapterError(w, http.StatusNotFound, "key not found")
		return
	}
	cfg.Keys = updated
	if err := a.saveAndReload(r.Context(), cfg); err != nil {
		writeAdapterError(w, statusForAdapterErr(err), err.Error())
		return
	}
	writeAdapterJSON(w, http.StatusOK, redactedKey{ID: id, Sources: reqSourcesOrExisting(updated, id)})
}

func (a *httpAckAdapter) handlePatchKey(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	req, err := decodeKeyPatch(r)
	if err != nil {
		writeAdapterError(w, http.StatusBadRequest, err.Error())
		return
	}
	a.mu.Lock()
	cfg := a.runtime
	a.mu.Unlock()
	updated, found, err := applyKeyPatch(cfg.Keys, id, req)
	if err != nil {
		writeAdapterError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !found {
		writeAdapterError(w, http.StatusNotFound, "key not found")
		return
	}
	cfg.Keys = updated
	if err := a.saveAndReload(r.Context(), cfg, true, false); err != nil {
		writeAdapterError(w, statusForAdapterErr(err), err.Error())
		return
	}
	writeAdapterJSON(w, http.StatusOK, redactedKey{ID: id, Sources: reqSourcesOrExisting(updated, id)})
}

func reqSourcesOrExisting(keys []HTTPKeyEntry, id string) []string {
	for _, key := range keys {
		if key.ID == id {
			return key.Sources
		}
	}
	return nil
}

func (a *httpAdapter) handleDeleteKey(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	a.mu.Lock()
	cfg := a.keys
	a.mu.Unlock()
	updated, found := deleteKey(cfg.Keys, id)
	if !found {
		writeAdapterError(w, http.StatusNotFound, "key not found")
		return
	}
	cfg.Keys = updated
	if err := a.saveAndReload(r.Context(), cfg); err != nil {
		writeAdapterError(w, statusForAdapterErr(err), err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *httpAckAdapter) handleDeleteKey(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	a.mu.Lock()
	cfg := a.runtime
	a.mu.Unlock()
	updated, found := deleteKey(cfg.Keys, id)
	if !found {
		writeAdapterError(w, http.StatusNotFound, "key not found")
		return
	}
	cfg.Keys = updated
	if err := a.saveAndReload(r.Context(), cfg, true, false); err != nil {
		writeAdapterError(w, statusForAdapterErr(err), err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *httpAckAdapter) handleListAckSources(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	sources := a.runtime.AckSources
	a.mu.Unlock()
	if sources == nil {
		sources = map[string]httpAckSourceConfig{}
	}
	writeAdapterJSON(w, http.StatusOK, sources)
}

func (a *httpAckAdapter) handlePutAckSource(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.PathValue("name"))
	var body httpAckSourceConfig
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeAdapterError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if name == "" || strings.TrimSpace(body.BaseURL) == "" {
		writeAdapterError(w, http.StatusBadRequest, "base_url is required")
		return
	}
	a.mu.Lock()
	cfg := a.runtime
	if cfg.AckSources == nil {
		cfg.AckSources = map[string]httpAckSourceConfig{}
	} else {
		copied := map[string]httpAckSourceConfig{}
		for k, v := range cfg.AckSources {
			copied[k] = v
		}
		cfg.AckSources = copied
	}
	cfg.AckSources[name] = body
	a.mu.Unlock()
	if err := a.saveAndReload(r.Context(), cfg, false, true); err != nil {
		writeAdapterError(w, statusForAdapterErr(err), err.Error())
		return
	}
	writeAdapterJSON(w, http.StatusOK, map[string]any{name: cfg.AckSources[name]})
}

func (a *httpAckAdapter) handleDeleteAckSource(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	a.mu.Lock()
	cfg := a.runtime
	_, ok := cfg.AckSources[name]
	if ok {
		copied := map[string]httpAckSourceConfig{}
		for k, v := range cfg.AckSources {
			if k != name {
				copied[k] = v
			}
		}
		cfg.AckSources = copied
	}
	a.mu.Unlock()
	if !ok {
		writeAdapterError(w, http.StatusNotFound, "ack source not found")
		return
	}
	if err := a.saveAndReload(r.Context(), cfg, false, true); err != nil {
		writeAdapterError(w, statusForAdapterErr(err), err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func decodeKeyWrite(r *http.Request, requireSources bool) (HTTPKeyEntry, string, error) {
	var req keyWriteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		return HTTPKeyEntry{}, "", fmt.Errorf("invalid json")
	}
	if requireSources && len(req.Sources) == 0 {
		return HTTPKeyEntry{}, "", fmt.Errorf("sources is required")
	}
	return materializeKey(req, "")
}

func decodeKeyPatch(r *http.Request) (keyWriteRequest, error) {
	var req keyWriteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		return keyWriteRequest{}, fmt.Errorf("invalid json")
	}
	return req, nil
}

func materializeKey(req keyWriteRequest, existingID string) (HTTPKeyEntry, string, error) {
	plaintext := strings.TrimSpace(req.Key)
	hasHash := strings.TrimSpace(req.Salt) != "" || strings.TrimSpace(req.Hash) != ""
	if plaintext != "" && hasHash {
		return HTTPKeyEntry{}, "", fmt.Errorf("provide either a plaintext key or a salted hash, not both")
	}
	id := strings.TrimSpace(req.ID)
	if id == "" {
		id = existingID
	}
	if id == "" {
		generated, err := generateKeyID()
		if err != nil {
			return HTTPKeyEntry{}, "", err
		}
		id = generated
	}
	if plaintext != "" {
		entry, err := hashAPIKey(plaintext, req.Sources)
		if err != nil {
			return HTTPKeyEntry{}, "", err
		}
		entry.ID = id
		return entry, "", nil
	}
	if hasHash {
		entry := HTTPKeyEntry{ID: id, Salt: req.Salt, Hash: req.Hash, Sources: append([]string(nil), req.Sources...)}
		if err := validateHashedKey(entry); err != nil {
			return HTTPKeyEntry{}, "", err
		}
		return entry, "", nil
	}
	generatedPlain, entry, err := GenerateAPIKey(req.Sources)
	if err != nil {
		return HTTPKeyEntry{}, "", err
	}
	entry.ID = id
	return entry, generatedPlain, nil
}

func applyKeyPatch(keys []HTTPKeyEntry, id string, req keyWriteRequest) ([]HTTPKeyEntry, bool, error) {
	out := append([]HTTPKeyEntry{}, keys...)
	for i, key := range out {
		if key.ID != id {
			continue
		}
		next := key
		if req.Sources != nil {
			next.Sources = append([]string(nil), req.Sources...)
		}
		plaintext := strings.TrimSpace(req.Key)
		hasHash := strings.TrimSpace(req.Salt) != "" || strings.TrimSpace(req.Hash) != ""
		if plaintext != "" || hasHash {
			req.Sources = next.Sources
			req.ID = id
			entry, _, err := materializeKey(req, id)
			if err != nil {
				return nil, true, err
			}
			next = entry
		}
		if err := validateHashedKey(next); err != nil {
			return nil, true, err
		}
		out[i] = next
		return out, true, nil
	}
	return keys, false, nil
}

func deleteKey(keys []HTTPKeyEntry, id string) ([]HTTPKeyEntry, bool) {
	out := make([]HTTPKeyEntry, 0, len(keys))
	found := false
	for _, key := range keys {
		if key.ID == id {
			found = true
			continue
		}
		out = append(out, key)
	}
	return out, found
}

func (a *httpAdapter) saveAndReload(ctx context.Context, cfg HTTPRuntimeConfig) error {
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	normalized, err := a.ValidateConfig(raw)
	if err != nil {
		a.reportSourceUpdateFailure(ctx, err)
		return err
	}
	if a.store == nil {
		return fmt.Errorf("store is required")
	}
	if err := a.store.SaveInfluentAdapterConfig(storage.AdapterConfig{
		Name: httpAdapterName, Settings: string(normalized), BlobVersion: httpConfigVersion,
	}); err != nil {
		a.reportSourceUpdateFailure(ctx, err)
		return err
	}
	parsed, err := parseHTTPRuntimeConfig(normalized)
	if err != nil {
		return err
	}
	a.mu.Lock()
	a.keys = parsed
	publisher := a.sourcePublisher
	store := a.store
	a.mu.Unlock()
	sources := sourcesFromKeys(parsed)
	if publisher != nil {
		return publisher.PublishSources(ctx, sources)
	}
	if store != nil {
		return store.PublishSources(ctx, httpAdapterName, sources)
	}
	return nil
}

func (a *httpAckAdapter) saveAndReload(ctx context.Context, cfg HTTPAckRuntimeConfig, publishSources, publishAcks bool) error {
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	normalized, err := a.ValidateConfig(raw)
	if err != nil {
		a.reportSourceUpdateFailure(ctx, err)
		return err
	}
	if a.store == nil {
		return fmt.Errorf("store is required")
	}
	if err := a.store.SaveInfluentAdapterConfig(storage.AdapterConfig{
		Name: httpAckAdapterName, Settings: string(normalized), BlobVersion: httpAckConfigVersion,
	}); err != nil {
		a.reportSourceUpdateFailure(ctx, err)
		return err
	}
	parsed, err := parseHTTPAckRuntimeConfig(normalized)
	if err != nil {
		return err
	}
	a.mu.Lock()
	a.runtime = parsed
	sourcePublisher := a.sourcePublisher
	ackPublisher := a.ackSourcePublisher
	store := a.store
	a.mu.Unlock()
	if publishSources {
		sources := sourcesFromKeys(HTTPRuntimeConfig{Keys: parsed.Keys})
		if sourcePublisher != nil {
			if err := sourcePublisher.PublishSources(ctx, sources); err != nil {
				return err
			}
		} else if store != nil {
			if err := store.PublishSources(ctx, httpAckAdapterName, sources); err != nil {
				return err
			}
		}
	}
	if publishAcks {
		names := make([]string, 0, len(parsed.AckSources))
		for name := range parsed.AckSources {
			names = append(names, name)
		}
		if ackPublisher != nil {
			return ackPublisher.PublishAckSources(ctx, names)
		}
		if store != nil {
			return store.PublishAckSources(ctx, httpAckAdapterName, names)
		}
	}
	return nil
}

func (a *httpAdapter) reportSourceUpdateFailure(ctx context.Context, cause error) {
	reportAdapterFailure(ctx, a.sink, httpAdapterName, cause)
}

func (a *httpAckAdapter) reportSourceUpdateFailure(ctx context.Context, cause error) {
	reportAdapterFailure(ctx, a.sink, httpAckAdapterName, cause)
}

func reportAdapterFailure(ctx context.Context, sink Sink, adapter string, cause error) {
	if sink == nil || cause == nil {
		return
	}
	_ = sink.Submit(ctx, core.Notice{
		ID:       adapter + "-source-update",
		Source:   "klaxoffCore",
		Type:     core.TypeNotify,
		Subject:  adapter,
		Topic:    "klaxoffCore.sourceUpdateFailure",
		Severity: core.SeverityWarning,
		Data:     core.NoticeData{Title: "source config update failed", Body: cause.Error()},
	})
}

func writeAdapterJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeAdapterError(w http.ResponseWriter, status int, message string) {
	writeAdapterJSON(w, status, map[string]string{"error": message})
}

func statusForAdapterErr(err error) int {
	if err == nil {
		return http.StatusOK
	}
	return http.StatusBadRequest
}
