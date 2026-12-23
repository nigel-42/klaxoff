package core

import (
	"testing"
	"time"

	"github.com/nigel-42/klaxoff/internal/storage"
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
	d10 := 600
	d20 := 1200
	d60 := 3600
	levels := []storage.EscalationLevel{
		{Level: 0, DurationSeconds: &d10},
		{Level: 1, DurationSeconds: &d20},
		{Level: 2, DurationSeconds: &d60},
	}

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
	second := 1
	levels := make([]storage.EscalationLevel, 300)
	for i := range levels {
		levels[i] = storage.EscalationLevel{Level: i, DurationSeconds: &second}
	}
	place := computePlacement(levels, started, started.Add(400*time.Second))
	if place.Level != 255 {
		t.Fatalf("clamped level = %d, want 255", place.Level)
	}
}

func TestComputePlacementBlankDurationStopsEscalation(t *testing.T) {
	started := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	levels := []storage.EscalationLevel{
		{Level: 0},
		{Level: 1, DurationSeconds: intPtr(60)},
	}
	place := computePlacement(levels, started, started.Add(time.Hour))
	if place.Level != 0 || !place.NextEscalationAt.IsZero() {
		t.Fatalf("blank duration placement = %#v", place)
	}
}
