package core

import (
	"encoding/json"
	"time"

	"github.com/nigel-42/klaxoff/internal/storage"
)

type resolutionNoticePayload struct {
	ResolutionNotice bool   `json:"resolutionnotice"`
	Source           string `json:"source"`
	Subject          string `json:"subject"`
	Severity         string `json:"severity"`
	EscalationLevel  int    `json:"escalation_level"`
	Adapter          string `json:"adapter"`
	Target           string `json:"target"`
}

// resolutionNotices queues a resolution notice for each opted-in target on
// the case's current escalation level.
func (h *Handler) resolutionNotices(open storage.Case, dueAt time.Time) ([]storage.ScheduledMessage, error) {
	rule, err := h.Store.GetRoutingRule(open.Topic, open.Severity)
	if err != nil {
		return nil, Temporary(err)
	}
	if rule == nil {
		return nil, nil
	}
	var level *storage.EscalationLevel
	for i := range rule.Levels {
		if rule.Levels[i].Level == open.EscalationLevel {
			level = &rule.Levels[i]
			break
		}
	}
	if level == nil {
		return nil, nil
	}
	var out []storage.ScheduledMessage
	for _, target := range level.Targets {
		if !target.ResolutionNotice {
			continue
		}
		muted, err := h.targetMuted(target, dueAt)
		if err != nil {
			return nil, err
		}
		if muted {
			continue
		}
		payload, err := json.Marshal(resolutionNoticePayload{
			ResolutionNotice: true,
			Source:           open.Source,
			Subject:          open.Subject,
			Severity:         open.Severity,
			EscalationLevel:  open.EscalationLevel,
			Adapter:          target.Adapter,
			Target:           target.Target,
		})
		if err != nil {
			return nil, Temporary(err)
		}
		out = append(out, storage.ScheduledMessage{
			DueAt:            dueAt,
			Payload:          string(payload),
			ResolutionNotice: true,
			Adapter:          target.Adapter,
			Target:           target.Target,
		})
	}
	return out, nil
}
