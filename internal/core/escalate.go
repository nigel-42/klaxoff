package core

import (
	"context"
	"encoding/json"
	"time"

	"github.com/nigel-42/klaxoff/internal/storage"
)

// RecoverOpenCases rebuilds escalation state for every open case after a restart.
func (h *Handler) RecoverOpenCases(ctx context.Context) error {
	return h.AdvanceEscalations(ctx, h.now())
}

// AdvanceEscalations recomputes each open case's level from elapsed time since
// the case opened, starts a new level when needed, and schedules missing repeats.
func (h *Handler) AdvanceEscalations(ctx context.Context, now time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	cases, err := h.Store.ListOpenCases()
	if err != nil {
		return Temporary(err)
	}
	for _, open := range cases {
		if err := h.advanceCase(open, now); err != nil {
			return err
		}
	}
	return h.FlushHeldMessages(ctx, now)
}

func (h *Handler) advanceCase(open storage.Case, now time.Time) error {
	rule, err := h.lookupRule(open.Topic, open.Severity)
	if err != nil {
		return err
	}
	if rule == nil || rule.OneTime {
		return nil
	}
	place, err := h.placeOnSchedule(open.Topic, open.Severity, open.StartedAt, now)
	if err != nil {
		return err
	}
	pending, err := h.Store.ListScheduledMessagesForCase(open.ID)
	if err != nil {
		return Temporary(err)
	}

	if place.Level != open.EscalationLevel {
		if err := h.Store.RemoveScheduledMessagesForCase(open.ID); err != nil {
			return Temporary(err)
		}
		if err := h.Store.UpdateEscalationState(open.ID, storage.EscalationState{
			Level:            place.Level,
			NextEscalationAt: place.NextEscalationAt,
		}); err != nil {
			return Temporary(err)
		}
		payload := payloadForCase(open, pending)
		write := storage.IncomingNoticeWrite{}
		if _, err := h.scheduleLevel(&write, *rule, place.Level, &open.ID, now, payload, false); err != nil {
			return err
		}
		for _, msg := range write.Scheduled {
			if _, err := h.Store.AddScheduledMessage(msg); err != nil {
				return Temporary(err)
			}
		}
		for _, held := range write.Held {
			if _, err := h.Store.AddHeldMessage(held); err != nil {
				return Temporary(err)
			}
		}
		return nil
	}

	if place.NextEscalationAt != open.NextEscalationAt || place.Level != open.EscalationLevel {
		if err := h.Store.UpdateEscalationState(open.ID, storage.EscalationState{
			Level:            place.Level,
			NextEscalationAt: place.NextEscalationAt,
		}); err != nil {
			return Temporary(err)
		}
	}

	return h.scheduleMissingRepeats(open, *rule, pending, now)
}

func (h *Handler) scheduleMissingRepeats(open storage.Case, rule storage.RoutingRule, pending []storage.ScheduledMessage, now time.Time) error {
	have := map[string]struct{}{}
	for _, msg := range pending {
		have[msg.Adapter+"/"+msg.Target] = struct{}{}
	}
	payload := payloadForCase(open, pending)
	for _, target := range levelTargets(rule, open.EscalationLevel) {
		key := target.Adapter + "/" + target.Target
		if _, ok := have[key]; ok {
			continue
		}
		if target.RepeatSeconds == nil || *target.RepeatSeconds <= 0 {
			continue
		}
		due := now.Add(time.Duration(*target.RepeatSeconds) * time.Second)
		muted, err := h.targetMuted(target, due)
		if err != nil {
			return err
		}
		if muted {
			continue
		}
		published, err := h.Store.GetTarget(target.Adapter, target.Target)
		if err != nil {
			return Temporary(err)
		}
		level := levelByNumber(rule, open.EscalationLevel)
		msg := storage.ScheduledMessage{
			CaseID:  &open.ID,
			DueAt:   due,
			Payload: string(payload),
			Adapter: target.Adapter,
			Target:  target.Target,
		}
		kept, held, err := h.applyConsolidation(msg, consolidationRule(level, target, published), due)
		if err != nil {
			return err
		}
		if held != nil {
			if _, err := h.Store.AddHeldMessage(*held); err != nil {
				return Temporary(err)
			}
			continue
		}
		if _, err := h.Store.AddScheduledMessage(kept); err != nil {
			return Temporary(err)
		}
	}
	return nil
}

// RecordTargetRepeat schedules the next repeat for one target after a send.
// Delivery itself stays in a later issue; this keeps the durable queue ready.
func (h *Handler) RecordTargetRepeat(open storage.Case, adapter, target string, sentAt time.Time, payload string) error {
	rule, err := h.lookupRule(open.Topic, open.Severity)
	if err != nil {
		return err
	}
	if rule == nil || rule.OneTime {
		return nil
	}
	for _, item := range levelTargets(*rule, open.EscalationLevel) {
		if item.Adapter != adapter || item.Target != target {
			continue
		}
		if item.RepeatSeconds == nil || *item.RepeatSeconds <= 0 {
			return nil
		}
		_, err := h.Store.RecordNextScheduledMessage(storage.ScheduledMessage{
			CaseID:  &open.ID,
			DueAt:   sentAt.Add(time.Duration(*item.RepeatSeconds) * time.Second),
			Payload: payload,
			Adapter: adapter,
			Target:  target,
		})
		if err != nil {
			return Temporary(err)
		}
		return nil
	}
	return nil
}

func payloadForCase(open storage.Case, pending []storage.ScheduledMessage) []byte {
	for _, msg := range pending {
		if msg.Payload != "" {
			return []byte(msg.Payload)
		}
	}
	data, _ := json.Marshal(map[string]any{
		"source":   open.Source,
		"subject":  open.Subject,
		"topic":    open.Topic,
		"severity": open.Severity,
	})
	return data
}

// RunEscalationLoop advances open cases until ctx is cancelled. Due messages
// stay in the scheduled-messages queue; delivery is a later issue.
func (h *Handler) RunEscalationLoop(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = time.Second
	}
	if err := h.RecoverOpenCases(ctx); err != nil {
		h.log().Error("escalation recovery failed", "err", err)
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			if h.Now != nil {
				now = h.Now()
			}
			if err := h.AdvanceEscalations(ctx, now.UTC()); err != nil {
				h.log().Error("escalation advance failed", "err", err)
			}
		}
	}
}
