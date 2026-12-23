package core

import (
	"context"
	"time"

	"github.com/nigel-42/klaxoff/internal/storage"
)

func targetKey(adapter, target string) string {
	return adapter + "/" + target
}

func (h *Handler) targetIsDead(adapter, target string) (bool, error) {
	dead, err := h.Store.TargetDead(adapter, target)
	if err != nil {
		return false, Temporary(err)
	}
	return dead, nil
}

func (h *Handler) noteSendSuccess(adapter, target string) {
	h.failMu.Lock()
	defer h.failMu.Unlock()
	if h.targetFailures != nil {
		delete(h.targetFailures, targetKey(adapter, target))
	}
}

func (h *Handler) noteSendFailure(ctx context.Context, adapterName, target string, now time.Time) error {
	adapter := h.effluentAdapter(adapterName)
	limit := 0
	if adapter != nil {
		limit = adapter.DeadAfterConsecutiveFailures()
	}
	if limit <= 0 {
		return nil
	}

	h.failMu.Lock()
	if h.targetFailures == nil {
		h.targetFailures = map[string]int{}
	}
	key := targetKey(adapterName, target)
	h.targetFailures[key]++
	failures := h.targetFailures[key]
	h.failMu.Unlock()

	if failures < limit {
		return nil
	}
	return h.markTargetDead(ctx, adapterName, target, now)
}

func (h *Handler) markTargetDead(ctx context.Context, adapter, target string, now time.Time) error {
	if err := h.Store.MarkTargetDead(adapter, target); err != nil {
		return Temporary(err)
	}
	if err := h.Store.RemoveScheduledMessagesForTarget(adapter, target); err != nil {
		return Temporary(err)
	}
	if err := h.Store.RemoveOutboxEntriesForTarget(adapter, target); err != nil {
		return Temporary(err)
	}
	if err := h.Store.RemoveHeldMessagesForTarget(adapter, target); err != nil {
		return Temporary(err)
	}
	notice := Notice{
		ID:       nextCoreNoticeID("target", adapter+"-"+target),
		Source:   CoreFailureSource,
		Type:     TypeNotify,
		Subject:  adapter + "/" + target,
		Time:     now,
		Topic:    targetUnreachable,
		Severity: SeverityCritical,
		Data: NoticeData{
			Title: "target unreachable",
			Body:  "target " + adapter + "/" + target + " is dead",
		},
	}
	if err := h.Submit(ctx, notice); err != nil {
		h.log().Error("internal notice failed", "topic", targetUnreachable, "err", err)
	}
	h.NotifyDueWork()
	return nil
}

// RestartTarget clears a dead target. The target waits for the next scheduled
// repeat and is not notified immediately.
func (h *Handler) RestartTarget(adapter, target string) error {
	if err := h.Store.RestartTarget(adapter, target); err != nil {
		return Temporary(err)
	}
	h.failMu.Lock()
	if h.targetFailures != nil {
		delete(h.targetFailures, targetKey(adapter, target))
	}
	h.failMu.Unlock()

	now := h.now()
	cases, err := h.Store.ListOpenCases()
	if err != nil {
		return Temporary(err)
	}
	for _, open := range cases {
		rule, err := h.lookupRule(open.Topic, open.Severity)
		if err != nil {
			return err
		}
		if rule == nil || rule.OneTime {
			continue
		}
		for _, item := range levelTargets(*rule, open.EscalationLevel) {
			if item.Adapter != adapter || item.Target != target {
				continue
			}
			if item.RepeatSeconds == nil || *item.RepeatSeconds <= 0 {
				continue
			}
			due := now.Add(time.Duration(*item.RepeatSeconds) * time.Second)
			muted, err := h.targetMuted(item, due)
			if err != nil {
				return err
			}
			if muted {
				continue
			}
			pending, err := h.Store.ListScheduledMessagesForCase(open.ID)
			if err != nil {
				return Temporary(err)
			}
			if _, err := h.Store.RecordNextScheduledMessage(storage.ScheduledMessage{
				CaseID:          &open.ID,
				DueAt:           due,
				Adapter:         adapter,
				Target:          target,
				DeliveryContent: contentForCase(open, pending),
			}); err != nil {
				return Temporary(err)
			}
		}
	}
	h.NotifyDueWork()
	return nil
}
