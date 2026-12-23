package core

import (
	"context"
	"testing"
	"time"

	"github.com/nigel-42/klaxoff/internal/storage"
)

func TestMuteRuleOrderAndShapes(t *testing.T) {
	loc := time.UTC
	saturday := time.Date(2026, 12, 26, 12, 0, 0, 0, loc) // Saturday
	if !muteRuleMatches(storage.MuteRule{Days: []string{"sat", "sun"}}, saturday) {
		t.Fatal("weekend mute should match Saturday")
	}
	night := time.Date(2026, 12, 23, 23, 0, 0, 0, loc)
	if !muteRuleMatches(storage.MuteRule{StartTime: "22:00", EndTime: "07:00"}, night) {
		t.Fatal("overnight mute should match 23:00")
	}
	morning := time.Date(2026, 12, 23, 8, 0, 0, 0, loc)
	if muteRuleMatches(storage.MuteRule{StartTime: "22:00", EndTime: "07:00"}, morning) {
		t.Fatal("overnight mute should not match 08:00")
	}
	christmas := time.Date(2026, 12, 25, 9, 0, 0, 0, loc)
	if !muteRuleMatches(storage.MuteRule{Date: "12-25"}, christmas) {
		t.Fatal("date mute should match 12-25")
	}
	period := time.Date(2026, 12, 25, 10, 0, 0, 0, loc)
	if !muteRuleMatches(storage.MuteRule{FromAt: "2026-12-24T18:00", UntilAt: "2026-12-26T08:00"}, period) {
		t.Fatal("period mute should match inside the range")
	}
}

func TestMuteDropsScheduledMessageAndResolutionNotice(t *testing.T) {
	h, store := newTestHandler(t)
	if err := store.SetTimezone("UTC"); err != nil {
		t.Fatal(err)
	}
	repeat := 60
	addTopicRoutes(t, store, "infra.storage", storage.RoutingRule{
		Severity: "critical",
		Levels: []storage.EscalationLevel{{
			Level: 0,
			Targets: []storage.LevelTarget{{
				Adapter:          "slog",
				Target:           "ops",
				RepeatSeconds:    &repeat,
				ResolutionNotice: true,
				Mutes:            []storage.MuteRule{{Days: []string{"tue"}}},
			}},
		}},
	})

	notice := testNotify("n-1", "critical") // 2026-12-22 is Tuesday
	if err := h.Submit(context.Background(), notice); err != nil {
		t.Fatal(err)
	}
	due, err := store.ListDueScheduledMessages(notice.Time.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 0 {
		t.Fatalf("muted immediate send was scheduled: %#v", due)
	}
	pending, err := store.ListDueScheduledMessages(notice.Time.Add(2 * time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 || !pending[0].DueAt.Equal(notice.Time.Add(time.Minute)) {
		t.Fatalf("muted start should wait for next repeat: %#v", pending)
	}

	resolve := Notice{
		ID:      "r-1",
		Source:  notice.Source,
		Type:    TypeResolve,
		Subject: notice.Subject,
		Time:    notice.Time.Add(time.Minute),
	}
	if err := h.Submit(context.Background(), resolve); err != nil {
		t.Fatal(err)
	}
	due, err = store.ListDueScheduledMessages(resolve.Time.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	for _, msg := range due {
		if msg.ResolutionNotice {
			t.Fatalf("mute did not block resolution notice: %#v", due)
		}
	}
}

func TestMuteUsesStoredServerTimezone(t *testing.T) {
	h, store := newTestHandler(t)
	if err := store.SetTimezone("America/New_York"); err != nil {
		t.Fatal(err)
	}
	repeat := 60
	addTopicRoutes(t, store, "infra.storage", storage.RoutingRule{
		Severity: "critical",
		Levels: []storage.EscalationLevel{{
			Level: 0,
			Targets: []storage.LevelTarget{{
				Adapter:       "slog",
				Target:        "ops",
				RepeatSeconds: &repeat,
				Mutes:         []storage.MuteRule{{StartTime: "07:00", EndTime: "08:00"}},
			}},
		}},
	})
	notice := testNotify("n-1", "critical")
	notice.Time = time.Date(2026, 12, 22, 12, 30, 0, 0, time.UTC) // 07:30 in New York
	notice.ReceivedAt = notice.Time
	h.Now = func() time.Time { return notice.Time }
	if err := h.Submit(context.Background(), notice); err != nil {
		t.Fatal(err)
	}
	due, err := store.ListDueScheduledMessages(notice.Time.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 0 {
		t.Fatalf("timezone mute did not drop the send: %#v", due)
	}
}
