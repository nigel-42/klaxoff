package core

import (
	"context"
	"encoding/json"
	"time"

	"github.com/nigel-42/klaxoff/internal/effluent"
	"github.com/nigel-42/klaxoff/internal/storage"
)

const deliveryFailed = "klaxoffCore.deliveryFailed"

func (h *Handler) sendLiveScheduledMessage(ctx context.Context, msg storage.ScheduledMessage, now time.Time) error {
	entry, err := h.Store.MoveScheduledMessageToOutbox(msg.ID, now)
	if err != nil {
		live, liveErr := h.Store.ScheduledMessageLive(msg.ID)
		if liveErr != nil {
			return Temporary(liveErr)
		}
		if !live {
			return nil
		}
		return Temporary(err)
	}
	return h.sendOutboxEntry(ctx, *entry, now, false)
}

func (h *Handler) sendOutboxEntry(ctx context.Context, entry storage.OutboxEntry, now time.Time, reattempt bool) error {
	dead, err := h.targetIsDead(entry.Adapter, entry.Target)
	if err != nil {
		return err
	}
	if dead {
		if err := h.Store.AcknowledgeReceipt(entry.ID); err != nil {
			return Temporary(err)
		}
		return nil
	}

	adapter := h.effluentAdapter(entry.Adapter)
	if adapter == nil {
		h.log().Error("effluent adapter is not available", "adapter", entry.Adapter, "target", entry.Target, "outbox", entry.ID)
		return h.scheduleRetryOrGiveUp(ctx, entry, now, nil)
	}

	if reattempt {
		muted, err := h.outboxMuted(entry, now)
		if err != nil {
			return err
		}
		if muted {
			if err := h.writeOutputLog(entry, now, "dropped", ""); err != nil {
				return err
			}
			if err := h.Store.AcknowledgeReceipt(entry.ID); err != nil {
				return Temporary(err)
			}
			return nil
		}
		if h.giveUpDue(adapter, entry, now) {
			return h.giveUpDelivery(ctx, entry, now)
		}
	}

	err = adapter.Send(ctx, effluent.Delivery{
		OutboxID:         entry.ID,
		Adapter:          entry.Adapter,
		Target:           entry.Target,
		Payload:          entry.Payload,
		CaseID:           entry.CaseID,
		ResolutionNotice: entry.ResolutionNotice,
	})
	if err != nil {
		h.log().Error("effluent send failed", "adapter", entry.Adapter, "target", entry.Target, "outbox", entry.ID, "err", err)
		if logErr := h.writeOutputLog(entry, now, "failed", ""); logErr != nil {
			return logErr
		}
		if failErr := h.noteSendFailure(ctx, entry.Adapter, entry.Target, now); failErr != nil {
			return failErr
		}
		dead, deadErr := h.targetIsDead(entry.Adapter, entry.Target)
		if deadErr != nil {
			return deadErr
		}
		if dead {
			return nil
		}
		return h.scheduleRetryOrGiveUp(ctx, entry, now, adapter)
	}
	h.noteSendSuccess(entry.Adapter, entry.Target)
	if logErr := h.writeOutputLog(entry, now, "sent", ""); logErr != nil {
		return logErr
	}
	if adapter.SupportsDeliveryReceipts() {
		return h.scheduleReceiptWait(entry, now, adapter)
	}
	if err := h.Store.AcknowledgeReceipt(entry.ID); err != nil {
		return Temporary(err)
	}
	return h.afterSuccessfulSend(entry, now)
}

// DeliveryReceipt clears the outbox entry after an adapter reports delivery.
// A late receipt after core has given up is ignored.
func (h *Handler) DeliveryReceipt(ctx context.Context, receipt effluent.Receipt) error {
	if err := ctx.Err(); err != nil {
		return Temporary(err)
	}
	entry, err := h.Store.GetOutboxEntry(receipt.OutboxID)
	if err != nil {
		return Temporary(err)
	}
	if entry == nil {
		return nil
	}
	if err := h.writeOutputLog(*entry, h.now(), "sent", receipt.Value); err != nil {
		return err
	}
	if err := h.Store.AcknowledgeReceipt(entry.ID); err != nil {
		return Temporary(err)
	}
	return h.afterSuccessfulSend(*entry, h.now())
}

func (h *Handler) recoverOutbox(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	entries, err := h.Store.ListOutboxEntries()
	if err != nil {
		return Temporary(err)
	}
	now := h.now()
	for _, entry := range entries {
		if err := h.sendOutboxEntry(ctx, entry, now, true); err != nil {
			return err
		}
	}
	return nil
}

// ProcessDueOutboxEntries reattempts outbox rows whose next attempt is due.
func (h *Handler) ProcessDueOutboxEntries(ctx context.Context, now time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	due, err := h.Store.ListDueOutboxEntries(now)
	if err != nil {
		return Temporary(err)
	}
	for _, entry := range due {
		live, err := h.Store.GetOutboxEntry(entry.ID)
		if err != nil {
			return Temporary(err)
		}
		if live == nil {
			continue
		}
		if err := h.sendOutboxEntry(ctx, *live, now, true); err != nil {
			return err
		}
	}
	return nil
}

