package core

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/nigel-42/klaxoff/internal/storage"
)

func TestNewNotifyOpensCaseAndQueuesSend(t *testing.T) {
	h, store := newTestHandler(t)
	notice := testNotify("n-1", "critical")

	if err := h.Submit(context.Background(), notice); err != nil {
		t.Fatalf("Submit: %v", err)
	}

	opened, err := store.FindOpenCase(notice.Source, notice.Subject)
	if err != nil {
		t.Fatal(err)
	}
	if opened == nil {
		t.Fatal("expected a new case")
	}
	if opened.Severity != "critical" {
		t.Fatalf("stored severity = %q, want critical", opened.Severity)
	}

	due, err := store.ListDueScheduledMessages(notice.Time.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 1 {
		t.Fatalf("scheduled count = %d, want 1", len(due))
	}
	if due[0].CaseID == nil || *due[0].CaseID != opened.ID {
		t.Fatalf("scheduled case = %#v", due[0].CaseID)
	}

	logs, err := store.ReadInputLog()
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) != 1 {
		t.Fatalf("input log count = %d, want 1", len(logs))
	}
}

func TestRepeatLeavesOpenCaseUnchanged(t *testing.T) {
	h, store := newTestHandler(t)
	first := testNotify("n-1", "warning")
	if err := h.Submit(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	opened, err := store.FindOpenCase(first.Source, first.Subject)
	if err != nil {
		t.Fatal(err)
	}

	repeat := testNotify("n-2", "critical")
	repeat.Time = first.Time.Add(time.Minute)
	if err := h.Submit(context.Background(), repeat); err != nil {
		t.Fatal(err)
	}

	after, err := store.FindOpenCase(first.Source, first.Subject)
	if err != nil {
		t.Fatal(err)
	}
	if after == nil || after.ID != opened.ID || after.Severity != "warning" {
		t.Fatalf("case after repeat = %#v, want unchanged warning case", after)
	}

	due, err := store.ListDueScheduledMessages(repeat.Time.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 1 {
		t.Fatalf("repeat queued another send: %#v", due)
	}

	logs, err := store.ReadInputLog()
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) != 2 {
		t.Fatalf("input log count = %d, want 2", len(logs))
	}
}

func TestOneTimeNoticeQueuesSendAndWritesNoCase(t *testing.T) {
	h, store := newTestHandler(t)
	if err := store.AddTopic(storage.TopicConfig{
		Topic:         "wife.chores",
		Configuration: "{}",
		Escalations: map[string]string{
			"info":     `{"one_time":true}`,
			"critical": `{"one_time":false}`,
		},
		AckLimits: "{}",
	}); err != nil {
		t.Fatal(err)
	}

	info := testNotify("n-info", "info")
	info.Topic = "wife.chores"
	info.Subject = "dishes"
	if err := h.Submit(context.Background(), info); err != nil {
		t.Fatal(err)
	}
	found, err := store.FindOpenCase(info.Source, info.Subject)
	if err != nil {
		t.Fatal(err)
	}
	if found != nil {
		t.Fatalf("one-time notice wrote a case: %#v", found)
	}
	due, err := store.ListDueScheduledMessages(info.Time.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 1 || due[0].CaseID != nil {
		t.Fatalf("one-time scheduled = %#v", due)
	}

	critical := testNotify("n-crit", "critical")
	critical.Topic = "wife.chores"
	critical.Subject = "oven"
	if err := h.Submit(context.Background(), critical); err != nil {
		t.Fatal(err)
	}
	opened, err := store.FindOpenCase(critical.Source, critical.Subject)
	if err != nil {
		t.Fatal(err)
	}
	if opened == nil {
		t.Fatal("critical on the same topic should open a case")
	}
}

func TestUnconfiguredTopicSeverityIsTreatedAsCase(t *testing.T) {
	h, store := newTestHandler(t)
	notice := testNotify("n-1", "info")
	notice.Topic = "unknown.topic"
	if err := h.Submit(context.Background(), notice); err != nil {
		t.Fatal(err)
	}
	found, err := store.FindOpenCase(notice.Source, notice.Subject)
	if err != nil {
		t.Fatal(err)
	}
	if found == nil {
		t.Fatal("unconfigured topic/severity should open a case")
	}

	if err := store.AddTopic(storage.TopicConfig{
		Topic:         "partial.topic",
		Configuration: "{}",
		Escalations:   map[string]string{"info": `{"one_time":true}`},
		AckLimits:     "{}",
	}); err != nil {
		t.Fatal(err)
	}
	other := testNotify("n-2", "warning")
	other.Topic = "partial.topic"
	other.Subject = "other"
	if err := h.Submit(context.Background(), other); err != nil {
		t.Fatal(err)
	}
	found, err = store.FindOpenCase(other.Source, other.Subject)
	if err != nil {
		t.Fatal(err)
	}
	if found == nil {
		t.Fatal("unconfigured severity on a known topic should open a case")
	}
}

func TestResolveClosesCaseAndClearsPending(t *testing.T) {
	h, store := newTestHandler(t)
	notice := testNotify("n-1", "critical")
	if err := h.Submit(context.Background(), notice); err != nil {
		t.Fatal(err)
	}
	dueBefore, err := store.ListDueScheduledMessages(notice.Time.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if len(dueBefore) != 1 {
		t.Fatalf("scheduled before resolve = %#v", dueBefore)
	}
	if _, err := store.MoveScheduledMessageToOutbox(dueBefore[0].ID, notice.Time); err != nil {
		t.Fatal(err)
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

	found, err := store.FindOpenCase(notice.Source, notice.Subject)
	if err != nil {
		t.Fatal(err)
	}
	if found != nil {
		t.Fatalf("case still open: %#v", found)
	}
	due, err := store.ListDueScheduledMessages(resolve.Time.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 0 {
		t.Fatalf("pending scheduled messages remain: %#v", due)
	}
	outbox, err := store.ListDueOutboxEntries(resolve.Time.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if len(outbox) != 0 {
		t.Fatalf("pending outbox entries remain: %#v", outbox)
	}
}

func TestResolveWithNoCaseIsRecordedAndIgnored(t *testing.T) {
	h, store := newTestHandler(t)
	resolve := Notice{
		ID:      "r-1",
		Source:  "src",
		Type:    TypeResolve,
		Subject: "missing",
		Time:    time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC),
	}
	if err := h.Submit(context.Background(), resolve); err != nil {
		t.Fatal(err)
	}
	logs, err := store.ReadInputLog()
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) != 1 {
		t.Fatalf("input log count = %d, want 1", len(logs))
	}
	cases, err := store.ListOpenCases()
	if err != nil {
		t.Fatal(err)
	}
	if len(cases) != 0 {
		t.Fatalf("resolve with no case opened %#v", cases)
	}
}

func TestSubmitReturnsWithoutErrorOnlyAfterSave(t *testing.T) {
	h, store := newTestHandler(t)
	notice := testNotify("n-1", "critical")
	notice.ID = ""
	err := h.Submit(context.Background(), notice)
	if !IsInvalid(err) {
		t.Fatalf("invalid notice err = %v", err)
	}

	badSeverity := testNotify("n-bad", "fatal")
	err = h.Submit(context.Background(), badSeverity)
	if !IsInvalid(err) {
		t.Fatalf("invalid severity err = %v", err)
	}
	logs, err := store.ReadInputLog()
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) != 0 {
		t.Fatal("invalid notice was saved")
	}

	h.Store = failSaveStore{Storage: store}
	valid := testNotify("n-2", "critical")
	err = h.Submit(context.Background(), valid)
	if err == nil {
		t.Fatal("Submit returned nil after the save failed")
	}
	if !IsTemporary(err) {
		t.Fatalf("save failure err = %v, want temporary", err)
	}
	logs, err = store.ReadInputLog()
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) != 0 {
		t.Fatal("failed save wrote an input log entry")
	}
}

type failSaveStore struct {
	storage.Storage
}

func (f failSaveStore) SaveIncomingNotice(write storage.IncomingNoticeWrite) error {
	return errSaveFailed
}

var errSaveFailed = errString("disk full")

type errString string

func (e errString) Error() string { return string(e) }

func newTestHandler(t *testing.T) (*Handler, *storage.Store) {
	t.Helper()
	store, err := storage.Open(filepath.Join(t.TempDir(), "klaxoff.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	return &Handler{Store: store, Now: func() time.Time { return now }}, store
}

func testNotify(id, severity string) Notice {
	return Notice{
		ID:       id,
		Source:   "https://status.example/hypervisor1",
		Type:     TypeNotify,
		Subject:  "hypervisor1/disk6/low-space",
		Time:     time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC),
		Topic:    "infra.storage",
		Severity: severity,
		Data:     NoticeData{Title: "Disk", Body: "low"},
	}
}
