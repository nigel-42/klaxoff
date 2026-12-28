package core

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/nigel-42/klaxoff/internal/storage"
)

// AckCase records a manual ack for one target on an open case. It applies the
// same ack effects as a token ack and does not mint or consume action tokens.
func (h *Handler) AckCase(ctx context.Context, caseID int64, adapter, target, actor string) error {
	if err := ctx.Err(); err != nil {
		return Temporary(err)
	}
	adapter = strings.TrimSpace(adapter)
	target = strings.TrimSpace(target)
	if adapter == "" || target == "" {
		return Invalid("adapter and target are required")
	}
	open, err := h.Store.GetCase(caseID)
	if err != nil {
		return Temporary(err)
	}
	if open == nil {
		return ErrNotFound
	}

	now := h.now()
	payload, err := json.Marshal(userActionLog{
		Type:    TypeAck,
		Kind:    ActionKindAck,
		CaseID:  open.ID,
		Adapter: adapter,
		Target:  target,
		Actor:   strings.TrimSpace(actor),
	})
	if err != nil {
		return Temporary(err)
	}
	write := storage.IncomingNoticeWrite{
		Log: storage.InputLogEntry{ReceivedAt: now, Payload: string(payload)},
	}
	if err := h.Store.SaveIncomingNotice(write); err != nil {
		return Temporary(err)
	}
	if err := h.Store.SaveCaseAck(storage.CaseAck{
		CaseID:  open.ID,
		Adapter: adapter,
		Target:  target,
		AckedAt: now,
	}); err != nil {
		return Temporary(err)
	}
	if err := h.dropHeldForAckedTarget(adapter, target); err != nil {
		return err
	}
	h.NotifyDueWork()
	return nil
}

// ResolveCase records a manual user resolve and closes the open case through
// the shared closeCase path.
func (h *Handler) ResolveCase(ctx context.Context, caseID int64, actor string) error {
	if err := ctx.Err(); err != nil {
		return Temporary(err)
	}
	open, err := h.Store.GetCase(caseID)
	if err != nil {
		return Temporary(err)
	}
	if open == nil {
		return ErrNotFound
	}

	now := h.now()
	payload, err := json.Marshal(userActionLog{
		Type:   TypeUserResolve,
		Kind:   ActionKindResolve,
		CaseID: open.ID,
		Actor:  strings.TrimSpace(actor),
	})
	if err != nil {
		return Temporary(err)
	}
	write := storage.IncomingNoticeWrite{
		Log: storage.InputLogEntry{ReceivedAt: now, Payload: string(payload)},
	}
	if err := h.closeCase(&write, *open, now, open.Source, open.Subject); err != nil {
		return err
	}
	if write.CloseCase == nil {
		return ErrCaseAlreadyClosed
	}
	if err := h.Store.SaveIncomingNotice(write); err != nil {
		return Temporary(err)
	}
	h.NotifyDueWork()
	return nil
}
