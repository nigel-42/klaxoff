package core

import (
	"encoding/json"
	"time"

	"github.com/nigel-42/klaxoff/internal/storage"
)

// targetResolutionFlag is the opt-in stored on a target definition. The flag
// is off when it is missing.
type targetResolutionFlag struct {
	ResolutionNotice bool `json:"resolution_notice"`
}

type resolutionNoticePayload struct {
	ResolutionNotice bool   `json:"resolutionnotice"`
	Source           string `json:"source"`
	Subject          string `json:"subject"`
	Severity         string `json:"severity"`
	EscalationLevel  int    `json:"escalation_level"`
	TargetID         int64  `json:"target_id"`
}

// resolutionNotices queues a resolution notice for each opted-in target on
// the case's current escalation level. Until #11 binds targets to levels,
// every opted-in target is eligible and the current level is recorded.
func (h *Handler) resolutionNotices(open storage.Case, dueAt time.Time) ([]storage.ScheduledMessage, error) {
	targets, err := h.Store.ListTargets()
	if err != nil {
		return nil, Temporary(err)
	}
	var out []storage.ScheduledMessage
	for _, target := range targets {
		if !targetOptsIntoResolution(target) {
			continue
		}
		payload, err := json.Marshal(resolutionNoticePayload{
			ResolutionNotice: true,
			Source:           open.Source,
			Subject:          open.Subject,
			Severity:         open.Severity,
			EscalationLevel:  open.EscalationLevel,
			TargetID:         target.ID,
		})
		if err != nil {
			return nil, Temporary(err)
		}
		out = append(out, storage.ScheduledMessage{
			DueAt:            dueAt,
			Payload:          string(payload),
			ResolutionNotice: true,
		})
	}
	return out, nil
}

func targetOptsIntoResolution(target storage.Target) bool {
	if target.Definition == "" {
		return false
	}
	var flag targetResolutionFlag
	if err := json.Unmarshal([]byte(target.Definition), &flag); err != nil {
		return false
	}
	return flag.ResolutionNotice
}
