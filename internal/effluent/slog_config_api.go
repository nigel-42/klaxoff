package effluent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/nigel-42/klaxoff/internal/storage"
)

func (a *slogAdapter) RegisterConfigRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /config", a.handleGetConfig)
	mux.HandleFunc("GET /targets", a.handleListTargets)
	mux.HandleFunc("PUT /targets/{name}", a.handlePutTarget)
	mux.HandleFunc("DELETE /targets/{name}", a.handleDeleteTarget)
}

func (a *slogAdapter) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	writeSlogJSON(w, http.StatusOK, map[string]any{
		"backoff":                          a.backoff.String(),
		"backoff_max":                      a.backoffMax.String(),
		"give_up_after":                    a.giveUp.String(),
		"dead_after_consecutive_failures":  a.deadAfter,
		"targets":                          copySlogTargets(a.targets),
	})
}

func (a *slogAdapter) handleListTargets(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	targets := copySlogTargets(a.targets)
	a.mu.Unlock()
	writeSlogJSON(w, http.StatusOK, targets)
}

func (a *slogAdapter) handlePutTarget(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.PathValue("name"))
	if name == "" {
		writeSlogError(w, http.StatusBadRequest, "target name is required")
		return
	}
	var body slogTargetConfig
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeSlogError(w, http.StatusBadRequest, "invalid json")
		return
	}
	a.mu.Lock()
	next := copySlogTargets(a.targets)
	a.mu.Unlock()
	next[name] = body
	normalized, err := a.saveAndReload(r.Context(), slogRuntimeConfig{Targets: next})
	if err != nil {
		writeSlogError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeSlogJSON(w, http.StatusOK, normalized.Targets[name])
}

func (a *slogAdapter) handleDeleteTarget(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	a.mu.Lock()
	_, ok := a.targets[name]
	next := copySlogTargets(a.targets)
	a.mu.Unlock()
	if !ok {
		writeSlogError(w, http.StatusNotFound, "target not found")
		return
	}
	delete(next, name)
	if _, err := a.saveAndReload(r.Context(), slogRuntimeConfig{Targets: next}); err != nil {
		writeSlogError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *slogAdapter) saveAndReload(ctx context.Context, cfg slogRuntimeConfig) (slogRuntimeConfig, error) {
	raw, err := json.Marshal(cfg)
	if err != nil {
		return slogRuntimeConfig{}, err
	}
	normalized, err := a.ValidateConfig(raw)
	if err != nil {
		return slogRuntimeConfig{}, err
	}
	parsed, err := parseSlogRuntimeConfig(normalized)
	if err != nil {
		return slogRuntimeConfig{}, err
	}
	a.mu.Lock()
	store := a.store
	publisher := a.targetPublisher
	a.mu.Unlock()
	if store == nil {
		return slogRuntimeConfig{}, fmt.Errorf("store is required")
	}
	if err := store.SaveEffluentAdapterConfig(storage.AdapterConfig{
		Name: slogAdapterName, Settings: string(normalized), BlobVersion: slogConfigVersion,
	}); err != nil {
		return slogRuntimeConfig{}, err
	}
	a.mu.Lock()
	a.targets = parsed.Targets
	a.mu.Unlock()
	names := make([]string, 0, len(parsed.Targets))
	for name := range parsed.Targets {
		names = append(names, name)
	}
	if publisher != nil {
		if err := publisher.PublishTargets(ctx, names); err != nil {
			return slogRuntimeConfig{}, err
		}
	} else if err := store.PublishTargets(ctx, slogAdapterName, names); err != nil {
		return slogRuntimeConfig{}, err
	}
	return parsed, nil
}

func copySlogTargets(in map[string]slogTargetConfig) map[string]slogTargetConfig {
	out := make(map[string]slogTargetConfig, len(in))
	for name, target := range in {
		out[name] = target
	}
	return out
}

func writeSlogJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeSlogError(w http.ResponseWriter, status int, message string) {
	writeSlogJSON(w, status, map[string]string{"error": message})
}
