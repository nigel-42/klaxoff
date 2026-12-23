package core

import (
	"testing"
	"time"
)

func TestComputePlacementNoScheduleStaysOnLevelZero(t *testing.T) {
	started := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	place := computePlacement(nil, started, started.Add(2*time.Hour))
	if place.Level != 0 || place.HasSchedule || !place.NextEscalationAt.IsZero() {
		t.Fatalf("no schedule placement = %#v", place)
	}
}

func TestComputePlacementUsesElapsedTime(t *testing.T) {
	started := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	levels := []interimLevel{{After: "10m"}, {After: "20m"}, {After: "1h"}}

	atOpen := computePlacement(levels, started, started)
	if atOpen.Level != 0 || !atOpen.NextEscalationAt.Equal(started.Add(10*time.Minute)) {
		t.Fatalf("open placement = %#v", atOpen)
	}

	later := computePlacement(levels, started, started.Add(15*time.Minute))
	if later.Level != 1 || !later.NextEscalationAt.Equal(started.Add(30*time.Minute)) {
		t.Fatalf("elapsed placement = %#v", later)
	}

	last := computePlacement(levels, started, started.Add(2*time.Hour))
	if last.Level != 2 || !last.NextEscalationAt.IsZero() {
		t.Fatalf("last level placement = %#v", last)
	}
}

func TestComputePlacementClampsToLevel255(t *testing.T) {
	started := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	levels := make([]interimLevel, 300)
	for i := range levels {
		levels[i] = interimLevel{After: "1s"}
	}
	place := computePlacement(levels, started, started.Add(400*time.Second))
	if place.Level != 255 {
		t.Fatalf("clamped level = %d, want 255", place.Level)
	}
}
