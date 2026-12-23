package storage

import (
	"testing"
	"time"
)

func TestCaseAcksAndHeldMessages(t *testing.T) {
	store := openTestStore(t)
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	opened, err := store.OpenCase(Case{
		Source:    "src",
		Subject:   "subj",
		Topic:     "infra.storage",
		Severity:  "warning",
		StartedAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := store.SaveCaseAck(CaseAck{
		CaseID:  opened.ID,
		Adapter: "smtp",
		Target:  "will",
		AckedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	ack, err := store.GetCaseAck(opened.ID, "smtp", "will")
	if err != nil {
		t.Fatal(err)
	}
	if ack == nil || !ack.AckedAt.Equal(now) {
		t.Fatalf("GetCaseAck = %#v", ack)
	}

	held, err := store.AddHeldMessage(HeldMessage{
		CaseID:       &opened.ID,
		Adapter:      "smtp",
		Target:       "will",
		Title:        "held-1",
		WindowEndsAt: now.Add(time.Hour),
		HeldAt:       now,
	})
	if err != nil {
		t.Fatal(err)
	}
	listed, err := store.ListHeldMessagesForTarget("smtp", "will")
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 || listed[0].ID != held.ID {
		t.Fatalf("held messages = %#v", listed)
	}

	if err := store.RemoveCase(opened.ID); err != nil {
		t.Fatal(err)
	}
	acks, err := store.ListCaseAcks(opened.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(acks) != 0 {
		t.Fatalf("acks remained after case close: %#v", acks)
	}
	listed, err = store.ListHeldMessages()
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 0 {
		t.Fatalf("held messages remained after case close: %#v", listed)
	}
}
