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
func (h *Handler) resolutionNotices(write *storage.IncomingNoticeWrite, open storage.Case, dueAt time.Time) error {
	notices, held, err := h.buildResolutionNotices(open, dueAt)
	if err != nil {
		return err
	}
	write.ResolutionNotices = append(write.ResolutionNotices, notices...)
	write.Held = append(write.Held, held...)
	return nil
}

func (h *Handler) buildResolutionNotices(open storage.Case, dueAt time.Time) ([]storage.ScheduledMessage, []storage.HeldMessage, error) {
	rule, err := h.Store.GetRoutingRule(open.Topic, open.Severity)
	if err != nil {
		return nil, nil, Temporary(err)
	}
	if rule == nil {
		return nil, nil, nil
	}
	var level *storage.EscalationLevel
	for i := range rule.Levels {
		if rule.Levels[i].Level == open.EscalationLevel {
			level = &rule.Levels[i]
			break
		}
	}
	if level == nil {
		return nil, nil, nil
	}
	var out []storage.ScheduledMessage
	var heldOut []storage.HeldMessage
	for _, target := range level.Targets {
		if !target.ResolutionNotice {
			continue
		}
		dead, err := h.targetIsDead(target.Adapter, target.Target)
		if err != nil {
			return nil, nil, err
		}
		if dead {
			continue
		}
		muted, err := h.targetMuted(target, dueAt)
		if err != nil {
			return nil, nil, err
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
			return nil, nil, Temporary(err)
		}
		msg := storage.ScheduledMessage{
			DueAt:            dueAt,
			Payload:          string(payload),
			ResolutionNotice: true,
			Adapter:          target.Adapter,
			Target:           target.Target,
		}
		published, err := h.Store.GetTarget(target.Adapter, target.Target)
		if err != nil {
			return nil, nil, Temporary(err)
		}
		kept, held, err := h.applyConsolidation(msg, consolidationRule(*level, target, published), dueAt)
		if err != nil {
			return nil, nil, err
		}
		if held != nil {
			held.ResolutionNotice = true
			held.CaseID = nil
			heldOut = append(heldOut, *held)
			continue
		}
		out = append(out, kept)
	}
	return out, heldOut, nil
}
