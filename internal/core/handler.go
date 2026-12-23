package core

import (
	"context"
	"encoding/json"
	"time"

	"github.com/nigel-42/klaxoff/internal/storage"
)

// Handler is the core sink for notify and resolve notices.
type Handler struct {
	Store storage.Storage
	Now   func() time.Time
}

type oneTimeSetting struct {
	OneTime bool `json:"one_time"`
}

// Submit saves the notice durably, then returns. A nil error means the
// adapter may acknowledge.
func (h *Handler) Submit(ctx context.Context, notice Notice) error {
	if err := ctx.Err(); err != nil {
		return Temporary(err)
	}
	if err := notice.Validate(); err != nil {
		return err
	}
	if notice.ReceivedAt.IsZero() {
		notice.ReceivedAt = h.now()
	}

	payload, err := json.Marshal(notice)
	if err != nil {
		return Temporary(err)
	}

	write := storage.IncomingNoticeWrite{
		Log: storage.InputLogEntry{
			ReceivedAt: notice.ReceivedAt,
			Payload:    string(payload),
		},
	}

	switch notice.Type {
	case TypeNotify:
		if err := h.planNotify(&write, notice, payload); err != nil {
			return err
		}
	case TypeResolve:
		if err := h.planResolve(&write, notice); err != nil {
			return err
		}
	}

	if err := h.Store.SaveIncomingNotice(write); err != nil {
		return Temporary(err)
	}
	return nil
}

func (h *Handler) planNotify(write *storage.IncomingNoticeWrite, notice Notice, payload []byte) error {
	open, err := h.Store.FindOpenCase(notice.Source, notice.Subject)
	if err != nil {
		return Temporary(err)
	}
	if open != nil {
		if !continuesPastSeverityExit(*open, notice) {
			// Unflagged lower-or-equal repeats stop after the input log.
			return nil
		}
		oneTime, err := h.isOneTime(notice.Topic, notice.Severity)
		if err != nil {
			return err
		}
		if oneTime {
			id := open.ID
			write.CloseCase = &id
			write.Scheduled = &storage.ScheduledMessage{
				DueAt:   notice.ReceivedAt,
				Payload: string(payload),
			}
			notices, err := h.resolutionNotices(*open, notice.ReceivedAt)
			if err != nil {
				return err
			}
			write.ResolutionNotices = notices
			return nil
		}

		next := severityAfterRepeat(*open, notice)
		if next != open.Severity {
			place, err := h.placeOnSchedule(notice.Topic, next, open.StartedAt, notice.ReceivedAt)
			if err != nil {
				return err
			}
			updated := *open
			updated.Severity = next
			applyPlacement(&updated, place)
			write.UpdateCase = &updated
			id := open.ID
			write.ClearScheduledForCase = &id
			write.Scheduled = &storage.ScheduledMessage{
				CaseID:  &id,
				DueAt:   notice.ReceivedAt,
				Payload: string(payload),
			}
		}
		return nil
	}

	oneTime, err := h.isOneTime(notice.Topic, notice.Severity)
	if err != nil {
		return err
	}

	due := storage.ScheduledMessage{
		DueAt:   notice.ReceivedAt,
		Payload: string(payload),
	}
	write.Scheduled = &due

	if oneTime {
		return nil
	}

	place, err := h.placeOnSchedule(notice.Topic, notice.Severity, notice.ReceivedAt, notice.ReceivedAt)
	if err != nil {
		return err
	}
	opened := &storage.Case{
		Source:    notice.Source,
		Subject:   notice.Subject,
		Severity:  notice.Severity,
		StartedAt: notice.ReceivedAt,
	}
	applyPlacement(opened, place)
	write.OpenCase = opened
	return nil
}

func (h *Handler) planResolve(write *storage.IncomingNoticeWrite, notice Notice) error {
	open, err := h.Store.FindOpenCase(notice.Source, notice.Subject)
	if err != nil {
		return Temporary(err)
	}
	if open == nil {
		return nil
	}
	id := open.ID
	write.CloseCase = &id
	notices, err := h.resolutionNotices(*open, notice.ReceivedAt)
	if err != nil {
		return err
	}
	write.ResolutionNotices = notices
	return nil
}

// isOneTime reads only the one-time setting for a routing rule. Unconfigured
// topic/severity combinations are cases. The full topic format is #11.
func (h *Handler) isOneTime(topic, severity string) (bool, error) {
	cfg, err := h.Store.GetTopicConfig(topic)
	if err != nil {
		return false, Temporary(err)
	}
	if cfg == nil {
		return false, nil
	}
	raw, ok := cfg.Escalations[severity]
	if !ok || raw == "" {
		return false, nil
	}
	var setting oneTimeSetting
	if err := json.Unmarshal([]byte(raw), &setting); err != nil {
		return false, nil
	}
	return setting.OneTime, nil
}

// continuesPastSeverityExit reports whether an open-case notify should keep
// going after the unflagged lower-or-equal early exit. Notify time is not used.
func continuesPastSeverityExit(open storage.Case, notice Notice) bool {
	if SeverityRank(notice.Severity) > SeverityRank(open.Severity) {
		return true
	}
	return notice.SeverityDecrease
}

// severityAfterRepeat returns the case severity after a repeat that continued
// past the early exit. A higher severity always raises. A flagged notify
// lowers only when its severity is actually lower.
func severityAfterRepeat(open storage.Case, notice Notice) string {
	in := SeverityRank(notice.Severity)
	cur := SeverityRank(open.Severity)
	if in > cur {
		return notice.Severity
	}
	if notice.SeverityDecrease && in < cur {
		return notice.Severity
	}
	return open.Severity
}

func (h *Handler) now() time.Time {
	if h.Now != nil {
		return h.Now().UTC()
	}
	return time.Now().UTC()
}
