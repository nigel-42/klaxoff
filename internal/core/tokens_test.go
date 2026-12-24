package core

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/nigel-42/klaxoff/internal/effluent"
	"github.com/nigel-42/klaxoff/internal/storage"
)

type testActionAdapter struct {
	fail error
}

func (a testActionAdapter) FormatAction(ctx context.Context, req ActionFormatRequest) (string, error) {
	if a.fail != nil {
		return "", a.fail
	}
	return "https://ack.example/" + req.AckSource + "/" + req.Kind + "/" + req.Token, nil
}

func TestDeliveryMintsAckAndResolveActions(t *testing.T) {
	h, store := newTestHandler(t)
	out := &testEffluent{name: "slog"}
	h.Adapters = map[string]effluent.Adapter{"slog": out}
	h.SetInfluentAdapter("http-ack", testActionAdapter{})
	if err := store.PublishAckSources(context.Background(), "http-ack", []string{"web"}); err != nil {
		t.Fatal(err)
	}
	repeat := 60
	addTopicRoutes(t, store, "infra.storage", storage.RoutingRule{
		Severity: "critical",
		Levels: []storage.EscalationLevel{{
			Level:             0,
			AckTimeoutSeconds: 3600,
			AckSources:        []string{"http-ack/web"},
			Targets:           []storage.LevelTarget{{Adapter: "slog", Target: "ops", RepeatSeconds: &repeat}},
		}},
	})

	notice := testNotify("n-1", "critical")
	if err := h.Submit(context.Background(), notice); err != nil {
		t.Fatal(err)
	}
	if err := h.ProcessDueScheduledMessages(context.Background(), notice.Time); err != nil {
		t.Fatal(err)
	}
	sends := out.sent()
	if len(sends) != 1 {
		t.Fatalf("sends = %#v", sends)
	}
	if len(sends[0].AckActions) != 1 || len(sends[0].ResolveActions) != 1 {
		t.Fatalf("actions = %#v %#v", sends[0].AckActions, sends[0].ResolveActions)
	}
	tokens, err := store.ListActionTokens()
	if err != nil {
		t.Fatal(err)
	}
	if len(tokens) != 2 {
		t.Fatalf("minted tokens = %#v", tokens)
	}
}

func TestOneTimeAndZeroAckTimeoutSkipAckStrings(t *testing.T) {
	h, store := newTestHandler(t)
	out := &testEffluent{name: "slog"}
	h.Adapters = map[string]effluent.Adapter{"slog": out}
	h.SetInfluentAdapter("http-ack", testActionAdapter{})
	if err := store.PublishAckSources(context.Background(), "http-ack", []string{"web"}); err != nil {
		t.Fatal(err)
	}
	addTopicRoutes(t, store, "wife.chores", storage.RoutingRule{
		Severity: "info",
		OneTime:  true,
		Levels: []storage.EscalationLevel{{
			Level:      0,
			AckSources: []string{"http-ack/web"},
			Targets:    []storage.LevelTarget{{Adapter: "slog", Target: "ops"}},
		}},
	})
	notice := testNotify("n-1", "info")
	notice.Topic = "wife.chores"
	if err := h.Submit(context.Background(), notice); err != nil {
		t.Fatal(err)
	}
	if err := h.ProcessDueScheduledMessages(context.Background(), notice.Time); err != nil {
		t.Fatal(err)
	}
	sends := out.sent()
	if len(sends) != 1 || len(sends[0].AckActions) != 0 || len(sends[0].ResolveActions) != 0 {
		t.Fatalf("one-time actions = %#v", sends)
	}

	h2, store2 := newTestHandler(t)
	out2 := &testEffluent{name: "slog"}
	h2.Adapters = map[string]effluent.Adapter{"slog": out2}
	h2.SetInfluentAdapter("http-ack", testActionAdapter{})
	if err := store2.PublishAckSources(context.Background(), "http-ack", []string{"web"}); err != nil {
		t.Fatal(err)
	}
	repeat := 60
	addTopicRoutes(t, store2, "infra.storage", storage.RoutingRule{
		Severity: "critical",
		Levels: []storage.EscalationLevel{{
			Level:      0,
			AckSources: []string{"http-ack/web"},
			Targets:    []storage.LevelTarget{{Adapter: "slog", Target: "ops", RepeatSeconds: &repeat}},
		}},
	})
	notice = testNotify("n-2", "critical")
	if err := h2.Submit(context.Background(), notice); err != nil {
		t.Fatal(err)
	}
	if err := h2.ProcessDueScheduledMessages(context.Background(), notice.Time); err != nil {
		t.Fatal(err)
	}
	sends = out2.sent()
	if len(sends) != 1 || len(sends[0].AckActions) != 0 || len(sends[0].ResolveActions) != 1 {
		t.Fatalf("zero timeout actions = %#v", sends)
	}
}

