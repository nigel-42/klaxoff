package storage

import (
	"testing"
	"time"
)

func TestNativeDeliveryColumnsRoundTrip(t *testing.T) {
	store := openTestStore(t)
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)

	opened, err := store.OpenCase(Case{
		Source:     "src",
		Subject:    "subj",
		Topic:      "infra.storage",
		Severity:   "warning",
		StartedAt:  now,
		NoticeID:   "n-1",
		Time:       now.Add(-time.Minute),
		ReceivedAt: now,
		Title:      "Disk low",
		Body:       "disk6 is under 5%",
	})
	if err != nil {
		t.Fatal(err)
	}
	found, err := store.FindOpenCase("src", "subj")
	if err != nil {
		t.Fatal(err)
	}
	if found == nil || found.NoticeID != "n-1" || found.Title != "Disk low" || found.Body != "disk6 is under 5%" {
		t.Fatalf("case content = %#v", found)
	}
	if !found.Time.Equal(now.Add(-time.Minute)) || !found.ReceivedAt.Equal(now) {
		t.Fatalf("case times = %#v", found)
	}

	scheduled, err := store.AddScheduledMessage(ScheduledMessage{
		CaseID:  &opened.ID,
		DueAt:   now,
		Adapter: "slog",
		Target:  "ops",
		DeliveryContent: DeliveryContent{
			NoticeID:   "n-1",
			Source:     "src",
			Subject:    "subj",
			Topic:      "infra.storage",
			Severity:   "warning",
			Time:       now.Add(-time.Minute),
			ReceivedAt: now,
			Title:      "Disk low",
			Body:       "disk6 is under 5%",
			Kind:       KindNotice,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	due, err := store.ListDueScheduledMessages(now)
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 1 || due[0].NoticeID != "n-1" || due[0].Title != "Disk low" || due[0].Kind != KindNotice {
		t.Fatalf("scheduled content = %#v", due)
	}

	moved, err := store.MoveScheduledMessageToOutbox(scheduled.ID, now)
	if err != nil {
		t.Fatal(err)
	}
	if moved.NoticeID != "n-1" || moved.Body != "disk6 is under 5%" {
		t.Fatalf("outbox content = %#v", moved)
	}

	held, err := store.AddHeldMessage(HeldMessage{
		CaseID:       &opened.ID,
		Adapter:      "slog",
		Target:       "ops",
		WindowEndsAt: now.Add(time.Hour),
		HeldAt:       now,
		DeliveryContent: DeliveryContent{
			NoticeID: "n-2",
			Title:    "held title",
			Body:     "held body",
			Kind:     KindNotice,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	listed, err := store.ListHeldMessages()
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 || listed[0].ID != held.ID || listed[0].Title != "held title" {
		t.Fatalf("held content = %#v", listed)
	}

	cols, err := tableColumns(store.db, "scheduled_messages")
	if err != nil {
		t.Fatal(err)
	}
	for _, col := range cols {
		if col == "payload" || col == "extra" {
			t.Fatalf("scheduled_messages still has %s", col)
		}
	}
}
