package api

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/nigel-42/klaxoff/internal/core"
	"github.com/nigel-42/klaxoff/internal/storage"
	"github.com/nigel-42/klaxoff/internal/supervise"
)

func (s *Server) registerCoreRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /core/health", s.handleHealth)
	mux.HandleFunc("GET /core/version", s.handleVersion)
	mux.HandleFunc("GET /core/settings", s.handleGetSettings)
	mux.HandleFunc("PATCH /core/settings", s.handlePatchSettings)
	mux.HandleFunc("GET /core/config", s.handleGetConfig)
	mux.HandleFunc("GET /core/topics", s.handleListTopics)
	mux.HandleFunc("GET /core/topics/{topic}", s.handleGetTopic)
	mux.HandleFunc("PUT /core/topics/{topic}", s.handlePutTopic)
	mux.HandleFunc("DELETE /core/topics/{topic}", s.handleDeleteTopic)
	mux.HandleFunc("GET /core/topics/{topic}/routes/{severity}", s.handleGetRoute)
	mux.HandleFunc("PUT /core/topics/{topic}/routes/{severity}", s.handlePutRoute)
	mux.HandleFunc("DELETE /core/topics/{topic}/routes/{severity}", s.handleDeleteRoute)
	mux.HandleFunc("GET /core/targets", s.handleListTargets)
	mux.HandleFunc("PUT /core/targets/{adapter}/{target}/consolidation", s.handlePutTargetConsolidation)
	mux.HandleFunc("POST /core/targets/{adapter}/{target}/restart", s.handleRestartTarget)
	mux.HandleFunc("GET /core/sources", s.handleListSources)
	mux.HandleFunc("GET /core/ack-sources", s.handleListAckSources)
	mux.HandleFunc("GET /core/adapters", s.handleListAdapters)
	mux.HandleFunc("POST /core/adapters/{direction}/{name}/restart", s.handleRestartAdapter)
	mux.HandleFunc("GET /core/cases", s.handleListCases)
	mux.HandleFunc("GET /core/cases/{id}", s.handleGetCase)
	mux.HandleFunc("POST /core/cases/{id}/ack", s.handleAckCase)
	mux.HandleFunc("POST /core/cases/{id}/resolve", s.handleResolveCase)
	mux.HandleFunc("GET /core/scheduled", s.handleListScheduled)
	mux.HandleFunc("GET /core/held", s.handleListHeld)
	mux.HandleFunc("GET /core/outbox", s.handleListOutbox)
	mux.HandleFunc("GET /core/logs/input", s.handleInputLogs)
	mux.HandleFunc("GET /core/logs/output", s.handleOutputLogs)
	mux.HandleFunc("POST /core/logs/prune", s.handlePruneLogs)
}

type settingsJSON struct {
	Timezone                       string  `json:"timezone"`
	MessageLogMaxDays              int     `json:"message_log_max_days"`
	MessageLogMaxSize              int64   `json:"message_log_max_size"`
	MessageLogPruneIntervalSeconds int     `json:"message_log_prune_interval_seconds"`
	ActionTokenMaxPerTarget        *int    `json:"action_token_max_per_target"`
	ActionTokenTTL                 *string `json:"action_token_ttl"`
}

type settingsPatchJSON struct {
	Timezone                       *string `json:"timezone"`
	MessageLogMaxDays              *int    `json:"message_log_max_days"`
	MessageLogMaxSize              *int64  `json:"message_log_max_size"`
	MessageLogPruneIntervalSeconds *int    `json:"message_log_prune_interval_seconds"`
	ActionTokenMaxPerTarget        *int    `json:"action_token_max_per_target"`
	ActionTokenTTL                 *string `json:"action_token_ttl"`
}

func settingsToJSON(in core.Settings) settingsJSON {
	return settingsJSON{
		Timezone:                       in.Timezone,
		MessageLogMaxDays:              in.MessageLogMaxDays,
		MessageLogMaxSize:              in.MessageLogMaxSize,
		MessageLogPruneIntervalSeconds: in.MessageLogPruneIntervalSeconds,
		ActionTokenMaxPerTarget:        in.ActionTokenMaxPerTarget,
		ActionTokenTTL:                 in.ActionTokenTTL,
	}
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	got, err := s.handler.GetSettings()
	if err != nil {
		writeMappedError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, settingsToJSON(got))
}

