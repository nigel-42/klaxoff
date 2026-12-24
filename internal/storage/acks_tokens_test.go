package storage

import (
	"context"
	"testing"
	"time"
)

func TestFreshSchemaStoresLevelAckTimeoutAndAckSources(t *testing.T) {
	store := openTestStore(t)
	if err := store.ValidateSchema(); err != nil {
		t.Fatal(err)
	}
	version, err := store.SchemaVersion()
	if err != nil {
		t.Fatal(err)
	}
	if version != 1 {
		t.Fatalf("schema version = %d, want 1", version)
	}

	repeat := 60
	if err := store.AddTopic(TopicConfig{
		Topic: "infra.storage",
		Routes: []RoutingRule{{
			Severity: "critical",
			Levels: []EscalationLevel{{
				Level:             0,
				AckTimeoutSeconds: 1800,
				AckSources:        []string{"http-ack/web", "http-ack/chat"},
				Targets: []LevelTarget{{
					Adapter:       "slog",
					Target:        "ops",
					RepeatSeconds: &repeat,
				}},
			}},
		}},
	}); err != nil {
		t.Fatal(err)
	}

	rule, err := store.GetRoutingRule("infra.storage", "critical")
	if err != nil {
		t.Fatal(err)
	}
	if rule == nil || len(rule.Levels) != 1 {
		t.Fatalf("rule = %#v", rule)
	}
	level := rule.Levels[0]
	if level.AckTimeoutSeconds != 1800 {
		t.Fatalf("ack timeout = %d, want 1800", level.AckTimeoutSeconds)
	}
	if len(level.AckSources) != 2 || level.AckSources[0] != "http-ack/chat" || level.AckSources[1] != "http-ack/web" {
		t.Fatalf("ack sources = %#v", level.AckSources)
	}

	var targetAck int
	err = store.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('level_targets') WHERE name = 'ack_timeout_seconds'`).Scan(&targetAck)
	if err != nil {
		t.Fatal(err)
	}
	if targetAck != 0 {
		t.Fatal("level_targets still stores a per-target ack timeout")
	}
}

func TestPublishAckSourcesReplacesAdapterList(t *testing.T) {
	store := openTestStore(t)
	ctx := context.Background()
	if err := store.PublishAckSources(ctx, "http-ack", []string{"web", "chat"}); err != nil {
		t.Fatal(err)
	}
	if err := store.PublishSources(ctx, "http-ack", []string{"src"}); err != nil {
		t.Fatal(err)
	}
	got, err := store.ListAckSources("http-ack")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != "chat" || got[1] != "web" {
		t.Fatalf("ack sources = %#v", got)
	}
	sources, err := store.ListSources("http-ack")
	if err != nil {
		t.Fatal(err)
	}
	if len(sources) != 1 || sources[0] != "src" {
		t.Fatalf("notice sources = %#v", sources)
	}
	ok, err := store.AckSourcePublished("http-ack", "web")
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("expected published ack source")
	}

	if err := store.PublishAckSources(ctx, "http-ack", []string{"web"}); err != nil {
		t.Fatal(err)
	}
	got, err = store.ListAckSources("http-ack")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != "web" {
		t.Fatalf("replaced ack sources = %#v", got)
	}
}

func TestActionTokenMintLookupRetentionAndCleanup(t *testing.T) {
	store := openTestStore(t)
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	opened, err := store.OpenCase(Case{
		Source: "src", Subject: "subj", Topic: "infra.storage", Severity: "warning", StartedAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}

	plain, err := store.MintActionToken(ActionToken{
		CaseID: opened.ID, Adapter: "slog", Target: "ops", ActionKind: ActionKindAck, CreatedAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	if plain == "" {
		t.Fatal("expected plaintext token")
	}
	got, err := store.LookupActionToken(plain, now)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.CaseID != opened.ID || got.ActionKind != ActionKindAck || got.Adapter != "slog" || got.Target != "ops" {
		t.Fatalf("lookup = %#v", got)
	}
	if got.TokenHash == plain {
		t.Fatal("token was stored in plaintext")
	}

	retention, err := store.GetActionTokenRetention()
	if err != nil {
		t.Fatal(err)
	}
	if retention.MaxPerTarget != DefaultActionTokenMaxPerTarget || retention.TTL != 0 {
		t.Fatalf("default retention = %#v", retention)
	}

	if err := store.SaveActionTokenRetention(ActionTokenRetention{MaxPerTarget: 2}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if _, err := store.MintActionToken(ActionToken{
			CaseID: opened.ID, Adapter: "slog", Target: "ops", ActionKind: ActionKindAck, CreatedAt: now.Add(time.Duration(i+1) * time.Second),
		}); err != nil {
			t.Fatal(err)
		}
	}
	listed, err := store.ListActionTokens()
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 2 {
		t.Fatalf("count retention kept %d tokens, want 2", len(listed))
	}

	if err := store.SaveActionTokenRetention(ActionTokenRetention{TTL: time.Hour, MaxPerTarget: 2}); err == nil {
		t.Fatal("expected mutually exclusive retention to fail")
	}
	if err := store.SaveActionTokenRetention(ActionTokenRetention{TTL: time.Minute}); err != nil {
		t.Fatal(err)
	}
	expiredPlain, err := store.MintActionToken(ActionToken{
		CaseID: opened.ID, Adapter: "slog", Target: "ops", ActionKind: ActionKindResolve, CreatedAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	missing, err := store.LookupActionToken(expiredPlain, now.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if missing != nil {
		t.Fatalf("expired token still looked up: %#v", missing)
	}

	if _, err := store.CreateTarget(Target{Adapter: "slog", Name: "ops"}); err != nil {
		t.Fatal(err)
	}
	if err := store.PublishTargets(context.Background(), "slog", []string{}); err != nil {
		t.Fatal(err)
	}
	listed, err = store.ListActionTokens()
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 0 {
		t.Fatalf("tokens remained after target removal: %#v", listed)
	}

	plain, err = store.MintActionToken(ActionToken{
		CaseID: opened.ID, Adapter: "slog", Target: "ops", ActionKind: ActionKindAck, CreatedAt: now.Add(3 * time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.RemoveCase(opened.ID); err != nil {
		t.Fatal(err)
	}
	listed, err = store.ListActionTokens()
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 0 {
		t.Fatalf("tokens remained after case close: %#v", listed)
	}
	_ = plain
}

func TestCaseAckRoundTripUnchanged(t *testing.T) {
	store := openTestStore(t)
	now := time.Date(2026, 12, 24, 8, 0, 0, 0, time.UTC)
	opened, err := store.OpenCase(Case{Source: "src", Subject: "subj", Severity: "warning", StartedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveCaseAck(CaseAck{CaseID: opened.ID, Adapter: "slog", Target: "ops", AckedAt: now}); err != nil {
		t.Fatal(err)
	}
	later := now.Add(time.Minute)
	if err := store.SaveCaseAck(CaseAck{CaseID: opened.ID, Adapter: "slog", Target: "ops", AckedAt: later}); err != nil {
		t.Fatal(err)
	}
	ack, err := store.GetCaseAck(opened.ID, "slog", "ops")
	if err != nil {
		t.Fatal(err)
	}
	if ack == nil || !ack.AckedAt.Equal(later) {
		t.Fatalf("repeated ack = %#v", ack)
	}
}
