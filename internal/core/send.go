package core

import (
	"context"
	"errors"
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
	if target, err := h.Store.GetTarget(entry.Adapter, entry.Target); err != nil {
		return Temporary(err)
	} else if target != nil && !target.Enabled {
		h.log().Info("skipping delivery to disabled target", "adapter", entry.Adapter, "target", entry.Target)
		if err := h.writeOutputLog(entry, now, "dropped", ""); err != nil {
			return err
		}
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
		if !entry.ResolutionNotice && entry.CaseID != nil {
			open, err := h.caseByID(*entry.CaseID)
			if err != nil {
				return err
			}
			if open != nil {
				acked, err := h.caseTargetAcked(*open, entry.Adapter, entry.Target, now)
				if err != nil {
					return err
				}
				if acked {
					if err := h.writeOutputLog(entry, now, "dropped", ""); err != nil {
						return err
					}
					if err := h.Store.AcknowledgeReceipt(entry.ID); err != nil {
						return Temporary(err)
					}
					return h.afterSuccessfulSend(entry, now)
				}
			}
		}
		if h.giveUpDue(adapter, entry, now) {
			return h.giveUpDelivery(ctx, entry, now)
		}
	}

	delivery := deliveryFromOutbox(entry)
	h.attachActionStrings(ctx, &delivery, entry, now)
	err = adapter.Send(ctx, delivery)
	if err != nil {
		if shutdownInterrupted(ctx, err) {
			return nil
		}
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
	if logErr := h.writeOutputLog(entry, now, "sent", ""); logErr != nil {
		return logErr
	}
	if adapter.SupportsDeliveryReceipts() {
		return h.scheduleReceiptWait(entry, now, adapter)
	}
	h.noteSendSuccess(entry.Adapter, entry.Target)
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
	adapter := h.effluentAdapter(entry.Adapter)
	if adapter == nil || !adapter.SupportsDeliveryReceipts() {
		return nil
	}
	if receipt.Failed {
		if err := h.writeOutputLog(*entry, h.now(), "failed", receipt.Value); err != nil {
			return err
		}
		if failErr := h.noteSendFailure(ctx, entry.Adapter, entry.Target, h.now()); failErr != nil {
			return failErr
		}
		dead, deadErr := h.targetIsDead(entry.Adapter, entry.Target)
		if deadErr != nil {
			return deadErr
		}
		if dead {
			return nil
		}
		return h.scheduleRetryOrGiveUp(ctx, *entry, h.now(), adapter)
	}
	h.noteSendSuccess(entry.Adapter, entry.Target)
	if err := h.writeOutputLog(*entry, h.now(), "sent", receipt.Value); err != nil {
		return err
	}
	if err := h.Store.AcknowledgeReceipt(entry.ID); err != nil {
		return Temporary(err)
	}
	return h.afterSuccessfulSend(*entry, h.now())
}

func shutdownInterrupted(ctx context.Context, err error) bool {
	if ctx.Err() != nil {
		return true
	}
	return errors.Is(err, context.Canceled)
}

func (h *Handler) recoverOutbox(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	entries, err := h.Store.ListOutboxEntries()
	if err != nil {
		return Temporary(err)
	}
	return h.sendOutboxConcurrently(ctx, entries, h.now())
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
	var live []storage.OutboxEntry
	for _, entry := range due {
		got, err := h.Store.GetOutboxEntry(entry.ID)
		if err != nil {
			return Temporary(err)
		}
		if got == nil {
			continue
		}
		live = append(live, *got)
	}
	return h.sendOutboxConcurrently(ctx, live, now)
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
	if err := h.RecordTargetRepeat(*open, entry.Adapter, entry.Target, sentAt, entry.DeliveryContent); err != nil {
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
	h.adapterMu.RLock()
	defer h.adapterMu.RUnlock()
	if h.Adapters == nil {
		return nil
	}
	return h.Adapters[name]
}

// SetInfluentAdapter records a live user-action influent adapter.
func (h *Handler) SetInfluentAdapter(name string, adapter UserActionAdapter) {
	h.adapterMu.Lock()
	defer h.adapterMu.Unlock()
	if h.InfluentAdapters == nil {
		h.InfluentAdapters = map[string]UserActionAdapter{}
	}
	if adapter == nil {
		delete(h.InfluentAdapters, name)
		return
	}
	h.InfluentAdapters[name] = adapter
}

func (h *Handler) influentActionAdapter(name string) UserActionAdapter {
	h.adapterMu.RLock()
	defer h.adapterMu.RUnlock()
	if h.InfluentAdapters == nil {
		return nil
	}
	return h.InfluentAdapters[name]
}

// SetEffluentAdapter records the live effluent adapter used for sends.
func (h *Handler) SetEffluentAdapter(name string, adapter effluent.Adapter) {
	h.adapterMu.Lock()
	defer h.adapterMu.Unlock()
	if h.Adapters == nil {
		h.Adapters = map[string]effluent.Adapter{}
	}
	if adapter == nil {
		delete(h.Adapters, name)
		return
	}
	h.Adapters[name] = adapter
}

func (h *Handler) writeOutputLog(entry storage.OutboxEntry, now time.Time, result, receipt string) error {
	level := 0
	caseID := entry.CaseID
	if entry.Kind == storage.KindDigest {
		caseID = nil
	}
	if caseID != nil {
		if open, err := h.caseByID(*caseID); err != nil {
			return err
		} else if open != nil {
			level = open.EscalationLevel
		}
	}
	_, err := h.Store.AppendOutputLog(storage.OutputLogEntry{
		RecordedAt:      now,
		CaseID:          caseID,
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
		topic, severity = entry.Topic, entry.Severity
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