func (h *Handler) scheduleRetryOrGiveUp(ctx context.Context, entry storage.OutboxEntry, now time.Time, adapter effluent.Adapter) error {
	if adapter != nil && h.giveUpDue(adapter, entry, now) {
		return h.giveUpDelivery(ctx, entry, now)
	}
	delay := time.Second
	if adapter != nil {
		if backoff := adapter.Backoff(entry.AttemptCount + 1); backoff > 0 {
			delay = backoff
		}
	}
	first := entry.FirstAttemptAt
	if first.IsZero() {
		first = now
	}
	if err := h.Store.RecordOutboxAttempt(entry.ID, entry.AttemptCount+1, first, now.Add(delay)); err != nil {
		return Temporary(err)
	}
	h.NotifyDueWork()
	return nil
}

func (h *Handler) scheduleReceiptWait(entry storage.OutboxEntry, now time.Time, adapter effluent.Adapter) error {
	delay := adapter.Backoff(entry.AttemptCount + 1)
	if delay <= 0 {
		delay = adapter.GiveUpAfter()
	}
	if delay <= 0 {
		delay = time.Second
	}
	first := entry.FirstAttemptAt
	if first.IsZero() {
		first = now
	}
	if err := h.Store.RecordOutboxAttempt(entry.ID, entry.AttemptCount+1, first, now.Add(delay)); err != nil {
		return Temporary(err)
	}
	h.NotifyDueWork()
	return nil
}

func (h *Handler) giveUpDue(adapter effluent.Adapter, entry storage.OutboxEntry, now time.Time) bool {
	limit := adapter.GiveUpAfter()
	if limit <= 0 {
		return false
	}
	start := entry.FirstAttemptAt
	if start.IsZero() {
		start = entry.NextAttemptAt
	}
	return !now.Before(start.Add(limit))
}

func (h *Handler) giveUpDelivery(ctx context.Context, entry storage.OutboxEntry, now time.Time) error {
	if err := h.Store.AcknowledgeReceipt(entry.ID); err != nil {
		return Temporary(err)
	}
	notice := Notice{
		ID:       nextCoreNoticeID("delivery", entry.Adapter+"-"+entry.Target),
		Source:   CoreFailureSource,
		Type:     TypeNotify,
		Subject:  entry.Adapter + "/" + entry.Target,
		Time:     now,
		Topic:    deliveryFailed,
		Severity: SeverityWarning,
		Data: NoticeData{
			Title: "delivery failed",
			Body:  "gave up sending to " + entry.Adapter + "/" + entry.Target,
		},
	}
	if err := h.Submit(ctx, notice); err != nil {
		h.log().Error("internal notice failed", "topic", deliveryFailed, "err", err)
	}
	h.NotifyDueWork()
	return nil
}

func (h *Handler) afterSuccessfulSend(entry storage.OutboxEntry, sentAt time.Time) error {
	if entry.CaseID == nil || entry.ResolutionNotice {
		h.NotifyDueWork()
		return nil
	}
	open, err := h.caseByID(*entry.CaseID)
	if err != nil {
		return err
	}
	if open == nil {
		h.NotifyDueWork()
		return nil
	}
	if err := h.RecordTargetRepeat(*open, entry.Adapter, entry.Target, sentAt, entry.Payload); err != nil {
		return err
	}
	h.NotifyDueWork()
	return nil
}

func (h *Handler) caseByID(id int64) (*storage.Case, error) {
	cases, err := h.Store.ListOpenCases()
	if err != nil {
		return nil, Temporary(err)
	}
	for i := range cases {
		if cases[i].ID == id {
			return &cases[i], nil
		}
	}
	return nil, nil
}

func (h *Handler) effluentAdapter(name string) effluent.Adapter {
	if h.Adapters == nil {
		return nil
	}
	return h.Adapters[name]
}

func (h *Handler) writeOutputLog(entry storage.OutboxEntry, now time.Time, result, receipt string) error {
	level := 0
	if entry.CaseID != nil {
		if open, err := h.caseByID(*entry.CaseID); err != nil {
			return err
		} else if open != nil {
			level = open.EscalationLevel
		}
	}
	_, err := h.Store.AppendOutputLog(storage.OutputLogEntry{
		RecordedAt:      now,
		CaseID:          entry.CaseID,
		Target:          entry.Adapter + "/" + entry.Target,
		EscalationLevel: level,
		Result:          result,
		Receipt:         receipt,
	})
	if err != nil {
		return Temporary(err)
	}
	return nil
}

func (h *Handler) outboxMuted(entry storage.OutboxEntry, now time.Time) (bool, error) {
	topic, severity, level := "", "", 0
	if entry.CaseID != nil {
		open, err := h.caseByID(*entry.CaseID)
		if err != nil {
			return false, err
		}
		if open == nil {
			return false, nil
		}
		topic, severity, level = open.Topic, open.Severity, open.EscalationLevel
	} else {
		var notice Notice
		if err := json.Unmarshal([]byte(entry.Payload), &notice); err != nil {
			return false, nil
		}
		topic, severity = notice.Topic, notice.Severity
	}
	if topic == "" || severity == "" {
		return false, nil
	}
	rule, err := h.lookupRule(topic, severity)
	if err != nil {
		return false, err
	}
	if rule == nil {
		return false, nil
	}
	for _, target := range levelTargets(*rule, level) {
		if target.Adapter == entry.Adapter && target.Target == entry.Target {
			return h.targetMuted(target, now)
		}
	}
	return false, nil
}
