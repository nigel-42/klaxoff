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
		// A repeat leaves the open case unchanged. Severity raise and lower is #9.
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

	write.OpenCase = &storage.Case{
		Source:    notice.Source,
		Subject:   notice.Subject,
		Severity:  notice.Severity,
		StartedAt: notice.ReceivedAt,
	}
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

func (h *Handler) now() time.Time {
	if h.Now != nil {
		return h.Now().UTC()
	}
	return time.Now().UTC()
}
