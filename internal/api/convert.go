package api

import (
	"time"

	"github.com/nigel-42/klaxoff/internal/storage"
)

type topicJSON struct {
	Topic  string      `json:"topic"`
	Routes []routeJSON `json:"routes"`
}

type routeJSON struct {
	Topic    string      `json:"topic,omitempty"`
	Severity string      `json:"severity"`
	OneTime  bool        `json:"one_time"`
	Levels   []levelJSON `json:"levels"`
}

type levelJSON struct {
	Level             int          `json:"level"`
	DurationSeconds   *int         `json:"duration_seconds"`
	SkipCrossTopic    bool         `json:"skip_cross_topic"`
	AckTimeoutSeconds int          `json:"ack_timeout_seconds"`
	AckSources        []string     `json:"ack_sources"`
	Targets           []targetJSON `json:"targets"`
}

type targetJSON struct {
	Adapter                    string     `json:"adapter"`
	Target                     string     `json:"target"`
	RepeatSeconds              *int       `json:"repeat_seconds"`
	ResolutionNotice           bool       `json:"resolution_notice"`
	ConsolidationQuantity      *int       `json:"consolidation_quantity"`
	ConsolidationPeriodSeconds *int       `json:"consolidation_period_seconds"`
	Mutes                      []muteJSON `json:"mutes"`
}

type muteJSON struct {
	Days      []string `json:"days,omitempty"`
	StartTime string   `json:"start,omitempty"`
	EndTime   string   `json:"end,omitempty"`
	Date      string   `json:"date,omitempty"`
	FromAt    string   `json:"from,omitempty"`
	UntilAt   string   `json:"until,omitempty"`
}

func topicToJSON(cfg storage.TopicConfig) topicJSON {
	out := topicJSON{Topic: cfg.Topic, Routes: make([]routeJSON, 0, len(cfg.Routes))}
	for _, rule := range cfg.Routes {
		out.Routes = append(out.Routes, routeToJSON(rule))
	}
	return out
}

func topicFromJSON(in topicJSON) storage.TopicConfig {
	cfg := storage.TopicConfig{Topic: in.Topic, Routes: make([]storage.RoutingRule, 0, len(in.Routes))}
	for _, rule := range in.Routes {
		cfg.Routes = append(cfg.Routes, routeFromJSON(in.Topic, rule))
	}
	return cfg
}

func routeToJSON(rule storage.RoutingRule) routeJSON {
	out := routeJSON{
		Topic:    rule.Topic,
		Severity: rule.Severity,
		OneTime:  rule.OneTime,
		Levels:   make([]levelJSON, 0, len(rule.Levels)),
	}
	for _, level := range rule.Levels {
		item := levelJSON{
			Level:             level.Level,
			DurationSeconds:   level.DurationSeconds,
			SkipCrossTopic:    level.SkipCrossTopic,
			AckTimeoutSeconds: level.AckTimeoutSeconds,
			AckSources:        append([]string(nil), level.AckSources...),
			Targets:           make([]targetJSON, 0, len(level.Targets)),
		}
		if item.AckSources == nil {
			item.AckSources = []string{}
		}
		for _, target := range level.Targets {
			tj := targetJSON{
				Adapter:                    target.Adapter,
				Target:                     target.Target,
				RepeatSeconds:              target.RepeatSeconds,
				ResolutionNotice:           target.ResolutionNotice,
				ConsolidationQuantity:      target.ConsolidationQuantity,
				ConsolidationPeriodSeconds: target.ConsolidationPeriodSeconds,
				Mutes:                      make([]muteJSON, 0, len(target.Mutes)),
			}
			for _, mute := range target.Mutes {
				tj.Mutes = append(tj.Mutes, muteJSON{
					Days: mute.Days, StartTime: mute.StartTime, EndTime: mute.EndTime,
					Date: mute.Date, FromAt: mute.FromAt, UntilAt: mute.UntilAt,
				})
			}
			item.Targets = append(item.Targets, tj)
		}
		out.Levels = append(out.Levels, item)
	}
	return out
}

