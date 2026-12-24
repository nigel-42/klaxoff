package core

import (
	"context"
	"time"

	"github.com/nigel-42/klaxoff/internal/storage"
)

type densityRule struct {
	Quantity int
	Period   time.Duration
}

func consolidationRule(level storage.EscalationLevel, target storage.LevelTarget, published *storage.Target) *densityRule {
	schedule := densityFrom(target.ConsolidationQuantity, target.ConsolidationPeriodSeconds)
	if level.SkipCrossTopic {
		return schedule
	}
	if published != nil {
		if cross := densityFrom(published.ConsolidationQuantity, published.ConsolidationPeriodSeconds); cross != nil {
			return cross
		}
	}
	return schedule
}

func densityFrom(quantity, period *int) *densityRule {
	if quantity == nil || period == nil || *quantity <= 0 || *period <= 0 {
		return nil
	}
	return &densityRule{Quantity: *quantity, Period: time.Duration(*period) * time.Second}
}

func (h *Handler) applyConsolidation(msg storage.ScheduledMessage, rule *densityRule, now time.Time) (storage.ScheduledMessage, *storage.HeldMessage, error) {
	dead, err := h.targetIsDead(msg.Adapter, msg.Target)
	if err != nil {
		return storage.ScheduledMessage{}, nil, err
	}
	if dead {
		return storage.ScheduledMessage{}, nil, nil
	}
	if rule == nil {
		return msg, nil, nil
	}
	count, windowEnd, err := h.windowUsage(msg.Adapter, msg.Target, now, rule.Period)
	if err != nil {
		return storage.ScheduledMessage{}, nil, err
	}
	if count < rule.Quantity {
		return msg, nil, nil
	}
	held := storage.HeldMessage{
		CaseID:           msg.CaseID,
		Adapter:          msg.Adapter,
		Target:           msg.Target,
		WindowEndsAt:     windowEnd,
		HeldAt:           now,
		ResolutionNotice: msg.ResolutionNotice,
		DeliveryContent:  msg.DeliveryContent,
	}
	return storage.ScheduledMessage{}, &held, nil
}

func (h *Handler) windowUsage(adapter, target string, now time.Time, period time.Duration) (int, time.Time, error) {
	held, err := h.Store.ListHeldMessagesForTarget(adapter, target)
	if err != nil {
		return 0, time.Time{}, Temporary(err)
	}
	if len(held) > 0 {
		end := held[0].WindowEndsAt
		return len(held) + ruleQuantityFloor(held), end, nil
	}

	scheduled, err := h.Store.ListScheduledMessagesForTarget(adapter, target)
	if err != nil {
		return 0, time.Time{}, Temporary(err)
	}
	windowStart := now.Add(-period)
	count := 0
	var first time.Time
	for _, msg := range scheduled {
		if msg.DueAt.After(now) {
			continue
		}
		if msg.DueAt.Before(windowStart) {
			continue
		}
		count++
		if first.IsZero() || msg.DueAt.Before(first) {
			first = msg.DueAt
		}
	}
	if first.IsZero() {
		return count, now.Add(period), nil
	}
	return count, first.Add(period), nil
}

func ruleQuantityFloor(held []storage.HeldMessage) int {
	// Held messages mean the density limit was already reached, so the next
	// message stays held until the window ends. The exact prior send count is
	// represented by treating the open window as full.
	if len(held) == 0 {
		return 0
	}
	return 1 << 20
}

// FlushHeldMessages produces digests for consolidation windows that have ended.
// Digests stay in the scheduled-messages queue; delivery is a later issue.
func (h *Handler) FlushHeldMessages(ctx context.Context, now time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	held, err := h.Store.ListHeldMessages()
	if err != nil {
		return Temporary(err)
	}
	type key struct{ adapter, target, ends string }
	groups := map[key][]storage.HeldMessage{}
	order := []key{}
	for _, msg := range held {
		if msg.WindowEndsAt.After(now) {
			continue
		}
		k := key{msg.Adapter, msg.Target, msg.WindowEndsAt.UTC().Format(time.RFC3339Nano)}
		if _, ok := groups[k]; !ok {
			order = append(order, k)
		}
		groups[k] = append(groups[k], msg)
	}
	for _, k := range order {
		dead, err := h.targetIsDead(k.adapter, k.target)
		if err != nil {
			return err
		}
		if dead {
			for _, msg := range groups[k] {
				if err := h.Store.RemoveHeldMessage(msg.ID); err != nil {
					return Temporary(err)
				}
			}
			continue
		}
		if err := h.flushGroup(groups[k], now); err != nil {
			return err
		}
	}
	return nil
}