func (s *Server) handlePatchSettings(w http.ResponseWriter, r *http.Request) {
	var body settingsPatchJSON
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	got, err := s.handler.SaveSettings(core.SettingsPatch{
		Timezone:                       body.Timezone,
		MessageLogMaxDays:              body.MessageLogMaxDays,
		MessageLogMaxSize:              body.MessageLogMaxSize,
		MessageLogPruneIntervalSeconds: body.MessageLogPruneIntervalSeconds,
		ActionTokenMaxPerTarget:        body.ActionTokenMaxPerTarget,
		ActionTokenTTL:                 body.ActionTokenTTL,
	})
	if err != nil {
		writeMappedError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, settingsToJSON(got))
}

func (s *Server) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"influent_plugins":                     s.cfg.InfluentPlugins,
		"effluent_plugins":                     s.cfg.EffluentPlugins,
		"database_path":                        s.cfg.DatabasePath,
		"log_level":                            s.cfg.LogLevel,
		"supervision_health_poll_interval":     s.cfg.SupervisionHealthPollInterval.String(),
		"supervision_health_failure_threshold": s.cfg.SupervisionHealthFailureThreshold,
		"supervision_restart_backoff_initial":  s.cfg.SupervisionRestartBackoffInitial.String(),
		"supervision_restart_backoff_max":      s.cfg.SupervisionRestartBackoffMax.String(),
		"supervision_dead_after_failures":      s.cfg.SupervisionDeadAfterFailures,
		"send_concurrency_cap":                 s.cfg.SendConcurrencyCap,
		"api_listen":                           s.cfg.APIListen,
		"api_token_configured":                 s.cfg.APIToken != "",
		"influent_config":                      rawJSONMap(s.cfg.InfluentConfig),
		"effluent_config":                      rawJSONMap(s.cfg.EffluentConfig),
	})
}

func rawJSONMap(in map[string]json.RawMessage) map[string]json.RawMessage {
	if in == nil {
		return map[string]json.RawMessage{}
	}
	return in
}

func (s *Server) handleListTopics(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("full") == "true" {
		names, err := s.store.ListTopics()
		if err != nil {
			writeError(w, http.StatusServiceUnavailable, err.Error())
			return
		}
		out := make([]topicJSON, 0, len(names))
		for _, name := range names {
			cfg, err := s.store.GetTopicConfig(name)
			if err != nil {
				writeError(w, http.StatusServiceUnavailable, err.Error())
				return
			}
			if cfg != nil {
				out = append(out, topicToJSON(*cfg))
			}
		}
		writeJSON(w, http.StatusOK, out)
		return
	}
	names, err := s.store.ListTopics()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, names)
}

func (s *Server) handleGetTopic(w http.ResponseWriter, r *http.Request) {
	topic := r.PathValue("topic")
	cfg, err := s.store.GetTopicConfig(topic)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	if cfg == nil {
		writeError(w, http.StatusNotFound, "topic not found")
		return
	}
	writeJSON(w, http.StatusOK, topicToJSON(*cfg))
}

func (s *Server) handlePutTopic(w http.ResponseWriter, r *http.Request) {
	topic := r.PathValue("topic")
	var body topicJSON
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if body.Topic == "" {
		body.Topic = topic
	}
	if body.Topic != topic {
		writeError(w, http.StatusBadRequest, "path topic must match body topic")
		return
	}
	if err := s.handler.SaveTopicConfig(topicFromJSON(body)); err != nil {
		writeMappedError(w, err)
		return
	}
	cfg, err := s.store.GetTopicConfig(topic)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, topicToJSON(*cfg))
}

