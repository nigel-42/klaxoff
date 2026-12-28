package core

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nigel-42/klaxoff/internal/effluent"
	"github.com/nigel-42/klaxoff/internal/storage"
)

func TestSaveSettingsPatchAndTimezoneValidation(t *testing.T) {
	h, _ := newTestHandler(t)
	days := 7
	tz := "America/New_York"
	got, err := h.SaveSettings(SettingsPatch{Timezone: &tz, MessageLogMaxDays: &days})
	if err != nil {
		t.Fatal(err)
	}
	if got.Timezone != "America/New_York" || got.MessageLogMaxDays != 7 {
		t.Fatalf("settings = %#v", got)
	}
	if got.ActionTokenMaxPerTarget == nil || *got.ActionTokenMaxPerTarget != 10 {
		t.Fatalf("count mode = %#v", got)
	}

	bad := "Not/AZone"
	if _, err := h.SaveSettings(SettingsPatch{Timezone: &bad}); !IsInvalid(err) {
		t.Fatalf("invalid timezone err = %v", err)
	}

	ttl := "2h"
	got, err = h.SaveSettings(SettingsPatch{ActionTokenTTL: &ttl})
	if err != nil {
		t.Fatal(err)
	}
	if got.ActionTokenTTL == nil || *got.ActionTokenTTL != "2h0m0s" && *got.ActionTokenTTL != "2h" {
		if got.ActionTokenTTL == nil || !strings.Contains(*got.ActionTokenTTL, "2h") {
			t.Fatalf("ttl mode = %#v", got)
		}
	}
	if got.ActionTokenMaxPerTarget != nil {
		t.Fatalf("ttl mode still has count: %#v", got)
	}

	count := 4
	if _, err := h.SaveSettings(SettingsPatch{ActionTokenMaxPerTarget: &count, ActionTokenTTL: &ttl}); !IsInvalid(err) {
		t.Fatalf("both retention modes err = %v", err)
	}
}

