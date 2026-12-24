package core

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/nigel-42/klaxoff/internal/storage"
)

type userActionLog struct {
	Type    string `json:"type"`
	Kind    string `json:"kind"`
	CaseID  int64  `json:"case_id"`
	Adapter string `json:"adapter"`
	Target  string `json:"target"`
	Actor   string `json:"actor,omitempty"`
}

// SubmitAction authenticates a user ack or resolve by action token.
func (h *Handler) SubmitAction(ctx context.Context, action UserAction) error {
	if err := ctx.Err(); err != nil {
		return Temporary(err)
	}
	kind := strings.TrimSpace(action.Kind)
	if kind != ActionKindAck && kind != ActionKindResolve {
		return Invalid("action kind must be ack or resolve")
	}
	if strings.TrimSpace(action.Token) == "" {
		return ErrInvalidActionToken
	}

	now := h.now()
	token, err := h.Store.LookupActionToken(action.Token, now)
	if err != nil {
		return Temporary(err)
	}
	if token == nil || token.ActionKind != kind {
		return ErrInvalidActionToken
	}

	open, err := h.caseByID(token.CaseID)
	if err != nil {
		return err
	}
	if open == nil {
		return ErrCaseAlreadyClosed
	}

	logType := TypeAck
	if kind == ActionKindResolve {
		logType = TypeUserResolve
	}
	payload, err := json.Marshal(userActionLog{
		Type:    logType,
		Kind:    kind,
		CaseID:  open.ID,
		Adapter: token.Adapter,
		Target:  token.Target,
		Actor:   strings.TrimSpace(action.Actor),
	})
	if err != nil {
		return Temporary(err)
	}

	write := storage.IncomingNoticeWrite{
		Log: storage.InputLogEntry{ReceivedAt: now, Payload: string(payload)},
	}
	if kind == ActionKindAck {
		if err := h.Store.SaveIncomingNotice(write); err != nil {
			return Temporary(err)
		}
		if err := h.Store.SaveCaseAck(storage.CaseAck{
			CaseID:  open.ID,
			Adapter: token.Adapter,
			Target:  token.Target,
			AckedAt: now,
		}); err != nil {
			return Temporary(err)
		}
		if err := h.dropHeldForAckedTarget(token.Adapter, token.Target); err != nil {
			return err
		}
		h.NotifyDueWork()
		return nil
	}

	if err := h.closeCase(&write, *open, now, open.Source, open.Subject); err != nil {
		return err
	}
	if err := h.Store.SaveIncomingNotice(write); err != nil {
		return Temporary(err)
	}
	h.NotifyDueWork()
	return nil
}
