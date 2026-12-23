package core

import (
	"encoding/json"
	"time"

	"github.com/nigel-42/klaxoff/internal/storage"
)

const (
	minEscalationLevel = 0
	maxEscalationLevel = 255
)

// interimSchedule is the minimum read from the existing topic escalation JSON
// until #11 defines the full schedule configuration. levels[i].after is the
// time from case open until the case moves to the next level.
type interimSchedule struct {
	OneTime bool           `json:"one_time"`
	Levels  []interimLevel `json:"levels"`
}

type interimLevel struct {
	After string `json:"after"`
}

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

func (h *Handler) readScheduleLevels(topic, severity string) ([]interimLevel, error) {
	cfg, err := h.Store.GetTopicConfig(topic)
	if err != nil {
		return nil, Temporary(err)
	}
	if cfg == nil {
		return nil, nil
	}
	raw, ok := cfg.Escalations[severity]
	if !ok || raw == "" {
		return nil, nil
	}
	var setting interimSchedule
	if err := json.Unmarshal([]byte(raw), &setting); err != nil {
		return nil, nil
	}
	return setting.Levels, nil
}

func computePlacement(levels []interimLevel, startedAt, now time.Time) schedulePlacement {
	if len(levels) == 0 {
		return schedulePlacement{Level: minEscalationLevel}
	}

	elapsed := now.Sub(startedAt)
	if elapsed < 0 {
		elapsed = 0
	}

	var cumulative time.Duration
	last := clampLevel(len(levels) - 1)
	for i, item := range levels {
		level := clampLevel(i)
		if i >= maxEscalationLevel {
			return schedulePlacement{Level: maxEscalationLevel, HasSchedule: true}
		}
		after, err := time.ParseDuration(item.After)
		lastLevel := i == len(levels)-1
		if err != nil || after <= 0 || lastLevel {
			return schedulePlacement{Level: level, HasSchedule: true}
		}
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
