package storage

import (
	"context"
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

func TestPublishSourcesReplacesAdapterList(t *testing.T) {
	store := openTestStore(t)
	ctx := context.Background()
	if err := store.PublishSources(ctx, "http", []string{"src-b", "src-a", "src-a"}); err != nil {
		t.Fatal(err)
	}
	got, err := store.ListSources("http")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != "src-a" || got[1] != "src-b" {
		t.Fatalf("sources = %#v", got)
	}
	if err := store.PublishSources(ctx, "http", []string{"src-c"}); err != nil {
		t.Fatal(err)
	}
	got, err = store.ListSources("http")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != "src-c" {
		t.Fatalf("replaced sources = %#v", got)
	}
}

func TestPublishTargetsDropsRemovedTargetWorkAndDeath(t *testing.T) {
	store := openTestStore(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 23, 13, 0, 0, 0, time.UTC)

	if err := store.PublishTargets(ctx, "slog", []string{"ops", "file"}); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkTargetDead("slog", "file"); err != nil {
		t.Fatal(err)
	}
	opened, err := store.OpenCase(Case{Source: "src", Subject: "subj", Severity: "warning", StartedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddScheduledMessage(ScheduledMessage{
		CaseID: &opened.ID, DueAt: now, Adapter: "slog", Target: "file", Title: "pending",
	}); err != nil {
		t.Fatal(err)
	}
	keep, err := store.AddScheduledMessage(ScheduledMessage{
		CaseID: &opened.ID, DueAt: now, Adapter: "slog", Target: "ops", Title: "keep",
	})
	if err != nil {
		t.Fatal(err)
	}
	moved, err := store.MoveScheduledMessageToOutbox(keep.ID, now)
	if err != nil {
		t.Fatal(err)
	}
	fileOut, err := store.AddScheduledMessage(ScheduledMessage{
		DueAt: now, Adapter: "slog", Target: "file", Title: "outbox",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.MoveScheduledMessageToOutbox(fileOut.ID, now); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddHeldMessage(HeldMessage{
		Adapter: "slog", Target: "file", WindowEndsAt: now.Add(time.Hour), HeldAt: now, Title: "held",
	}); err != nil {
		t.Fatal(err)
	}

	if err := store.PublishTargets(ctx, "slog", []string{"ops"}); err != nil {
		t.Fatal(err)
	}

	removed, err := store.GetTarget("slog", "file")
	if err != nil {
		t.Fatal(err)
	}
	if removed != nil {
		t.Fatalf("removed target still stored: %#v", removed)
	}
	kept, err := store.GetTarget("slog", "ops")
	if err != nil {
		t.Fatal(err)
	}
	if kept == nil {
		t.Fatal("kept target missing")
	}
	scheduled, err := store.ListScheduledMessagesForTarget("slog", "file")
	if err != nil {
		t.Fatal(err)
	}
	if len(scheduled) != 0 {
		t.Fatalf("removed target scheduled = %#v", scheduled)
	}
	outbox, err := store.ListOutboxEntries()
	if err != nil {
		t.Fatal(err)
	}
	if len(outbox) != 1 || outbox[0].ID != moved.ID {
		t.Fatalf("outbox after target removal = %#v", outbox)
	}
	held, err := store.ListHeldMessagesForTarget("slog", "file")
	if err != nil {
		t.Fatal(err)
	}
	if len(held) != 0 {
		t.Fatalf("removed target held = %#v", held)
	}

	if err := store.PublishTargets(ctx, "slog", []string{"ops", "file"}); err != nil {
		t.Fatal(err)
	}
	readded, err := store.GetTarget("slog", "file")
	if err != nil {
		t.Fatal(err)
	}
	if readded == nil || readded.Dead {
		t.Fatalf("re-added target = %#v, want alive", readded)
	}
}
