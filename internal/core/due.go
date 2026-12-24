package core

import (
	"context"
	"time"

	"github.com/nigel-42/klaxoff/internal/storage"
)

// ProcessDueScheduledMessages checks each due scheduled message is still live
// before sending, then leaves the database as the source of truth for the
// next due time.
func (h *Handler) ProcessDueScheduledMessages(ctx context.Context, now time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	due, err := h.Store.ListDueScheduledMessages(now)
	if err != nil {
		return Temporary(err)
	}
	var live []storage.ScheduledMessage
	for _, msg := range due {
		stillLive, err := h.Store.ScheduledMessageLive(msg.ID)
		if err != nil {
			return Temporary(err)
		}
		if !stillLive {
			continue
		}
		dead, err := h.targetIsDead(msg.Adapter, msg.Target)
		if err != nil {
			return err
		}
		if dead {
			if err := h.Store.RemoveScheduledMessage(msg.ID); err != nil {
				return Temporary(err)
			}
			continue
		}
		skipped, err := h.skipAckedScheduledMessage(msg, now)
		if err != nil {
			return err
		}
		if skipped {
			continue
		}
		live = append(live, msg)
	}
	return h.sendScheduledConcurrently(ctx, live, now)
}

func (h *Handler) dispatchLiveScheduledMessage(ctx context.Context, msg storage.ScheduledMessage, now time.Time) error {
	if h.sendScheduled != nil {
		return h.sendScheduled(ctx, msg, now)
	}
	return h.sendLiveScheduledMessage(ctx, msg, now)
}

// RunDueMessageLoop uses one timer for the earliest due scheduled message.
// When that timer wakes, live rows are checked, then the timer is set for the
// next due message. Escalation due times are handled on the same wake.
func (h *Handler) RunDueMessageLoop(ctx context.Context) {
	if err := h.RecoverOpenCases(ctx); err != nil {
		h.log().Error("escalation recovery failed", "err", err)
	}
	if err := h.recoverOutbox(ctx); err != nil {
		h.log().Error("outbox recovery failed", "err", err)
	}
	for {
		if err := ctx.Err(); err != nil {
			return
		}
		now := h.now()
		if err := h.AdvanceEscalations(ctx, now); err != nil {
			h.log().Error("escalation advance failed", "err", err)
		}
		if err := h.ProcessDueScheduledMessages(ctx, now); err != nil {
			h.log().Error("due scheduled messages failed", "err", err)
		}
		if err := h.ProcessDueOutboxEntries(ctx, now); err != nil {
			h.log().Error("due outbox entries failed", "err", err)
		}
		wait := h.nextDueWait(now)
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-h.wake():
			timer.Stop()
		case <-timer.C:
		}
	}
}

func (h *Handler) nextDueWait(now time.Time) time.Duration {
	var next *time.Time
	if due, err := h.Store.NextScheduledDueAt(); err != nil {
		h.log().Error("next scheduled due time failed", "err", err)
	} else {
		next = earlierTime(next, due)
	}
	if due, err := h.Store.NextEscalationDueAt(); err != nil {
		h.log().Error("next escalation due time failed", "err", err)
	} else {
		next = earlierTime(next, due)
	}
	if due, err := h.Store.NextOutboxDueAt(); err != nil {
		h.log().Error("next outbox due time failed", "err", err)
	} else {
		next = earlierTime(next, due)
	}
	if next == nil {
		return time.Hour
	}
	if !next.After(now) {
		// A due row that has not left scheduled messages yet is still the
		// source of truth. Recheck soon rather than spinning.
		return 50 * time.Millisecond
	}
	return next.Sub(now)
}

func earlierTime(current, candidate *time.Time) *time.Time {
	if candidate == nil {
		return current
	}
	if current == nil || candidate.Before(*current) {
		return candidate
	}
	return current
}

func (h *Handler) wake() <-chan struct{} {
	h.wakeOnce()
	return h.wakeCh
}

func (h *Handler) wakeOnce() {
	h.wakeMu.Lock()
	defer h.wakeMu.Unlock()
	if h.wakeCh == nil {
		h.wakeCh = make(chan struct{}, 1)
	}
}

// NotifyDueWork wakes the due-message timer after the database queue changes.
func (h *Handler) NotifyDueWork() {
	h.wakeOnce()
	select {
	case h.wakeCh <- struct{}{}:
	default:
	}
}