func (s *Server) handleDeleteTopic(w http.ResponseWriter, r *http.Request) {
	topic := r.PathValue("topic")
	stored, err := s.store.TopicStored(topic)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	if !stored {
		writeError(w, http.StatusNotFound, "topic not found")
		return
	}
	if err := s.handler.DeleteTopic(topic); err != nil {
		writeMappedError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleGetRoute(w http.ResponseWriter, r *http.Request) {
	rule, err := s.store.GetRoutingRule(r.PathValue("topic"), r.PathValue("severity"))
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	if rule == nil {
		writeError(w, http.StatusNotFound, "route not found")
		return
	}
	writeJSON(w, http.StatusOK, routeToJSON(*rule))
}

func (s *Server) handlePutRoute(w http.ResponseWriter, r *http.Request) {
	topic := r.PathValue("topic")
	severity := r.PathValue("severity")
	var body routeJSON
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if body.Severity == "" {
		body.Severity = severity
	}
	if body.Severity != severity {
		writeError(w, http.StatusBadRequest, "path severity must match body severity")
		return
	}
	if err := s.handler.SaveTopicRoute(topic, severity, routeFromJSON(topic, body)); err != nil {
		writeMappedError(w, err)
		return
	}
	rule, err := s.store.GetRoutingRule(topic, severity)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, routeToJSON(*rule))
}

func (s *Server) handleDeleteRoute(w http.ResponseWriter, r *http.Request) {
	if err := s.handler.DeleteTopicRoute(r.PathValue("topic"), r.PathValue("severity")); err != nil {
		writeMappedError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleListTargets(w http.ResponseWriter, r *http.Request) {
	targets, err := s.store.ListTargets()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	out := make([]map[string]any, 0, len(targets))
	for _, target := range targets {
		out = append(out, map[string]any{
			"adapter":                      target.Adapter,
			"name":                         target.Name,
			"consolidation_quantity":       target.ConsolidationQuantity,
			"consolidation_period_seconds": target.ConsolidationPeriodSeconds,
			"dead":                         target.Dead,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

type consolidationJSON struct {
	ConsolidationQuantity      *int `json:"consolidation_quantity"`
	ConsolidationPeriodSeconds *int `json:"consolidation_period_seconds"`
}

func (s *Server) handlePutTargetConsolidation(w http.ResponseWriter, r *http.Request) {
	var body consolidationJSON
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := s.handler.SaveTargetConsolidation(r.PathValue("adapter"), r.PathValue("target"), body.ConsolidationQuantity, body.ConsolidationPeriodSeconds); err != nil {
		writeMappedError(w, err)
		return
	}
	got, err := s.store.GetTarget(r.PathValue("adapter"), r.PathValue("target"))
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"adapter":                      got.Adapter,
		"name":                         got.Name,
		"consolidation_quantity":       got.ConsolidationQuantity,
		"consolidation_period_seconds": got.ConsolidationPeriodSeconds,
		"dead":                         got.Dead,
	})
}

func (s *Server) handleRestartTarget(w http.ResponseWriter, r *http.Request) {
	adapter := r.PathValue("adapter")
	target := r.PathValue("target")
	got, err := s.store.GetTarget(adapter, target)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	if got == nil {
		writeError(w, http.StatusNotFound, "target not found")
		return
	}
	if err := s.handler.RestartTarget(adapter, target); err != nil {
		writeMappedError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleListSources(w http.ResponseWriter, r *http.Request) {
	sources, err := s.store.ListAllSources()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, sourcesJSON(sources))
}

func sourcesJSON(sources []storage.Source) []map[string]string {
	out := make([]map[string]string, 0, len(sources))
	for _, source := range sources {
		out = append(out, map[string]string{"adapter": source.Adapter, "name": source.Name})
	}
	return out
}

func (s *Server) handleListAckSources(w http.ResponseWriter, r *http.Request) {
	sources, err := s.store.ListAllAckSources()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	out := make([]map[string]string, 0, len(sources))
	for _, source := range sources {
		out = append(out, map[string]string{"adapter": source.Adapter, "name": source.Name})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleListAdapters(w http.ResponseWriter, r *http.Request) {
	if s.supervisor == nil {
		writeJSON(w, http.StatusOK, []any{})
		return
	}
	status := s.supervisor.Status()
	out := make([]map[string]any, 0, len(status))
	for _, item := range status {
		out = append(out, map[string]any{
			"direction": item.Direction,
			"name":      item.Name,
			"dead":      item.Dead,
			"failures":  item.Failures,
			"backoff":   item.Backoff.String(),
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleRestartAdapter(w http.ResponseWriter, r *http.Request) {
	if s.supervisor == nil {
		writeError(w, http.StatusNotFound, "adapter not found")
		return
	}
	direction := r.PathValue("direction")
	name := r.PathValue("name")
	if direction != core.DirectionInfluent && direction != core.DirectionEffluent {
		writeError(w, http.StatusNotFound, "adapter not found")
		return
	}
	if !adapterKnown(s.supervisor.Status(), direction, name) {
		writeError(w, http.StatusNotFound, "adapter not found")
		return
	}
	if err := s.supervisor.RestartAdapter(direction, name); err != nil {
		writeError(w, http.StatusNotFound, "adapter not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func adapterKnown(status []supervise.AdapterStatus, direction, name string) bool {
	for _, item := range status {
		if item.Direction == direction && item.Name == name {
			return true
		}
	}
	return false
}

func (s *Server) handleListCases(w http.ResponseWriter, r *http.Request) {
	topic := r.URL.Query().Get("topic")
	var (
		cases []storage.Case
		err   error
	)
	if topic != "" {
		cases, err = s.store.ListOpenCasesForTopic(topic)
	} else {
		cases, err = s.store.ListOpenCases()
	}
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	out := make([]map[string]any, 0, len(cases))
	for _, open := range cases {
		out = append(out, caseToJSON(open))
	}
	writeJSON(w, http.StatusOK, out)
}

func caseToJSON(open storage.Case) map[string]any {
	return map[string]any{
		"id":                 open.ID,
		"source":             open.Source,
		"subject":            open.Subject,
		"topic":              open.Topic,
		"severity":           open.Severity,
		"escalation_level":   open.EscalationLevel,
		"next_escalation_at": formatAPITime(open.NextEscalationAt),
		"started_at":         formatAPITime(open.StartedAt),
		"notice_id":          open.NoticeID,
		"time":               formatAPITime(open.Time),
		"received_at":        formatAPITime(open.ReceivedAt),
		"title":              open.Title,
		"body":               open.Body,
	}
}

func (s *Server) handleGetCase(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusNotFound, "case not found")
		return
	}
	open, err := s.store.GetCase(id)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	if open == nil {
		writeError(w, http.StatusNotFound, "case not found")
		return
	}
	acks, err := s.store.ListCaseAcks(id)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	scheduled, err := s.store.ListScheduledMessagesForCase(id)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	held, err := s.store.ListHeldMessagesForCase(id)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	body := caseToJSON(*open)
	ackOut := make([]map[string]any, 0, len(acks))
	for _, ack := range acks {
		ackOut = append(ackOut, map[string]any{
			"case_id": ack.CaseID, "adapter": ack.Adapter, "target": ack.Target, "acked_at": formatAPITime(ack.AckedAt),
		})
	}
	body["acks"] = ackOut
	body["scheduled"] = scheduledJSON(scheduled)
	body["held"] = heldJSON(held)
	writeJSON(w, http.StatusOK, body)
}

type ackCaseJSON struct {
	Adapter string `json:"adapter"`
	Target  string `json:"target"`
	Actor   string `json:"actor"`
}

func (s *Server) handleAckCase(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusNotFound, "case not found")
		return
	}
	var body ackCaseJSON
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := s.handler.AckCase(r.Context(), id, body.Adapter, body.Target, body.Actor); err != nil {
		writeMappedError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

type resolveCaseJSON struct {
	Actor string `json:"actor"`
}

func (s *Server) handleResolveCase(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusNotFound, "case not found")
		return
	}
	var body resolveCaseJSON
	if r.Body != nil {
		if err := decodeJSON(w, r, &body); err != nil {
			if r.ContentLength == 0 {
				body = resolveCaseJSON{}
			} else {
				writeError(w, http.StatusBadRequest, "invalid json")
				return
			}
		}
	}
	if err := s.handler.ResolveCase(r.Context(), id, body.Actor); err != nil {
		writeMappedError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleListScheduled(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	var (
		msgs []storage.ScheduledMessage
		err  error
	)
	switch {
	case query.Get("case_id") != "":
		id, parseErr := strconv.ParseInt(query.Get("case_id"), 10, 64)
		if parseErr != nil {
			writeError(w, http.StatusBadRequest, "invalid case_id")
			return
		}
		msgs, err = s.store.ListScheduledMessagesForCase(id)
	case query.Get("target") != "":
		adapter, target, ok := splitTarget(query.Get("target"))
		if !ok {
			writeError(w, http.StatusBadRequest, "target must be adapter/name")
			return
		}
		msgs, err = s.store.ListScheduledMessagesForTarget(adapter, target)
	default:
		msgs, err = s.store.ListScheduledMessages()
	}
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, scheduledJSON(msgs))
}

func (s *Server) handleListHeld(w http.ResponseWriter, r *http.Request) {
	var (
		msgs []storage.HeldMessage
		err  error
	)
	if target := r.URL.Query().Get("target"); target != "" {
		adapter, name, ok := splitTarget(target)
		if !ok {
			writeError(w, http.StatusBadRequest, "target must be adapter/name")
			return
		}
		msgs, err = s.store.ListHeldMessagesForTarget(adapter, name)
	} else {
		msgs, err = s.store.ListHeldMessages()
	}
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, heldJSON(msgs))
}

func (s *Server) handleListOutbox(w http.ResponseWriter, r *http.Request) {
	entries, err := s.store.ListOutboxEntries()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, outboxJSON(entries))
}

func splitTarget(value string) (string, string, bool) {
	adapter, target, ok := strings.Cut(value, "/")
	if !ok || adapter == "" || target == "" {
		return "", "", false
	}
	return adapter, target, true
}

func parseLogQuery(r *http.Request) (afterID int64, limit int, since, until *time.Time, errMsg string) {
	query := r.URL.Query()
	limit = storage.DefaultLogQueryLimit
	if raw := query.Get("after_id"); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < 0 {
			return 0, 0, nil, nil, "invalid after_id"
		}
		afterID = n
	}
	if raw := query.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > storage.MaxLogQueryLimit {
			return 0, 0, nil, nil, "limit must be between 1 and 1000"
		}
		limit = n
	}
	if raw := query.Get("since"); raw != "" {
		t, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return 0, 0, nil, nil, "since must be RFC3339"
		}
		since = &t
	}
	if raw := query.Get("until"); raw != "" {
		t, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return 0, 0, nil, nil, "until must be RFC3339"
		}
		until = &t
	}
	return afterID, limit, since, until, ""
}

func (s *Server) handleInputLogs(w http.ResponseWriter, r *http.Request) {
	afterID, limit, since, until, errMsg := parseLogQuery(r)
	if errMsg != "" {
		writeError(w, http.StatusBadRequest, errMsg)
		return
	}
	entries, err := s.store.QueryInputLog(storage.InputLogQuery{AfterID: afterID, Limit: limit, Since: since, Until: until})
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, inputLogJSON(entries))
}

func (s *Server) handleOutputLogs(w http.ResponseWriter, r *http.Request) {
	afterID, limit, since, until, errMsg := parseLogQuery(r)
	if errMsg != "" {
		writeError(w, http.StatusBadRequest, errMsg)
		return
	}
	query := storage.OutputLogQuery{AfterID: afterID, Limit: limit, Since: since, Until: until, Target: r.URL.Query().Get("target"), Result: r.URL.Query().Get("result")}
	if raw := r.URL.Query().Get("case_id"); raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid case_id")
			return
		}
		query.CaseID = &id
	}
	entries, err := s.store.QueryOutputLog(query)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, outputLogJSON(entries))
}

func (s *Server) handlePruneLogs(w http.ResponseWriter, r *http.Request) {
	result := s.handler.PruneLogsNow(r.Context())
	writeJSON(w, http.StatusOK, result)
}
