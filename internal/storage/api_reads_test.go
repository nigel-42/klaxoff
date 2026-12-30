package storage

import (
	"testing"
	"time"
)

func TestGetCaseLookupAndMissing(t *testing.T) {
	store := openTestStore(t)
	opened, err := store.OpenCase(Case{
		Source:          "src",
		Subject:         "disk",
		Topic:           "infra.storage",
		Severity:        "critical",
		EscalationLevel: 0,
		StartedAt:       time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC),
		NoticeID:        "n-1",
		Title:           "Disk",
		Body:            "low",
	})
	if err != nil {
		t.Fatal(err)
	}

	got, err := store.GetCase(opened.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.ID != opened.ID || got.Subject != "disk" {
		t.Fatalf("GetCase = %#v", got)
	}

	missing, err := store.GetCase(opened.ID + 99)
	if err != nil {
		t.Fatal(err)
	}
	if missing != nil {
		t.Fatalf("missing case = %#v, want nil", missing)
	}

	if err := store.RemoveCase(opened.ID); err != nil {
		t.Fatal(err)
	}
	closed, err := store.GetCase(opened.ID)
	if err != nil {
		t.Fatal(err)
	}
	if closed != nil {
		t.Fatalf("closed case = %#v, want nil", closed)
	}
}

func TestListScheduledHeldSourcesAndAckSources(t *testing.T) {
	store := openTestStore(t)

	scheduled, err := store.ListScheduledMessages()
	if err != nil {
		t.Fatal(err)
	}
	if len(scheduled) != 0 {
		t.Fatalf("fresh scheduled = %#v, want empty", scheduled)
	}
	held, err := store.ListHeldMessagesForCase(1)
	if err != nil {
		t.Fatal(err)
	}
	if len(held) != 0 {
		t.Fatalf("fresh held = %#v, want empty", held)
	}
	sources, err := store.ListAllSources()
	if err != nil {
		t.Fatal(err)
	}
	if len(sources) != 0 {
		t.Fatalf("fresh sources = %#v, want empty", sources)
	}
	acks, err := store.ListAllAckSources()
	if err != nil {
		t.Fatal(err)
	}
	if len(acks) != 0 {
		t.Fatalf("fresh ack sources = %#v, want empty", acks)
	}

	opened, err := store.OpenCase(Case{
		Source: "src", Subject: "disk", Topic: "infra.storage", Severity: "critical",
		StartedAt: time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	due := time.Date(2026, 12, 20, 13, 0, 0, 0, time.UTC)
	if _, err := store.AddScheduledMessage(ScheduledMessage{
		CaseID:  &opened.ID,
		DueAt:   due,
		Adapter: "slog",
		Target:  "ops",
		DeliveryContent: DeliveryContent{
			NoticeID: "n-1", Source: "src", Subject: "disk", Topic: "infra.storage",
			Severity: "critical", Title: "Disk", Body: "low",
		},
	}); err != nil {
		t.Fatal(err)
	}
	listed, err := store.ListScheduledMessages()
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 || listed[0].Target != "ops" {
		t.Fatalf("ListScheduledMessages = %#v", listed)
	}

	if _, err := store.AddHeldMessage(HeldMessage{
		CaseID:       &opened.ID,
		Adapter:      "slog",
		Target:       "ops",
		WindowEndsAt: due,
		HeldAt:       due.Add(-time.Minute),
		DeliveryContent: DeliveryContent{
			NoticeID: "n-1", Source: "src", Subject: "disk", Topic: "infra.storage",
			Severity: "critical", Title: "Disk", Body: "low",
		},
	}); err != nil {
		t.Fatal(err)
	}
	heldForCase, err := store.ListHeldMessagesForCase(opened.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(heldForCase) != 1 || heldForCase[0].Target != "ops" {
		t.Fatalf("ListHeldMessagesForCase = %#v", heldForCase)
	}

	if err := seedSources(store, "http", "src-b", "src-a"); err != nil {
		t.Fatal(err)
	}
	if err := seedSources(store, "http-ack", "src-c"); err != nil {
		t.Fatal(err)
	}
	allSources, err := store.ListAllSources()
	if err != nil {
		t.Fatal(err)
	}
	if len(allSources) != 3 || allSources[0] != (Source{Adapter: "http", Name: "src-a"}) {
		t.Fatalf("ListAllSources = %#v", allSources)
	}

	if err := seedAcks(store, "http-ack", "mail", "chat"); err != nil {
		t.Fatal(err)
	}
	allAcks, err := store.ListAllAckSources()
	if err != nil {
		t.Fatal(err)
	}
	if len(allAcks) != 2 || allAcks[0] != (AckSource{Adapter: "http-ack", Name: "chat"}) {
		t.Fatalf("ListAllAckSources = %#v", allAcks)
	}
}

func TestQueryInputAndOutputLogPages(t *testing.T) {
	store := openTestStore(t)
	t0 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	t1 := t0.Add(time.Hour)
	t2 := t0.Add(2 * time.Hour)

	first, err := store.AppendInputLog(InputLogEntry{ReceivedAt: t0, Payload: "one"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.AppendInputLog(InputLogEntry{ReceivedAt: t1, Payload: "two"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendInputLog(InputLogEntry{ReceivedAt: t2, Payload: "three"}); err != nil {
		t.Fatal(err)
	}

	empty, err := store.QueryInputLog(InputLogQuery{AfterID: 100})
	if err != nil {
		t.Fatal(err)
	}
	if len(empty) != 0 {
		t.Fatalf("empty input page = %#v", empty)
	}

	page, err := store.ReadInputLogPage(0, 2, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(page) != 2 || page[0].ID != first.ID || page[1].ID != second.ID {
		t.Fatalf("input page = %#v", page)
	}

	after, err := store.QueryInputLog(InputLogQuery{AfterID: first.ID, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != 2 || after[0].Payload != "two" {
		t.Fatalf("after_id page = %#v", after)
	}

	since := t1
	until := t1
	window, err := store.QueryInputLog(InputLogQuery{Since: &since, Until: &until, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(window) != 1 || window[0].Payload != "two" {
		t.Fatalf("since/until page = %#v", window)
	}

	caseA := int64(7)
	caseB := int64(8)
	if _, err := store.AppendOutputLog(OutputLogEntry{RecordedAt: t0, CaseID: &caseA, Target: "slog/ops", Result: "sent"}); err != nil {
		t.Fatal(err)
	}
	failed, err := store.AppendOutputLog(OutputLogEntry{RecordedAt: t1, CaseID: &caseB, Target: "slog/ops", Result: "failed"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendOutputLog(OutputLogEntry{RecordedAt: t2, CaseID: &caseA, Target: "slog/file", Result: "sent"}); err != nil {
		t.Fatal(err)
	}

	outPage, err := store.ReadOutputLogPage(0, 10, nil, nil, &caseA, "slog/ops", "sent")
	if err != nil {
		t.Fatal(err)
	}
	if len(outPage) != 1 || outPage[0].Target != "slog/ops" || outPage[0].Result != "sent" {
		t.Fatalf("filtered output page = %#v", outPage)
	}

	failedPage, err := store.QueryOutputLog(OutputLogQuery{Result: "failed", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(failedPage) != 1 || failedPage[0].ID != failed.ID {
		t.Fatalf("failed output page = %#v", failedPage)
	}

	fresh, err := store.QueryOutputLog(OutputLogQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if len(fresh) != 3 {
		t.Fatalf("default output page = %#v", fresh)
	}
}

func TestSchemaVersionStaysOneAfterAPIReads(t *testing.T) {
	store := openTestStore(t)
	version, err := store.SchemaVersion()
	if err != nil {
		t.Fatal(err)
	}
	if version != 1 {
		t.Fatalf("schema version = %d, want 1", version)
	}
}

func seedSources(store *Store, kind string, names ...string) error {
	for _, name := range names {
		if _, err := store.EnsureKindRow(RowTableSources, kind, name); err != nil {
			return err
		}
	}
	return nil
}

func seedAcks(store *Store, kind string, names ...string) error {
	for _, name := range names {
		if _, err := store.EnsureKindRow(RowTableAckSources, kind, name); err != nil {
			return err
		}
	}
	return nil
}