func routeFromJSON(topic string, in routeJSON) storage.RoutingRule {
	rule := storage.RoutingRule{
		Topic:    topic,
		Severity: in.Severity,
		OneTime:  in.OneTime,
		Levels:   make([]storage.EscalationLevel, 0, len(in.Levels)),
	}
	for _, level := range in.Levels {
		item := storage.EscalationLevel{
			Level:             level.Level,
			DurationSeconds:   level.DurationSeconds,
			SkipCrossTopic:    level.SkipCrossTopic,
			AckTimeoutSeconds: level.AckTimeoutSeconds,
			AckSources:        append([]string(nil), level.AckSources...),
			Targets:           make([]storage.LevelTarget, 0, len(level.Targets)),
		}
		for _, target := range level.Targets {
			lt := storage.LevelTarget{
				Adapter:                    target.Adapter,
				Target:                     target.Target,
				RepeatSeconds:              target.RepeatSeconds,
				ResolutionNotice:           target.ResolutionNotice,
				ConsolidationQuantity:      target.ConsolidationQuantity,
				ConsolidationPeriodSeconds: target.ConsolidationPeriodSeconds,
				Mutes:                      make([]storage.MuteRule, 0, len(target.Mutes)),
			}
			for i, mute := range target.Mutes {
				lt.Mutes = append(lt.Mutes, storage.MuteRule{
					Position: i, Days: mute.Days, StartTime: mute.StartTime, EndTime: mute.EndTime,
					Date: mute.Date, FromAt: mute.FromAt, UntilAt: mute.UntilAt,
				})
			}
			item.Targets = append(item.Targets, lt)
		}
		rule.Levels = append(rule.Levels, item)
	}
	return rule
}

func formatAPITime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

func scheduledJSON(msgs []storage.ScheduledMessage) []map[string]any {
	out := make([]map[string]any, 0, len(msgs))
	for _, msg := range msgs {
		out = append(out, map[string]any{
			"id":                 msg.ID,
			"case_id":            msg.CaseID,
			"due_at":             formatAPITime(msg.DueAt),
			"resolution_notice":  msg.ResolutionNotice,
			"adapter":            msg.Adapter,
			"target":             msg.Target,
			"notice_id":          msg.NoticeID,
			"source":             msg.Source,
			"subject":            msg.Subject,
			"topic":              msg.Topic,
			"severity":           msg.Severity,
			"time":               formatAPITime(msg.Time),
			"received_at":        formatAPITime(msg.ReceivedAt),
			"title":              msg.Title,
			"body":               msg.Body,
			"kind":               msg.Kind,
		})
	}
	return out
}

func heldJSON(msgs []storage.HeldMessage) []map[string]any {
	out := make([]map[string]any, 0, len(msgs))
	for _, msg := range msgs {
		out = append(out, map[string]any{
			"id":                msg.ID,
			"case_id":           msg.CaseID,
			"adapter":           msg.Adapter,
			"target":            msg.Target,
			"window_ends_at":    formatAPITime(msg.WindowEndsAt),
			"held_at":           formatAPITime(msg.HeldAt),
			"resolution_notice": msg.ResolutionNotice,
			"notice_id":         msg.NoticeID,
			"source":            msg.Source,
			"subject":           msg.Subject,
			"topic":             msg.Topic,
			"severity":          msg.Severity,
			"title":             msg.Title,
			"body":              msg.Body,
			"kind":              msg.Kind,
		})
	}
	return out
}

func outboxJSON(entries []storage.OutboxEntry) []map[string]any {
	out := make([]map[string]any, 0, len(entries))
	for _, entry := range entries {
		out = append(out, map[string]any{
			"id":                entry.ID,
			"case_id":           entry.CaseID,
			"next_attempt_at":   formatAPITime(entry.NextAttemptAt),
			"resolution_notice": entry.ResolutionNotice,
			"adapter":           entry.Adapter,
			"target":            entry.Target,
			"first_attempt_at":  formatAPITime(entry.FirstAttemptAt),
			"attempt_count":     entry.AttemptCount,
			"notice_id":         entry.NoticeID,
			"source":            entry.Source,
			"subject":           entry.Subject,
			"topic":             entry.Topic,
			"severity":          entry.Severity,
			"title":             entry.Title,
			"body":              entry.Body,
			"kind":              entry.Kind,
		})
	}
	return out
}

func inputLogJSON(entries []storage.InputLogEntry) []map[string]any {
	out := make([]map[string]any, 0, len(entries))
	for _, entry := range entries {
		out = append(out, map[string]any{
			"id":          entry.ID,
			"received_at": formatAPITime(entry.ReceivedAt),
			"payload":     entry.Payload,
		})
	}
	return out
}

func outputLogJSON(entries []storage.OutputLogEntry) []map[string]any {
	out := make([]map[string]any, 0, len(entries))
	for _, entry := range entries {
		out = append(out, map[string]any{
			"id":               entry.ID,
			"recorded_at":      formatAPITime(entry.RecordedAt),
			"case_id":          entry.CaseID,
			"target":           entry.Target,
			"escalation_level": entry.EscalationLevel,
			"result":           entry.Result,
			"receipt":          entry.Receipt,
		})
	}
	return out
}
