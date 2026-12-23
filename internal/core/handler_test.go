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
	seedCaseRoute(t, store, "infra.storage", "critical")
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
	if opened.NoticeID != notice.ID || opened.Title != "Disk" || opened.Body != "low" {
		t.Fatalf("stored case content = %#v", opened)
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
	if due[0].NoticeID != notice.ID || due[0].Title != "Disk" || due[0].Body != "low" {
		t.Fatalf("scheduled content = %#v", due[0])
	}

	logs, err := store.ReadInputLog()
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) != 1 {
		t.Fatalf("input log count = %d, want 1", len(logs))
	}
}

func TestUnflaggedLowerOrEqualRepeatStopsAfterInputLog(t *testing.T) {
	h, store := newTestHandler(t)
	addTopicRoutes(t, store, "infra.storage", storage.RoutingRule{
		Severity: "info",
		OneTime:  true,
		Levels:   []storage.EscalationLevel{{Level: 0}},
	}, storage.RoutingRule{
		Severity: "warning",
		Levels:   []storage.EscalationLevel{{Level: 0, Targets: []storage.LevelTarget{repeatTarget()}}},
	})

	first := testNotify("n-1", "warning")
	if err := h.Submit(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	opened, err := store.FindOpenCase(first.Source, first.Subject)
	if err != nil {
		t.Fatal(err)
	}

	for _, severity := range []string{"warning", "info"} {
		repeat := testNotify("n-"+severity, severity)
		repeat.Time = first.Time.Add(time.Minute)
		if err := h.Submit(context.Background(), repeat); err != nil {
			t.Fatal(err)
		}
	}

	after, err := store.FindOpenCase(first.Source, first.Subject)
	if err != nil {
		t.Fatal(err)
	}
	if after == nil || after.ID != opened.ID || after.Severity != "warning" {
		t.Fatalf("case after unflagged repeat = %#v, want unchanged warning case", after)
	}
	if !after.StartedAt.Equal(opened.StartedAt) {
		t.Fatalf("StartedAt changed: %v -> %v", opened.StartedAt, after.StartedAt)
	}

	due, err := store.ListDueScheduledMessages(first.Time.Add(2 * time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 1 {
		t.Fatalf("unflagged repeat queued another send: %#v", due)
	}

	logs, err := store.ReadInputLog()
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) != 3 {
		t.Fatalf("input log count = %d, want 3", len(logs))
	}
}

func TestHigherSeverityRaisesOpenCase(t *testing.T) {
	h, store := newTestHandler(t)
	seedCaseRoute(t, store, "infra.storage", "warning", "critical")
	first := testNotify("n-1", "warning")
	if err := h.Submit(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	opened, err := store.FindOpenCase(first.Source, first.Subject)
	if err != nil {
		t.Fatal(err)
	}

	raise := testNotify("n-2", "critical")
	raise.Time = first.Time.Add(-time.Hour) // notify time must not decide the change
	if err := h.Submit(context.Background(), raise); err != nil {
		t.Fatal(err)
	}

	after, err := store.FindOpenCase(first.Source, first.Subject)
	if err != nil {
		t.Fatal(err)
	}
	if after == nil || after.ID != opened.ID || after.Severity != "critical" {
		t.Fatalf("case after raise = %#v, want critical", after)
	}
	if !after.StartedAt.Equal(opened.StartedAt) {
		t.Fatalf("StartedAt changed on raise: %v -> %v", opened.StartedAt, after.StartedAt)
	}
}

func TestSeverityDecreaseLowersOnlyWhenLower(t *testing.T) {
	h, store := newTestHandler(t)
	seedCaseRoute(t, store, "infra.storage", "error", "warning")
	first := testNotify("n-1", "error")
	if err := h.Submit(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	opened, err := store.FindOpenCase(first.Source, first.Subject)
	if err != nil {
		t.Fatal(err)
	}

	same := testNotify("n-2", "error")
	same.SeverityDecrease = true
	if err := h.Submit(context.Background(), same); err != nil {
		t.Fatal(err)
	}
	after, err := store.FindOpenCase(first.Source, first.Subject)
	if err != nil {
		t.Fatal(err)
	}
	if after == nil || after.Severity != "error" {
		t.Fatalf("flagged equal severity changed case: %#v", after)
	}

	lower := testNotify("n-3", "warning")
	lower.SeverityDecrease = true
	lower.Time = first.Time.Add(-time.Hour)
	if err := h.Submit(context.Background(), lower); err != nil {
		t.Fatal(err)
	}
	after, err = store.FindOpenCase(first.Source, first.Subject)
	if err != nil {
		t.Fatal(err)
	}
	if after == nil || after.ID != opened.ID || after.Severity != "warning" {
		t.Fatalf("case after flagged lower = %#v, want warning", after)
	}
	if !after.StartedAt.Equal(opened.StartedAt) {
		t.Fatalf("StartedAt changed on lower: %v -> %v", opened.StartedAt, after.StartedAt)
	}
}

func TestFlaggedNotifyOpensCaseWhenNoneOpen(t *testing.T) {
	h, store := newTestHandler(t)
	seedCaseRoute(t, store, "infra.storage", "info")
	notice := testNotify("n-1", "info")
	notice.SeverityDecrease = true
	if err := h.Submit(context.Background(), notice); err != nil {
		t.Fatal(err)
	}
	opened, err := store.FindOpenCase(notice.Source, notice.Subject)
	if err != nil {
		t.Fatal(err)
	}
	if opened == nil || opened.Severity != "info" {
		t.Fatalf("flagged notify with no case = %#v, want info case", opened)
	}
}

func TestOpenCaseWithoutScheduleStaysOnLevelZero(t *testing.T) {
	h, store := newTestHandler(t)
	seedCaseRoute(t, store, "infra.storage", "critical")
	notice := testNotify("n-1", "critical")
	if err := h.Submit(context.Background(), notice); err != nil {
		t.Fatal(err)
	}
	opened, err := store.FindOpenCase(notice.Source, notice.Subject)
	if err != nil {
		t.Fatal(err)
	}
	if opened == nil || opened.EscalationLevel != 0 {
		t.Fatalf("unscheduled case = %#v, want level 0", opened)
	}
}

func TestSeverityChangeRestartsScheduleAndLeavesOutbox(t *testing.T) {
	h, store := newTestHandler(t)
	d10, d20, d5, d15 := 600, 1200, 300, 900
	addTopicRoutes(t, store, "infra.storage", storage.RoutingRule{
		Severity: "warning",
		Levels: []storage.EscalationLevel{
			{Level: 0, DurationSeconds: &d10, Targets: []storage.LevelTarget{repeatTarget()}},
			{Level: 1, DurationSeconds: &d20, Targets: []storage.LevelTarget{repeatTarget()}},
		},
	}, storage.RoutingRule{
		Severity: "critical",
		Levels: []storage.EscalationLevel{
			{Level: 0, DurationSeconds: &d5, Targets: []storage.LevelTarget{repeatTarget()}},
			{Level: 1, DurationSeconds: &d15, Targets: []storage.LevelTarget{repeatTarget()}},
		},
	})

	first := testNotify("n-1", "warning")
	if err := h.Submit(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	opened, err := store.FindOpenCase(first.Source, first.Subject)
	if err != nil {
		t.Fatal(err)
	}
	if opened == nil || opened.EscalationLevel != 0 {
		t.Fatalf("opened case = %#v", opened)
	}

	due, err := store.ListDueScheduledMessages(first.Time.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 1 {
		t.Fatalf("scheduled after open = %#v", due)
	}
	if _, err := store.MoveScheduledMessageToOutbox(due[0].ID, first.Time); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddScheduledMessage(storage.ScheduledMessage{
		CaseID:  &opened.ID,
		DueAt:   first.Time.Add(time.Minute),
		Title: "pending-repeat",
	}); err != nil {
		t.Fatal(err)
	}

	h.Now = func() time.Time { return first.Time.Add(12 * time.Minute) }
	raise := testNotify("n-2", "critical")
	raise.ReceivedAt = first.Time.Add(12 * time.Minute)
	if err := h.Submit(context.Background(), raise); err != nil {
		t.Fatal(err)
	}

	after, err := store.FindOpenCase(first.Source, first.Subject)
	if err != nil {
		t.Fatal(err)
	}
	if after == nil || after.Severity != "critical" || after.EscalationLevel != 1 {
		t.Fatalf("case after raise = %#v, want critical on level 1", after)
	}
	if !after.StartedAt.Equal(opened.StartedAt) {
		t.Fatalf("StartedAt changed: %v -> %v", opened.StartedAt, after.StartedAt)
	}

	pending, err := store.ListDueScheduledMessages(raise.ReceivedAt.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 || pending[0].Title == "pending-repeat" {
		t.Fatalf("scheduled after severity change = %#v, want the immediate new send", pending)
	}
	outbox, err := store.ListDueOutboxEntries(raise.ReceivedAt.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if len(outbox) != 1 {
		t.Fatalf("outbox after severity change = %#v, want the earlier send left alone", outbox)
	}
}

func TestDeadAdapterCriticalRaisesOpenWarningCase(t *testing.T) {
	h, store := newTestHandler(t)
	seedCaseRoute(t, store, AdapterFailureTopic(DirectionInfluent, "http"), "warning", "critical")
	warning := AdapterFailureNotice(DirectionInfluent, "http", SeverityWarning, "failed", "panic")
	if err := h.Submit(context.Background(), warning); err != nil {
		t.Fatal(err)
	}
	opened, err := store.FindOpenCase(warning.Source, warning.Subject)
	if err != nil {
		t.Fatal(err)
	}
	if opened == nil || opened.Severity != "warning" {
		t.Fatalf("failure case = %#v", opened)
	}

	dead := AdapterFailureNotice(DirectionInfluent, "http", SeverityCritical, "dead", "stopped")
	if err := h.Submit(context.Background(), dead); err != nil {
		t.Fatal(err)
	}
	after, err := store.FindOpenCase(warning.Source, warning.Subject)
	if err != nil {
		t.Fatal(err)
	}
	if after == nil || after.ID != opened.ID || after.Severity != "critical" {
		t.Fatalf("dead adapter case = %#v, want raised critical", after)
	}
	if !after.StartedAt.Equal(opened.StartedAt) {
		t.Fatalf("StartedAt changed on adapter raise: %v -> %v", opened.StartedAt, after.StartedAt)
	}
}

func TestOneTimeNoticeQueuesSendAndWritesNoCase(t *testing.T) {
	h, store := newTestHandler(t)
	addTopicRoutes(t, store, "wife.chores", storage.RoutingRule{
		Severity: "info",
		OneTime:  true,
		Levels:   []storage.EscalationLevel{{Level: 0, Targets: []storage.LevelTarget{{Adapter: "slog", Target: "ops"}}}},
	}, storage.RoutingRule{
		Severity: "critical",
		Levels:   []storage.EscalationLevel{{Level: 0, Targets: []storage.LevelTarget{repeatTarget()}}},
	})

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

func TestOneTimeRouteClosesOpenCaseAfterEarlyExit(t *testing.T) {
	h, store := newTestHandler(t)
	addTopicRoutes(t, store, "infra.storage", storage.RoutingRule{
		Severity: "info",
		OneTime:  true,
		Levels:   []storage.EscalationLevel{{Level: 0, Targets: []storage.LevelTarget{{Adapter: "slog", Target: "ops"}}}},
	}, storage.RoutingRule{
		Severity: "warning",
		Levels:   []storage.EscalationLevel{{Level: 0, Targets: []storage.LevelTarget{repeatTarget()}}},
	}, storage.RoutingRule{
		Severity: "critical",
		OneTime:  true,
		Levels:   []storage.EscalationLevel{{Level: 0, Targets: []storage.LevelTarget{{Adapter: "slog", Target: "ops"}}}},
	})

	first := testNotify("n-1", "warning")
	if err := h.Submit(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	opened, err := store.FindOpenCase(first.Source, first.Subject)
	if err != nil {
		t.Fatal(err)
	}
	if opened == nil {
		t.Fatal("expected an open warning case")
	}
	if _, err := store.AddScheduledMessage(storage.ScheduledMessage{
		CaseID:  &opened.ID,
		DueAt:   first.Time,
		Title: "pending-repeat",
	}); err != nil {
		t.Fatal(err)
	}
	dueBefore, err := store.ListDueScheduledMessages(first.Time.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if len(dueBefore) != 2 {
		t.Fatalf("scheduled before one-time close = %#v", dueBefore)
	}
	if _, err := store.MoveScheduledMessageToOutbox(dueBefore[0].ID, first.Time); err != nil {
		t.Fatal(err)
	}

	// Unflagged lower one-time notify must stop at the early exit and leave the case.
	early := testNotify("n-early", "info")
	if err := h.Submit(context.Background(), early); err != nil {
		t.Fatal(err)
	}
	still, err := store.FindOpenCase(first.Source, first.Subject)
	if err != nil {
		t.Fatal(err)
	}
	if still == nil || still.ID != opened.ID {
		t.Fatalf("early-exit one-time notify closed the case: %#v", still)
	}

	closeNotice := testNotify("n-close", "critical")
	if err := h.Submit(context.Background(), closeNotice); err != nil {
		t.Fatal(err)
	}
	found, err := store.FindOpenCase(first.Source, first.Subject)
	if err != nil {
		t.Fatal(err)
	}
	if found != nil {
		t.Fatalf("one-time route left the case open: %#v", found)
	}
	due, err := store.ListDueScheduledMessages(closeNotice.Time.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 1 || due[0].CaseID != nil {
		t.Fatalf("one-time close scheduled = %#v, want one send with no case", due)
	}
	outbox, err := store.ListDueOutboxEntries(closeNotice.Time.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if len(outbox) != 0 {
		t.Fatalf("one-time close left outbox entries: %#v", outbox)
	}
}

func TestFlaggedEqualOneTimeRouteClosesOpenCase(t *testing.T) {
	h, store := newTestHandler(t)
	seedCaseRoute(t, store, "infra.storage", "warning")
	first := testNotify("n-1", "warning")
	if err := h.Submit(context.Background(), first); err != nil {
		t.Fatal(err)
	}

	if err := store.DeleteTopic("infra.storage"); err != nil {
		t.Fatal(err)
	}
	addTopicRoutes(t, store, "infra.storage", storage.RoutingRule{
		Severity: "warning",
		OneTime:  true,
		Levels:   []storage.EscalationLevel{{Level: 0, Targets: []storage.LevelTarget{{Adapter: "slog", Target: "ops"}}}},
	})

	flagged := testNotify("n-2", "warning")
	flagged.SeverityDecrease = true
	if err := h.Submit(context.Background(), flagged); err != nil {
		t.Fatal(err)
	}
	found, err := store.FindOpenCase(first.Source, first.Subject)
	if err != nil {
		t.Fatal(err)
	}
	if found != nil {
		t.Fatalf("flagged equal one-time route left the case open: %#v", found)
	}
}

func TestUnconfiguredTopicSeverityIsDroppedAndReported(t *testing.T) {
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
	if found != nil {
		t.Fatalf("unconfigured topic/severity opened a case: %#v", found)
	}
	due, err := store.ListDueScheduledMessages(notice.Time.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 0 {
		t.Fatalf("unconfigured notify scheduled %#v", due)
	}

	addTopicRoutes(t, store, "partial.topic", storage.RoutingRule{
		Severity: "info",
		OneTime:  true,
		Levels:   []storage.EscalationLevel{{Level: 0}},
	})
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
	if found != nil {
		t.Fatalf("unconfigured severity opened a case: %#v", found)
	}

	logs, err := store.ReadInputLog()
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) < 4 {
		t.Fatalf("input log count = %d, want original notifies and missingTopic reports", len(logs))
	}
}

func TestHigherSeverityMissingConfigLeavesOpenCase(t *testing.T) {
	h, store := newTestHandler(t)
	seedCaseRoute(t, store, "infra.storage", "warning")
	first := testNotify("n-1", "warning")
	if err := h.Submit(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	raise := testNotify("n-2", "critical")
	if err := h.Submit(context.Background(), raise); err != nil {
		t.Fatal(err)
	}
	after, err := store.FindOpenCase(first.Source, first.Subject)
	if err != nil {
		t.Fatal(err)
	}
	if after == nil || after.Severity != "warning" {
		t.Fatalf("case after missing higher severity = %#v, want warning", after)
	}
}

func TestInternalTopicWithoutRouteWritesSlog(t *testing.T) {
	h, store := newTestHandler(t)
	notice := AdapterFailureNotice(DirectionInfluent, "http", SeverityWarning, "failed", "panic")
	if err := h.Submit(context.Background(), notice); err != nil {
		t.Fatal(err)
	}
	found, err := store.FindOpenCase(notice.Source, notice.Subject)
	if err != nil {
		t.Fatal(err)
	}
	if found != nil {
		t.Fatalf("unconfigured internal topic opened a case: %#v", found)
	}
}

func TestResolveAfterTopicConfigGoneIsIgnored(t *testing.T) {
	h, store := newTestHandler(t)
	seedCaseRoute(t, store, "infra.storage", "critical")
	notice := testNotify("n-1", "critical")
	if err := h.Submit(context.Background(), notice); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteTopic("infra.storage"); err != nil {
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
	if found == nil {
		t.Fatal("resolve after missing topic config closed the case")
	}
}

func TestMissingPublishedTargetKeepsConfigAndReports(t *testing.T) {
	h, store := newTestHandler(t)
	repeat := 60
	addTopicRoutes(t, store, "infra.storage", storage.RoutingRule{
		Severity: "critical",
		Levels: []storage.EscalationLevel{{
			Level: 0,
			Targets: []storage.LevelTarget{{
				Adapter:       "smtp",
				Target:        "will",
				RepeatSeconds: &repeat,
			}},
		}},
	})
	notice := testNotify("n-1", "critical")
	if err := h.Submit(context.Background(), notice); err != nil {
		t.Fatal(err)
	}
	cfg, err := store.GetTopicConfig("infra.storage")
	if err != nil {
		t.Fatal(err)
	}
	if cfg == nil {
		t.Fatal("missing target dropped saved config")
	}
	due, err := store.ListDueScheduledMessages(notice.Time.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 1 || due[0].Adapter != "smtp" || due[0].Target != "will" {
		t.Fatalf("scheduled = %#v", due)
	}
}

func TestEachLevelTargetGetsItsOwnScheduledMessage(t *testing.T) {
	h, store := newTestHandler(t)
	addTopicRoutes(t, store, "infra.storage", storage.RoutingRule{
		Severity: "critical",
		Levels: []storage.EscalationLevel{{
			Level: 0,
			Targets: []storage.LevelTarget{
				repeatTargetNamed("ops"),
				repeatTargetNamed("dev"),
			},
		}},
	})
	notice := testNotify("n-1", "critical")
	if err := h.Submit(context.Background(), notice); err != nil {
		t.Fatal(err)
	}
	due, err := store.ListDueScheduledMessages(notice.Time.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 2 {
		t.Fatalf("scheduled count = %d, want 2", len(due))
	}
}

func TestResolveClosesCaseAndClearsPending(t *testing.T) {
	h, store := newTestHandler(t)
	seedCaseRoute(t, store, "infra.storage", "critical")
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

func TestResolveQueuesResolutionNoticeForOptedInTargets(t *testing.T) {
	h, store := newTestHandler(t)
	opted := repeatTarget()
	opted.ResolutionNotice = true
	addTopicRoutes(t, store, "infra.storage", storage.RoutingRule{
		Severity: "critical",
		Levels: []storage.EscalationLevel{{
			Level:   0,
			Targets: []storage.LevelTarget{opted, repeatTargetNamed("dev")},
		}},
	})

	notice := testNotify("n-1", "critical")
	if err := h.Submit(context.Background(), notice); err != nil {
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

	due, err := store.ListDueScheduledMessages(resolve.Time.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 1 || !due[0].ResolutionNotice || due[0].CaseID != nil {
		t.Fatalf("resolution notices = %#v, want one held flag for target %s/%s", due, opted.Adapter, opted.Target)
	}
	if due[0].Title != "Disk" || due[0].Body != "" {
		t.Fatalf("resolution notice content = %#v, want title and empty body", due[0])
	}
}

func TestOneTimeCloseQueuesResolutionNotice(t *testing.T) {
	h, store := newTestHandler(t)
	seedCaseRoute(t, store, "infra.storage", "warning")
	first := testNotify("n-1", "warning")
	if err := h.Submit(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteTopic("infra.storage"); err != nil {
		t.Fatal(err)
	}
	opted := repeatTarget()
	opted.ResolutionNotice = true
	addTopicRoutes(t, store, "infra.storage", storage.RoutingRule{
		Severity: "warning",
		Levels:   []storage.EscalationLevel{{Level: 0, Targets: []storage.LevelTarget{opted}}},
	}, storage.RoutingRule{
		Severity: "critical",
		OneTime:  true,
		Levels:   []storage.EscalationLevel{{Level: 0, Targets: []storage.LevelTarget{{Adapter: "slog", Target: "ops"}}}},
	})

	closeNotice := testNotify("n-2", "critical")
	if err := h.Submit(context.Background(), closeNotice); err != nil {
		t.Fatal(err)
	}
	found, err := store.FindOpenCase(first.Source, first.Subject)
	if err != nil {
		t.Fatal(err)
	}
	if found != nil {
		t.Fatalf("one-time close left case open: %#v", found)
	}
	due, err := store.ListDueScheduledMessages(closeNotice.Time.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	var sawOneTime, sawResolution bool
	for _, msg := range due {
		if msg.ResolutionNotice {
			sawResolution = true
			continue
		}
		if msg.CaseID == nil {
			sawOneTime = true
		}
	}
	if !sawOneTime || !sawResolution {
		t.Fatalf("one-time close scheduled = %#v, want one-time send and resolution notice", due)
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

func addTopicRoutes(t *testing.T, store *storage.Store, topic string, rules ...storage.RoutingRule) {
	t.Helper()
	if err := store.AddTopic(storage.TopicConfig{Topic: topic, Routes: rules}); err != nil {
		t.Fatal(err)
	}
	publishRuleTargets(t, store, rules)
}

func seedCaseRoute(t *testing.T, store *storage.Store, topic string, severities ...string) {
	t.Helper()
	var rules []storage.RoutingRule
	for _, severity := range severities {
		rules = append(rules, storage.RoutingRule{
			Severity: severity,
			Levels:   []storage.EscalationLevel{{Level: 0, Targets: []storage.LevelTarget{repeatTarget()}}},
		})
	}
	addTopicRoutes(t, store, topic, rules...)
}

func publishRuleTargets(t *testing.T, store *storage.Store, rules []storage.RoutingRule) {
	t.Helper()
	seen := map[string]struct{}{}
	for _, rule := range rules {
		for _, level := range rule.Levels {
			for _, target := range level.Targets {
				key := target.Adapter + "/" + target.Target
				if _, ok := seen[key]; ok {
					continue
				}
				seen[key] = struct{}{}
				if _, err := store.GetTarget(target.Adapter, target.Target); err != nil {
					t.Fatal(err)
				}
				got, err := store.GetTarget(target.Adapter, target.Target)
				if err != nil {
					t.Fatal(err)
				}
				if got != nil {
					continue
				}
				if _, err := store.CreateTarget(storage.Target{Adapter: target.Adapter, Name: target.Target}); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
}

func repeatTarget() storage.LevelTarget {
	return repeatTargetNamed("ops")
}

func repeatTargetNamed(name string) storage.LevelTarget {
	n := 60
	return storage.LevelTarget{Adapter: "slog", Target: name, RepeatSeconds: &n}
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
