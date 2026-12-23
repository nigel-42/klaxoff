package core

import (
	"context"
	"time"

	"github.com/nigel-42/klaxoff/internal/effluent"
	"github.com/nigel-42/klaxoff/internal/storage"
)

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
	return h.sendOutboxEntry(ctx, *entry, now)
}

func (h *Handler) sendOutboxEntry(ctx context.Context, entry storage.OutboxEntry, now time.Time) error {
	adapter := h.effluentAdapter(entry.Adapter)
	if adapter == nil {
		h.log().Error("effluent adapter is not available", "adapter", entry.Adapter, "target", entry.Target, "outbox", entry.ID)
		return nil
	}
	err := adapter.Send(ctx, effluent.Delivery{
		OutboxID:         entry.ID,
		Adapter:          entry.Adapter,
		Target:           entry.Target,
		Payload:          entry.Payload,
		CaseID:           entry.CaseID,
		ResolutionNotice: entry.ResolutionNotice,
	})
	if err != nil {
		h.log().Error("effluent send failed", "adapter", entry.Adapter, "target", entry.Target, "outbox", entry.ID, "err", err)
		return nil
	}
	if adapter.SupportsDeliveryReceipts() {
		return nil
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
		if err := h.sendOutboxEntry(ctx, entry, now); err != nil {
			return err
		}
	}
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
