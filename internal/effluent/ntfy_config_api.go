package effluent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/nigel-42/klaxoff/internal/storage"
)

func (a *ntfyAdapter) RegisterConfigRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /config", a.handleGetConfig)
	mux.HandleFunc("GET /targets", a.handleListTargets)
	mux.HandleFunc("PUT /targets/{name}", a.handlePutTarget)
	mux.HandleFunc("DELETE /targets/{name}", a.handleDeleteTarget)
}

func (a *ntfyAdapter) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	targets := redactNtfyTargets(a.targets)
	body := map[string]any{
		"backoff":                         a.backoff.String(),
		"backoff_max":                     a.backoffMax.String(),
		"give_up_after":                   a.giveUp.String(),
		"dead_after_consecutive_failures": a.deadAfter,
		"targets":                         targets,
	}
	a.mu.Unlock()
	writeNtfyJSON(w, http.StatusOK, body)
}

func (a *ntfyAdapter) handleListTargets(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	targets := redactNtfyTargets(a.targets)
	a.mu.Unlock()
	writeNtfyJSON(w, http.StatusOK, targets)
}

func (a *ntfyAdapter) handlePutTarget(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.PathValue("name"))
	if name == "" {
		writeNtfyError(w, http.StatusBadRequest, "target name is required")
		return
	}
	var raw json.RawMessage
	if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
		writeNtfyError(w, http.StatusBadRequest, "invalid json")
		return
	}
	a.mu.Lock()
	stored, _ := json.Marshal(a.targets[name])
	next := copyNtfyTargets(a.targets)
	a.mu.Unlock()
	merged, err := MergeSecretFields(stored, raw, a.SecretTargetFields())
	if err != nil {
		writeNtfyError(w, http.StatusBadRequest, err.Error())
		return
	}
	var body ntfyTargetConfig
	if err := json.Unmarshal(merged, &body); err != nil {
		writeNtfyError(w, http.StatusBadRequest, "invalid json")
		return
	}
	next[name] = body
	normalized, err := a.saveAndReload(r.Context(), ntfyRuntimeConfig{Targets: next})
	if err != nil {
		writeNtfyError(w, http.StatusBadRequest, err.Error())
		return
	}
	redacted, err := redactNtfyTarget(normalized.Targets[name])
	if err != nil {
		writeNtfyError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeNtfyJSON(w, http.StatusOK, redacted)
}

func (a *ntfyAdapter) handleDeleteTarget(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	a.mu.Lock()
	_, ok := a.targets[name]
	next := copyNtfyTargets(a.targets)
	a.mu.Unlock()
	if !ok {
		writeNtfyError(w, http.StatusNotFound, "target not found")
		return
	}
	delete(next, name)
	if _, err := a.saveAndReload(r.Context(), ntfyRuntimeConfig{Targets: next}); err != nil {
		writeNtfyError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *ntfyAdapter) saveAndReload(ctx context.Context, cfg ntfyRuntimeConfig) (ntfyRuntimeConfig, error) {
	raw, err := json.Marshal(cfg)
	if err != nil {
		return ntfyRuntimeConfig{}, err
	}
	normalized, err := a.ValidateConfig(raw)
	if err != nil {
		return ntfyRuntimeConfig{}, err
	}
	parsed, err := parseNtfyRuntimeConfig(normalized)
	if err != nil {
		return ntfyRuntimeConfig{}, err
	}
	a.mu.Lock()
	store := a.store
	publisher := a.targetPublisher
	a.mu.Unlock()
	if store == nil {
		return ntfyRuntimeConfig{}, fmt.Errorf("store is required")
	}
	if err := store.SaveEffluentAdapterConfig(storage.AdapterConfig{
		Name: ntfyAdapterName, Settings: string(normalized), BlobVersion: ntfyConfigVersion,
	}); err != nil {
		return ntfyRuntimeConfig{}, err
	}
	a.mu.Lock()
	a.targets = parsed.Targets
	a.mu.Unlock()
	names := ntfyTargetNames(parsed.Targets)
	if publisher != nil {
		if err := publisher.PublishTargets(ctx, names); err != nil {
			return ntfyRuntimeConfig{}, err
		}
	} else if err := store.PublishTargets(ctx, ntfyAdapterName, names); err != nil {
		return ntfyRuntimeConfig{}, err
	}
	return parsed, nil
}

func copyNtfyTargets(in map[string]ntfyTargetConfig) map[string]ntfyTargetConfig {
	out := make(map[string]ntfyTargetConfig, len(in))
	for name, target := range in {
		out[name] = target
	}
	return out
}

func redactNtfyTargets(in map[string]ntfyTargetConfig) map[string]any {
	out := make(map[string]any, len(in))
	for name, target := range in {
		redacted, err := redactNtfyTarget(target)
		if err != nil {
			out[name] = target
			continue
		}
		out[name] = redacted
	}
	return out
}

func redactNtfyTarget(target ntfyTargetConfig) (map[string]any, error) {
	raw, err := json.Marshal(target)
	if err != nil {
		return nil, err
	}
	redacted, err := RedactSecretFields(raw, []string{"access_token"})
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(redacted, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func writeNtfyJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeNtfyError(w http.ResponseWriter, status int, message string) {
	writeNtfyJSON(w, status, map[string]string{"error": message})
}
