package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/nigel-42/klaxoff/internal/configsvc"
	"github.com/nigel-42/klaxoff/internal/kind"
	"github.com/nigel-42/klaxoff/internal/storage"
)

func (s *Server) registerKindRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /core/kinds", s.handleListKinds)
	mux.HandleFunc("GET /core/kinds/{kind}", s.handleGetKind)
	mux.HandleFunc("GET /core/kinds/{kind}/settings", s.handleGetKindSettings)
	mux.HandleFunc("PUT /core/kinds/{kind}/settings", s.handlePutKindSettings)
	mux.HandleFunc("POST /core/kinds/{kind}/actions/{name}", s.handleKindAction)
	mux.HandleFunc("GET /core/targets", s.handleListKindRows(storage.RowTableTargets))
	mux.HandleFunc("POST /core/targets", s.handleCreateKindRow(storage.RowTableTargets))
	mux.HandleFunc("GET /core/targets/{id}", s.handleGetKindRow(storage.RowTableTargets))
	mux.HandleFunc("PUT /core/targets/{id}", s.handlePutKindRow(storage.RowTableTargets))
	mux.HandleFunc("DELETE /core/targets/{id}", s.handleDeleteKindRow(storage.RowTableTargets))
	mux.HandleFunc("POST /core/targets/{id}/actions/{name}", s.handleRowAction(storage.RowTableTargets))
	mux.HandleFunc("GET /core/sources", s.handleListKindRows(storage.RowTableSources))
	mux.HandleFunc("POST /core/sources", s.handleCreateKindRow(storage.RowTableSources))
	mux.HandleFunc("GET /core/sources/{id}", s.handleGetKindRow(storage.RowTableSources))
	mux.HandleFunc("PUT /core/sources/{id}", s.handlePutKindRow(storage.RowTableSources))
	mux.HandleFunc("DELETE /core/sources/{id}", s.handleDeleteKindRow(storage.RowTableSources))
	mux.HandleFunc("POST /core/sources/{id}/actions/{name}", s.handleRowAction(storage.RowTableSources))
	mux.HandleFunc("GET /core/ack-sources", s.handleListKindRows(storage.RowTableAckSources))
	mux.HandleFunc("POST /core/ack-sources", s.handleCreateKindRow(storage.RowTableAckSources))
	mux.HandleFunc("GET /core/ack-sources/{id}", s.handleGetKindRow(storage.RowTableAckSources))
	mux.HandleFunc("PUT /core/ack-sources/{id}", s.handlePutKindRow(storage.RowTableAckSources))
	mux.HandleFunc("DELETE /core/ack-sources/{id}", s.handleDeleteKindRow(storage.RowTableAckSources))
	mux.HandleFunc("POST /core/ack-sources/{id}/actions/{name}", s.handleRowAction(storage.RowTableAckSources))
}

func (s *Server) handleListKinds(w http.ResponseWriter, r *http.Request) {
	out := make([]map[string]any, 0)
	for _, k := range kind.All() {
		item, err := s.kindJSON(k)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		out = append(out, item)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleGetKind(w http.ResponseWriter, r *http.Request) {
	k, ok := kind.Lookup(r.PathValue("kind"))
	if !ok {
		writeError(w, http.StatusNotFound, "kind not found")
		return
	}
	item, err := s.kindJSON(k)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) kindJSON(k kind.Kind) (map[string]any, error) {
	settingsSchema, err := kind.SchemaOf(k.Settings(), k.DescribeSettings())
	if err != nil {
		return nil, err
	}
	rows := map[string]any{}
	for _, rowType := range k.RowTypes() {
		schema, err := kind.SchemaOf(k.Row(rowType), k.DescribeRow(rowType))
		if err != nil {
			return nil, err
		}
		rows[rowType] = schema
	}
	status := map[string]any{"state": "idle", "last_error": ""}
	if s.reconciler != nil {
		status = s.reconciler.Status(k.Name())
	}
	actions := append([]kind.Action{{Name: "restart", Label: "Restart", Help: "Restart this kind", Scope: kind.ScopeKind}}, k.Actions()...)
	return map[string]any{
		"name":            k.Name(),
		"label":           k.Label(),
		"description":     k.Description(),
		"directions":      k.Directions(),
		"row_types":       k.RowTypes(),
		"settings_schema": settingsSchema,
		"row_schemas":     rows,
		"actions":         actions,
		"status":          status,
	}, nil
}

func (s *Server) handleGetKindSettings(w http.ResponseWriter, r *http.Request) {
	kindName := r.PathValue("kind")
	k, ok := kind.Lookup(kindName)
	if !ok {
		writeError(w, http.StatusNotFound, "kind not found")
		return
	}
	stored, err := s.store.GetKindSettings(kindName)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	settings := map[string]any{}
	secrets := map[string]any{}
	if stored != nil {
		settings, _ = storage.DecodeJSONMap(stored.Settings)
		secrets, _ = storage.DecodeJSONMap(stored.Secrets)
	}
	schema, err := kind.SchemaOf(k.Settings(), k.DescribeSettings())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"kind":             kindName,
		"settings_version": kind.SettingsVersion,
		"settings":         settings,
		"secrets":          kind.RedactSecrets(schema, secrets),
	})
}

