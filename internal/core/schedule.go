package core

import (
	"time"

	"github.com/nigel-42/klaxoff/internal/storage"
)

const (
	minEscalationLevel = 0
	maxEscalationLevel = 255
)

type schedulePlacement struct {
	Level            int
	NextEscalationAt time.Time
	HasSchedule      bool
}

// placeOnSchedule computes the escalation level from elapsed time since the
// case opened. A case with no schedule stays on level 0.
func (h *Handler) placeOnSchedule(topic, severity string, startedAt, now time.Time) (schedulePlacement, error) {
	levels, err := h.readScheduleLevels(topic, severity)
	if err != nil {
		return schedulePlacement{}, err
	}
	return computePlacement(levels, startedAt, now), nil
}

func (h *Handler) readScheduleLevels(topic, severity string) ([]storage.EscalationLevel, error) {
	rule, err := h.Store.GetRoutingRule(topic, severity)
	if err != nil {
		return nil, Temporary(err)
	}
	if rule == nil {
		return nil, nil
	}
	return rule.Levels, nil
}

func computePlacement(levels []storage.EscalationLevel, startedAt, now time.Time) schedulePlacement {
	if len(levels) == 0 {
		return schedulePlacement{Level: minEscalationLevel}
	}

	elapsed := now.Sub(startedAt)
	if elapsed < 0 {
		elapsed = 0
	}

	var cumulative time.Duration
	last := clampLevel(levels[len(levels)-1].Level)
	for i, item := range levels {
		level := clampLevel(item.Level)
		if item.Level >= maxEscalationLevel {
			return schedulePlacement{Level: maxEscalationLevel, HasSchedule: true}
		}
		lastLevel := i == len(levels)-1
		if item.DurationSeconds == nil || *item.DurationSeconds <= 0 || lastLevel {
			return schedulePlacement{Level: level, HasSchedule: true}
		}
		after := time.Duration(*item.DurationSeconds) * time.Second
		if elapsed < cumulative+after {
			return schedulePlacement{
				Level:            level,
				NextEscalationAt: startedAt.Add(cumulative + after),
				HasSchedule:      true,
			}
		}
		cumulative += after
	}
	return schedulePlacement{Level: last, HasSchedule: true}
}

func clampLevel(level int) int {
	if level < minEscalationLevel {
		return minEscalationLevel
	}
	if level > maxEscalationLevel {
		return maxEscalationLevel
	}
	return level
}

func applyPlacement(c *storage.Case, place schedulePlacement) {
	c.EscalationLevel = place.Level
	c.NextEscalationAt = place.NextEscalationAt
}

func intPtr(v int) *int { return &v }