func TestSaveTopicRouteReconcilesOpenCase(t *testing.T) {
	h, store := newTestHandler(t)
	repeat := 60
	addTopicRoutes(t, store, "infra.storage", storage.RoutingRule{
		Severity: "critical",
		Levels: []storage.EscalationLevel{{
			Level:   0,
			Targets: []storage.LevelTarget{{Adapter: "slog", Target: "ops", RepeatSeconds: &repeat}},
		}},
	})
	notice := testNotify("n-1", "critical")
	if err := h.Submit(context.Background(), notice); err != nil {
		t.Fatal(err)
	}

	repeat = 120
	if err := h.SaveRoutingRule("infra.storage", "critical", storage.RoutingRule{
		Severity: "critical",
		Levels: []storage.EscalationLevel{{
			Level: 0,
			Targets: []storage.LevelTarget{{
				Adapter: "slog", Target: "ops", RepeatSeconds: &repeat,
			}},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	later, err := store.ListDueScheduledMessages(notice.Time.Add(3 * time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if len(later) != 1 || !later[0].DueAt.Equal(notice.Time.Add(2*time.Minute)) {
		t.Fatalf("route write did not reconcile open case: %#v", later)
	}

	if err := h.SaveTopicRoute("infra.storage", "warning", storage.RoutingRule{
		Severity: "warning",
		Levels: []storage.EscalationLevel{{
			Level:   0,
			Targets: []storage.LevelTarget{{Adapter: "slog", Target: "ops", RepeatSeconds: &repeat}},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.DeleteRoutingRule("infra.storage", "warning"); err != nil {
		t.Fatal(err)
	}
	if err := h.DeleteTopicRoute("infra.storage", "critical"); !IsLastRoute(err) {
		t.Fatalf("last route delete err = %v", err)
	}
}

func TestAckCaseSilencesTargetWithoutPausingEscalation(t *testing.T) {
	h, store := newTestHandler(t)
	adapter := &testEffluent{name: "slog"}
	h.Adapters = map[string]effluent.Adapter{"slog": adapter}
	repeat := 60
	duration := 600
	addTopicRoutes(t, store, "infra.storage", storage.RoutingRule{
		Severity: "critical",
		Levels: []storage.EscalationLevel{
			{Level: 0, DurationSeconds: &duration, AckTimeoutSeconds: 3600, Targets: []storage.LevelTarget{repeatTarget()}},
			{Level: 1, AckTimeoutSeconds: 3600, Targets: []storage.LevelTarget{{Adapter: "slog", Target: "lead", RepeatSeconds: &repeat}}},
		},
	})
	notice := testNotify("n-1", "critical")
	if err := h.Submit(context.Background(), notice); err != nil {
		t.Fatal(err)
	}
	opened := mustOpenCase(t, store, notice)
	if err := h.ProcessDueScheduledMessages(context.Background(), notice.Time); err != nil {
		t.Fatal(err)
	}

	if err := h.AckCase(context.Background(), opened.ID, "slog", "ops", "ops"); err != nil {
		t.Fatal(err)
	}
	acks, err := store.ListCaseAcks(opened.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(acks) != 1 || acks[0].Target != "ops" {
		t.Fatalf("acks = %#v", acks)
	}
	logs, err := store.ReadInputLog()
	if err != nil {
		t.Fatal(err)
	}
	foundAck := false
	for _, entry := range logs {
		if strings.Contains(entry.Payload, TypeAck) && strings.Contains(entry.Payload, `"actor":"ops"`) {
			foundAck = true
		}
	}
	if !foundAck {
		t.Fatalf("input log missing klaxoff.ack: %#v", logs)
	}

	later := notice.Time.Add(time.Minute)
	h.Now = func() time.Time { return later }
	if err := h.ProcessDueScheduledMessages(context.Background(), later); err != nil {
		t.Fatal(err)
	}
	if len(adapter.sent()) != 1 {
		t.Fatalf("acked repeat was sent: %#v", adapter.sent())
	}

	escalateAt := notice.Time.Add(11 * time.Minute)
	h.Now = func() time.Time { return escalateAt }
	if err := h.AdvanceEscalations(context.Background(), escalateAt); err != nil {
		t.Fatal(err)
	}
	after, err := store.FindOpenCase(notice.Source, notice.Subject)
	if err != nil {
		t.Fatal(err)
	}
	if after == nil || after.EscalationLevel != 1 {
		t.Fatalf("escalation paused: %#v", after)
	}

	if err := h.AckCase(context.Background(), opened.ID+99, "slog", "ops", ""); !IsNotFound(err) {
		t.Fatalf("missing case ack err = %v", err)
	}
}

func TestResolveCaseClosesThroughCloseCase(t *testing.T) {
	h, store := newTestHandler(t)
	repeat := 60
	addTopicRoutes(t, store, "infra.storage", storage.RoutingRule{
		Severity: "critical",
		Levels: []storage.EscalationLevel{{
			Level: 0,
			Targets: []storage.LevelTarget{{
				Adapter: "slog", Target: "ops", RepeatSeconds: &repeat, ResolutionNotice: true,
			}},
		}},
	})
	notice := testNotify("n-1", "critical")
	if err := h.Submit(context.Background(), notice); err != nil {
		t.Fatal(err)
	}
	opened := mustOpenCase(t, store, notice)
	if err := h.ResolveCase(context.Background(), opened.ID, "ops"); err != nil {
		t.Fatal(err)
	}
	closed, err := store.GetCase(opened.ID)
	if err != nil {
		t.Fatal(err)
	}
	if closed != nil {
		t.Fatalf("case still open: %#v", closed)
	}
	logs, err := store.ReadInputLog()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, entry := range logs {
		if strings.Contains(entry.Payload, TypeUserResolve) && strings.Contains(entry.Payload, `"actor":"ops"`) {
			found = true
		}
	}
	if !found {
		t.Fatalf("input log missing klaxoff.userresolve: %#v", logs)
	}
	pending, err := store.ListScheduledMessagesForCase(opened.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 0 {
		t.Fatalf("pending after resolve = %#v", pending)
	}
}

func TestPruneLogsNowRecordsStatus(t *testing.T) {
	h, store := newTestHandler(t)
	if _, err := store.AppendInputLog(storage.InputLogEntry{Payload: "one"}); err != nil {
		t.Fatal(err)
	}
	result := h.PruneLogsNow(context.Background())
	if result.InputError != "" || result.OutputError != "" || result.TokenError != "" {
		t.Fatalf("prune result = %#v", result)
	}
	status := h.LogPrunerStatus()
	if status.LastRun.IsZero() {
		t.Fatal("expected last_run after prune pass")
	}
	if status.LastError != "" {
		t.Fatalf("last_error = %q", status.LastError)
	}

	qty, period := 3, 3600
	if err := h.SaveTargetConsolidation("slog", "ops", &qty, &period); !IsNotFound(err) {
		t.Fatalf("missing target consolidation err = %v", err)
	}
	if _, err := store.CreateTarget(storage.Target{Adapter: "slog", Name: "ops"}); err != nil {
		t.Fatal(err)
	}
	if err := h.SaveTargetConsolidation("slog", "ops", &qty, &period); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetTarget("slog", "ops")
	if err != nil {
		t.Fatal(err)
	}
	if got.ConsolidationQuantity == nil || *got.ConsolidationQuantity != 3 {
		t.Fatalf("target = %#v", got)
	}
}
