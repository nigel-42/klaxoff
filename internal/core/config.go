package core

import (
	"time"

	"github.com/nigel-42/klaxoff/internal/storage"
)

// SaveTopicConfig stores a topic's configuration and pushes the change to that
// topic's open cases. Saving and case updates go through core together.
func (h *Handler) SaveTopicConfig(cfg storage.TopicConfig) error {
	if err := storage.ValidateTopicConfig(cfg); err != nil {
		return Invalid(err.Error())
	}
	old, err := h.Store.GetTopicConfig(cfg.Topic)
	if err != nil {
		return Temporary(err)
	}
	if old == nil {
		if err := h.Store.AddTopic(cfg); err != nil {
			return Temporary(err)
		}
	} else if err := h.Store.SaveTopicConfig(cfg); err != nil {
		return Temporary(err)
	}
	return h.applyTopicConfig(cfg.Topic, h.now())
}

// DeleteTopic removes a topic and closes its open cases.
func (h *Handler) DeleteTopic(topic string) error {
	stored, err := h.Store.TopicStored(topic)
	if err != nil {
		return Temporary(err)
	}
	if !stored {
		return nil
	}
	if err := h.Store.DeleteTopic(topic); err != nil {
		return Temporary(err)
	}
	return h.applyTopicConfig(topic, h.now())
}

func (h *Handler) applyTopicConfig(topic string, now time.Time) error {
	cases, err := h.Store.ListOpenCasesForTopic(topic)
	if err != nil {
		return Temporary(err)
	}
	for _, open := range cases {
		rule, err := h.lookupRule(topic, open.Severity)
		if err != nil {
			return err
		}
		if rule == nil || rule.OneTime {
			if err := h.closeCaseForRemovedConfig(open); err != nil {
				return err
			}
			continue
		}
		if err := h.rebuildCaseForConfig(open, *rule, now); err != nil {
			return err
		}
	}
	return nil
}

func (h *Handler) closeCaseForRemovedConfig(open storage.Case) error {
	if err := h.Store.RemoveCase(open.ID); err != nil {
		return Temporary(err)
	}
	return nil
}

func (h *Handler) rebuildCaseForConfig(open storage.Case, rule storage.RoutingRule, now time.Time) error {
	place, err := h.placeOnSchedule(open.Topic, open.Severity, open.StartedAt, now)
	if err != nil {
		return err
	}
	pending, err := h.Store.ListScheduledMessagesForCase(open.ID)
	if err != nil {
		return Temporary(err)
	}
	had := map[string]storage.ScheduledMessage{}
	for _, msg := range pending {
		had[msg.Adapter+"/"+msg.Target] = msg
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

	content := contentForCase(open, pending)
	level := levelByNumber(rule, place.Level)
	for _, target := range level.Targets {
		dead, err := h.targetIsDead(target.Adapter, target.Target)
		if err != nil {
			return err
		}
		if dead {
			continue
		}
		muted, err := h.targetMuted(target, now)
		if err != nil {
			return err
		}
		acked, err := h.targetAcked(open.ID, target.Adapter, target.Target, level.AckTimeoutSeconds, now)
		if err != nil {
			return err
		}
		key := target.Adapter + "/" + target.Target
		_, existed := had[key]
		immediate := place.Level != open.EscalationLevel || !existed
		due := now
		if !immediate {
			if target.RepeatSeconds != nil && *target.RepeatSeconds > 0 {
				due = now.Add(time.Duration(*target.RepeatSeconds) * time.Second)
			}
		}
		if muted || acked {
			if target.RepeatSeconds != nil && *target.RepeatSeconds > 0 {
				due = now.Add(time.Duration(*target.RepeatSeconds) * time.Second)
			} else {
				continue
			}
		}
		published, err := h.Store.GetTarget(target.Adapter, target.Target)
		if err != nil {
			return Temporary(err)
		}
		msg := storage.ScheduledMessage{
			CaseID:          &open.ID,
			DueAt:           due,
			Adapter:         target.Adapter,
			Target:          target.Target,
			DeliveryContent: content,
		}
		kept, hold, err := h.applyConsolidation(msg, consolidationRule(level, target, published), due)
		if err != nil {
			return err
		}
		if hold != nil {
			if _, err := h.Store.AddHeldMessage(*hold); err != nil {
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