func TestFormatActionFailureStillSends(t *testing.T) {
	h, store := newTestHandler(t)
	out := &testEffluent{name: "slog"}
	h.Adapters = map[string]effluent.Adapter{"slog": out}
	h.SetInfluentAdapter("http-ack", testActionAdapter{fail: errors.New("down")})
	if err := store.PublishAckSources(context.Background(), "http-ack", []string{"web"}); err != nil {
		t.Fatal(err)
	}
	repeat := 60
	addTopicRoutes(t, store, "infra.storage", storage.RoutingRule{
		Severity: "critical",
		Levels: []storage.EscalationLevel{{
			Level:             0,
			AckTimeoutSeconds: 60,
			AckSources:        []string{"http-ack/web"},
			Targets:           []storage.LevelTarget{{Adapter: "slog", Target: "ops", RepeatSeconds: &repeat}},
		}},
	})
	notice := testNotify("n-1", "critical")
	if err := h.Submit(context.Background(), notice); err != nil {
		t.Fatal(err)
	}
	if err := h.ProcessDueScheduledMessages(context.Background(), notice.Time); err != nil {
		t.Fatal(err)
	}
	sends := out.sent()
	if len(sends) != 1 {
		t.Fatalf("alert was blocked: %#v", sends)
	}
	if len(sends[0].AckActions) != 0 || len(sends[0].ResolveActions) != 0 {
		t.Fatalf("failed FormatAction still attached strings: %#v", sends[0])
	}
}

func TestDigestAttachesActionsOnlyToNewestItem(t *testing.T) {
	h, store := newTestHandler(t)
	out := &testEffluent{name: "slog"}
	h.Adapters = map[string]effluent.Adapter{"slog": out}
	h.SetInfluentAdapter("http-ack", testActionAdapter{})
	if err := store.PublishAckSources(context.Background(), "http-ack", []string{"web"}); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	repeat := 60
	addTopicRoutes(t, store, "infra.storage", storage.RoutingRule{
		Severity: "critical",
		Levels: []storage.EscalationLevel{{
			Level:             0,
			AckTimeoutSeconds: 3600,
			AckSources:        []string{"http-ack/web"},
			Targets:           []storage.LevelTarget{{Adapter: "slog", Target: "ops", RepeatSeconds: &repeat}},
		}},
	})
	first := testNotify("n-1", "critical")
	if err := h.Submit(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	second := testNotify("n-2", "critical")
	second.Subject = "other"
	second.Time = first.Time.Add(time.Minute)
	if err := h.Submit(context.Background(), second); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddScheduledMessage(storage.ScheduledMessage{
		DueAt:   now,
		Adapter: "slog",
		Target:  "ops",
		DeliveryContent: storage.DeliveryContent{
			Kind: storage.KindDigest,
			Digest: []storage.DigestItem{
				{NoticeID: "n-1", Source: first.Source, Subject: first.Subject, Topic: first.Topic, Severity: first.Severity, ReceivedAt: first.Time, Title: "one", Times: []time.Time{first.Time}},
				{NoticeID: "n-2", Source: second.Source, Subject: second.Subject, Topic: second.Topic, Severity: second.Severity, ReceivedAt: second.Time, Title: "two", Times: []time.Time{second.Time}},
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.ProcessDueScheduledMessages(context.Background(), now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	var digest effluent.Delivery
	for _, send := range out.sent() {
		if send.Kind == storage.KindDigest || len(send.Digest) > 0 {
			digest = send
		}
	}
	if len(digest.Digest) != 2 {
		t.Fatalf("digest send = %#v", out.sent())
	}
	if len(digest.Digest[0].AckActions) != 0 || len(digest.Digest[0].ResolveActions) != 0 {
		t.Fatalf("older digest item got actions: %#v", digest.Digest[0])
	}
	if len(digest.Digest[1].AckActions) != 1 || len(digest.Digest[1].ResolveActions) != 1 {
		t.Fatalf("newest digest item actions = %#v", digest.Digest[1])
	}
}

func TestCaseCloseDeletesActionTokens(t *testing.T) {
	h, store := newTestHandler(t)
	out := &testEffluent{name: "slog"}
	h.Adapters = map[string]effluent.Adapter{"slog": out}
	h.SetInfluentAdapter("http-ack", testActionAdapter{})
	if err := store.PublishAckSources(context.Background(), "http-ack", []string{"web"}); err != nil {
		t.Fatal(err)
	}
	repeat := 60
	addTopicRoutes(t, store, "infra.storage", storage.RoutingRule{
		Severity: "critical",
		Levels: []storage.EscalationLevel{{
			Level:             0,
			AckTimeoutSeconds: 60,
			AckSources:        []string{"http-ack/web"},
			Targets:           []storage.LevelTarget{{Adapter: "slog", Target: "ops", RepeatSeconds: &repeat}},
		}},
	})
	notice := testNotify("n-1", "critical")
	if err := h.Submit(context.Background(), notice); err != nil {
		t.Fatal(err)
	}
	if err := h.ProcessDueScheduledMessages(context.Background(), notice.Time); err != nil {
		t.Fatal(err)
	}
	resolve := notice
	resolve.ID = "r-1"
	resolve.Type = TypeResolve
	if err := h.Submit(context.Background(), resolve); err != nil {
		t.Fatal(err)
	}
	tokens, err := store.ListActionTokens()
	if err != nil {
		t.Fatal(err)
	}
	if len(tokens) != 0 {
		t.Fatalf("tokens remained after close: %#v", tokens)
	}
}
