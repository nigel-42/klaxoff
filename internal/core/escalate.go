package core

import (
	"context"
	"encoding/json"
	"time"

	"github.com/nigel-42/klaxoff/internal/storage"
)

// RecoverOpenCases rebuilds escalation state for every open case after a restart.
func (h *Handler) RecoverOpenCases(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	now := h.now()
	cases, err := h.Store.ListOpenCases()
	if err != nil {
		return Temporary(err)
	}
	for _, open := range cases {
		if err := h.recoverCase(open, now); err != nil {
			return err
		}
	}
	return h.FlushHeldMessages(ctx, now)
}

// AdvanceEscalations finds cases whose level is due to change from the
// next_escalation_at index. Pending messages are looked up only if that case
// escalated.
func (h *Handler) AdvanceEscalations(ctx context.Context, now time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	cases, err := h.Store.ListCasesDueForEscalation(now)
	if err != nil {
		return Temporary(err)
	}
	for _, open := range cases {
		if err := h.advanceDueCase(open, now); err != nil {
			return err
		}
	}
	return h.FlushHeldMessages(ctx, now)
}

func (h *Handler) recoverCase(open storage.Case, now time.Time) error {
	if err := h.advanceDueCase(open, now); err != nil {
		return err
	}
	updated, err := h.Store.FindOpenCase(open.Source, open.Subject)
	if err != nil {
		return Temporary(err)
	}
	if updated == nil {
		return nil
	}
	rule, err := h.lookupRule(updated.Topic, updated.Severity)
	if err != nil {
		return err
	}
	if rule == nil || rule.OneTime {
		return nil
	}
	pending, err := h.Store.ListScheduledMessagesForCase(updated.ID)
	if err != nil {
		return Temporary(err)
	}
	return h.scheduleMissingRepeats(*updated, *rule, pending, now)
}

func (h *Handler) advanceDueCase(open storage.Case, now time.Time) error {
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

	if place.Level != open.EscalationLevel {
		pending, err := h.Store.ListScheduledMessagesForCase(open.ID)
		if err != nil {
			return Temporary(err)
		}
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
	return nil
}

func (h *Handler) scheduleMissingRepeats(open storage.Case, rule storage.RoutingRule, pending []storage.ScheduledMessage, now time.Time) error {
	have := map[string]struct{}{}
	for _, msg := range pending {
		have[msg.Adapter+"/"+msg.Target] = struct{}{}
	}
	payload := payloadForCase(open, pending)
	for _, target := range levelTargets(rule, open.EscalationLevel) {
		dead, err := h.targetIsDead(target.Adapter, target.Target)
		if err != nil {
			return err
		}
		if dead {
			continue
		}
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

// RunEscalationLoop advances due cases until ctx is cancelled. Due messages
// use the scheduled-message timer in RunDueMessageLoop.
func (h *Handler) RunEscalationLoop(ctx context.Context, interval time.Duration) {
	h.RunDueMessageLoop(ctx)
}