func (h *Handler) flushGroup(group []storage.HeldMessage, now time.Time) error {
	if len(group) == 0 {
		return nil
	}
	var kept []storage.HeldMessage
	for _, msg := range group {
		drop, err := h.heldShouldDrop(msg, now)
		if err != nil {
			return err
		}
		if drop {
			if err := h.Store.RemoveHeldMessage(msg.ID); err != nil {
				return Temporary(err)
			}
			continue
		}
		kept = append(kept, msg)
	}
	if len(kept) == 0 {
		return nil
	}
	if len(kept) == 1 {
		msg := kept[0]
		if _, err := h.Store.AddScheduledMessage(storage.ScheduledMessage{
			CaseID:           msg.CaseID,
			DueAt:            now,
			ResolutionNotice: msg.ResolutionNotice,
			Adapter:          msg.Adapter,
			Target:           msg.Target,
			DeliveryContent:  msg.DeliveryContent,
		}); err != nil {
			return Temporary(err)
		}
		return h.Store.RemoveHeldMessage(msg.ID)
	}

	digest := buildDigest(kept)
	if _, err := h.Store.AddScheduledMessage(storage.ScheduledMessage{
		DueAt:   now,
		Adapter: kept[0].Adapter,
		Target:  kept[0].Target,
		DeliveryContent: storage.DeliveryContent{
			Kind:   storage.KindDigest,
			Digest: digest,
		},
	}); err != nil {
		return Temporary(err)
	}
	for _, msg := range kept {
		if err := h.Store.RemoveHeldMessage(msg.ID); err != nil {
			return Temporary(err)
		}
	}
	return nil
}

func (h *Handler) heldShouldDrop(msg storage.HeldMessage, now time.Time) (bool, error) {
	if msg.CaseID != nil {
		open, err := caseByID(h, *msg.CaseID)
		if err != nil {
			return false, err
		}
		if open == nil && !msg.ResolutionNotice {
			return true, nil
		}
		if open != nil {
			rule, err := h.lookupRule(open.Topic, open.Severity)
			if err != nil {
				return false, err
			}
			if rule != nil {
				for _, target := range levelTargets(*rule, open.EscalationLevel) {
					if target.Adapter == msg.Adapter && target.Target == msg.Target {
						muted, err := h.targetMuted(target, now)
						if err != nil {
							return false, err
						}
						if muted {
							return true, nil
						}
						if !msg.ResolutionNotice {
							acked, err := h.targetAcked(open.ID, msg.Adapter, msg.Target, levelByNumber(*rule, open.EscalationLevel).AckTimeoutSeconds, now)
							if err != nil {
								return false, err
							}
							if acked {
								return true, nil
							}
						}
					}
				}
			}
		}
	}
	return false, nil
}

func caseByID(h *Handler, id int64) (*storage.Case, error) {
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

func digestKey(msg storage.HeldMessage) string {
	return msg.Source + "\x00" + msg.Subject + "\x00" + msg.Title + "\x00" + msg.Body
}

func buildDigest(held []storage.HeldMessage) []storage.DigestItem {
	index := map[string]int{}
	var messages []storage.DigestItem
	for _, msg := range held {
		key := digestKey(msg)
		if i, ok := index[key]; ok {
			messages[i].Times = append(messages[i].Times, msg.HeldAt)
			continue
		}
		index[key] = len(messages)
		messages = append(messages, storage.DigestItem{
			NoticeID:         msg.NoticeID,
			Source:           msg.Source,
			Subject:          msg.Subject,
			Topic:            msg.Topic,
			Severity:         msg.Severity,
			Time:             msg.Time,
			ReceivedAt:       msg.ReceivedAt,
			Title:            msg.Title,
			Body:             msg.Body,
			ResolutionNotice: msg.ResolutionNotice,
			Times:            []time.Time{msg.HeldAt},
		})
	}
	return messages
}