func (s *Server) handlePutKindSettings(w http.ResponseWriter, r *http.Request) {
	if s.configsvc == nil {
		writeError(w, http.StatusServiceUnavailable, "config service unavailable")
		return
	}
	var body struct {
		Settings map[string]any `json:"settings"`
		Secrets  map[string]any `json:"secrets"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if err := s.configsvc.PutKindSettings(r.PathValue("kind"), body.Settings, body.Secrets); err != nil {
		s.writeConfigError(w, err)
		return
	}
	s.handleGetKindSettings(w, r)
}

func (s *Server) handleListKindRows(table string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rows, err := s.store.ListKindRows(table, r.URL.Query().Get("kind"))
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		out := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			item, err := configsvc.PublicRow(table, row)
			if err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			out = append(out, item)
		}
		writeJSON(w, http.StatusOK, out)
	}
}

func (s *Server) handleCreateKindRow(table string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var input configsvc.RowInput
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		created, err := s.configsvc.CreateRow(table, input)
		if err != nil {
			s.writeConfigError(w, err)
			return
		}
		item, err := configsvc.PublicRow(table, *created)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusCreated, item)
	}
}

func (s *Server) handleGetKindRow(table string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid id")
			return
		}
		row, err := s.store.GetKindRow(table, id)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if row == nil {
			writeError(w, http.StatusNotFound, "row not found")
			return
		}
		item, err := configsvc.PublicRow(table, *row)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, item)
	}
}

func (s *Server) handlePutKindRow(table string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid id")
			return
		}
		var input configsvc.RowInput
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		updated, err := s.configsvc.ReplaceRow(table, id, input)
		if err != nil {
			s.writeConfigError(w, err)
			return
		}
		item, err := configsvc.PublicRow(table, *updated)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, item)
	}
}

func (s *Server) handleDeleteKindRow(table string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid id")
			return
		}
		if err := s.configsvc.DeleteRow(table, id); err != nil {
			var inUse *storage.InUseError
			if errors.As(err, &inUse) {
				writeJSON(w, http.StatusConflict, map[string]any{"error": "row is still referenced", "references": inUse.References})
				return
			}
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) handleKindAction(w http.ResponseWriter, r *http.Request) {
	s.runAction(w, r, r.PathValue("kind"), r.PathValue("name"), nil)
}

func (s *Server) handleRowAction(table string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid id")
			return
		}
		row, err := s.store.GetKindRow(table, id)
		if err != nil || row == nil {
			writeError(w, http.StatusNotFound, "row not found")
			return
		}
		krow := kind.Row{ID: row.ID, Kind: row.Kind, Name: row.Name, Enabled: row.Enabled}
		krow.Settings, _ = storage.DecodeJSONMap(row.Settings)
		krow.Secrets, _ = storage.DecodeJSONMap(row.Secrets)
		s.runAction(w, r, row.Kind, r.PathValue("name"), &krow)
	}
}

func (s *Server) runAction(w http.ResponseWriter, r *http.Request, kindName, actionName string, row *kind.Row) {
	input := map[string]any{}
	_ = json.NewDecoder(r.Body).Decode(&input)
	if actionName == "restart" && s.reconciler != nil {
		s.reconciler.Restart(kindName)
		writeJSON(w, http.StatusOK, kind.ActionResult{OK: true, Message: "restarted"})
		return
	}
	k, ok := kind.Lookup(kindName)
	if !ok {
		writeError(w, http.StatusNotFound, "kind not found")
		return
	}
	runner, ok := k.(kind.ActionRunner)
	if !ok {
		writeError(w, http.StatusNotFound, "action not found")
		return
	}
	ctx, cancel := r.Context(), func() {}
	_ = cancel
	result := runner.RunAction(r.Context(), actionName, row, input)
	_ = ctx
	if s.configsvc != nil {
		_ = s.configsvc.Refresh()
	}
	if s.reconciler != nil {
		s.reconciler.Reconcile()
	}
	if s.logger != nil {
		s.logger.Info("kind action", "kind", kindName, "action", actionName, "ok", result.OK, "message", result.Message)
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) writeConfigError(w http.ResponseWriter, err error) {
	var verr *configsvc.ValidationError
	if errors.As(err, &verr) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"errors": verr.Errors})
		return
	}
	writeError(w, http.StatusBadRequest, err.Error())
}
