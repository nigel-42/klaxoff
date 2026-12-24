package core

import (
	"time"

	"github.com/nigel-42/klaxoff/internal/storage"
)

func (h *Handler) targetAcked(caseID int64, adapter, target string, timeoutSeconds int, now time.Time) (bool, error) {
	if timeoutSeconds <= 0 {
		return false, nil
	}
	ack, err := h.Store.GetCaseAck(caseID, adapter, target)
	if err != nil {
		return false, Temporary(err)
	}
	if ack == nil {
		return false, nil
	}
	return now.Sub(ack.AckedAt) < time.Duration(timeoutSeconds)*time.Second, nil
}

func (h *Handler) caseTargetAcked(open storage.Case, adapter, target string, now time.Time) (bool, error) {
	rule, err := h.lookupRule(open.Topic, open.Severity)
	if err != nil {
		return false, err
	}
	if rule == nil {
		return false, nil
	}
	level := levelByNumber(*rule, open.EscalationLevel)
	return h.targetAcked(open.ID, adapter, target, level.AckTimeoutSeconds, now)
}

func (h *Handler) dropHeldForAckedTarget(adapter, target string) error {
	held, err := h.Store.ListHeldMessagesForTarget(adapter, target)
	if err != nil {
		return Temporary(err)
	}
	for _, msg := range held {
		if msg.ResolutionNotice {
			continue
		}
		if err := h.Store.RemoveHeldMessage(msg.ID); err != nil {
			return Temporary(err)
		}
	}
	return nil
}

func (h *Handler) skipAckedScheduledMessage(msg storage.ScheduledMessage, now time.Time) (bool, error) {
	if msg.ResolutionNotice || msg.CaseID == nil {
		return false, nil
	}
	open, err := h.caseByID(*msg.CaseID)
	if err != nil {
		return false, err
	}
	if open == nil {
		return false, nil
	}
	acked, err := h.caseTargetAcked(*open, msg.Adapter, msg.Target, now)
	if err != nil {
		return false, err
	}
	if !acked {
		return false, nil
	}
	if err := h.Store.RemoveScheduledMessage(msg.ID); err != nil {
		return false, Temporary(err)
	}
	if err := h.RecordTargetRepeat(*open, msg.Adapter, msg.Target, now, msg.DeliveryContent); err != nil {
		return false, err
	}
	return true, nil
}
