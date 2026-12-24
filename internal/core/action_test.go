package core

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nigel-42/klaxoff/internal/effluent"
	"github.com/nigel-42/klaxoff/internal/storage"
)

func TestUserAckAndResolveByToken(t *testing.T) {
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
			Targets:           []storage.LevelTarget{{Adapter: "slog", Target: "ops", RepeatSeconds: &repeat, ResolutionNotice: true}},
		}},
	})
	notice := testNotify("n-1", "critical")
	if err := h.Submit(context.Background(), notice); err != nil {
		t.Fatal(err)
	}
	if err := h.ProcessDueScheduledMessages(context.Background(), notice.Time); err != nil {
		t.Fatal(err)
	}
	opened := mustOpenCase(t, store, notice)
	ackToken, resolveToken := tokensFromSend(t, out.sent()[0])

	if err := h.SubmitAction(context.Background(), UserAction{Kind: ActionKindAck, Token: ackToken, Actor: "will"}); err != nil {
		t.Fatal(err)
	}
	ack, err := store.GetCaseAck(opened.ID, "slog", "ops")
	if err != nil {
		t.Fatal(err)
	}
	if ack == nil {
		t.Fatal("expected live ack")
	}
	if err := h.SubmitAction(context.Background(), UserAction{Kind: ActionKindAck, Token: ackToken}); err != nil {
		t.Fatal(err)
	}

	logs, err := store.ReadInputLog()
	if err != nil {
		t.Fatal(err)
	}
	foundAck := false
	for _, entry := range logs {
		if strings.Contains(entry.Payload, TypeAck) && strings.Contains(entry.Payload, `"actor":"will"`) {
			foundAck = true
		}
	}
	if !foundAck {
		t.Fatalf("ack was not recorded with actor: %#v", logs)
	}

	if err := h.SubmitAction(context.Background(), UserAction{Kind: ActionKindResolve, Token: resolveToken, Actor: "will"}); err != nil {
		t.Fatal(err)
	}
	closed, err := store.FindOpenCase(notice.Source, notice.Subject)
	if err != nil {
		t.Fatal(err)
	}
	if closed != nil {
		t.Fatal("user resolve left the case open")
	}
	logs, err = store.ReadInputLog()
	if err != nil {
		t.Fatal(err)
	}
	foundResolve := false
	for _, entry := range logs {
		if strings.Contains(entry.Payload, TypeUserResolve) && strings.Contains(entry.Payload, `"actor":"will"`) {
			foundResolve = true
		}
	}
	if !foundResolve {
		t.Fatalf("user resolve was not recorded: %#v", logs)
	}
}

func TestUserActionErrorsAreDistinct(t *testing.T) {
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
	_, resolveToken := tokensFromSend(t, out.sent()[0])

	if err := h.SubmitAction(context.Background(), UserAction{Kind: ActionKindAck, Token: "missing"}); !IsInvalidActionToken(err) {
		t.Fatalf("invalid token err = %v", err)
	}

	resolve := notice
	resolve.ID = "r-1"
	resolve.Type = TypeResolve
	if err := h.Submit(context.Background(), resolve); err != nil {
		t.Fatal(err)
	}
	err := h.SubmitAction(context.Background(), UserAction{Kind: ActionKindResolve, Token: resolveToken})
	if !IsInvalidActionToken(err) {
		t.Fatalf("closed case after token cleanup err = %v, want invalid token", err)
	}
	if IsCaseAlreadyClosed(ErrInvalidActionToken) || IsInvalidActionToken(ErrCaseAlreadyClosed) {
		t.Fatal("typed action errors must stay distinct")
	}
}

func tokensFromSend(t *testing.T, delivery effluent.Delivery) (string, string) {
	t.Helper()
	if len(delivery.AckActions) == 0 || len(delivery.ResolveActions) == 0 {
		t.Fatalf("missing action strings: %#v", delivery)
	}
	return tokenFromURL(delivery.AckActions[0]), tokenFromURL(delivery.ResolveActions[0])
}

func tokenFromURL(value string) string {
	parts := strings.Split(value, "/")
	return parts[len(parts)-1]
}

func TestRepeatedAckUpdatesAckedAt(t *testing.T) {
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
	opened := mustOpenCase(t, store, notice)
	ackToken, _ := tokensFromSend(t, out.sent()[0])
	if err := h.SubmitAction(context.Background(), UserAction{Kind: ActionKindAck, Token: ackToken}); err != nil {
		t.Fatal(err)
	}
	first, err := store.GetCaseAck(opened.ID, "slog", "ops")
	if err != nil {
		t.Fatal(err)
	}
	later := notice.Time.Add(2 * time.Minute)
	h.Now = func() time.Time { return later }
	if err := h.SubmitAction(context.Background(), UserAction{Kind: ActionKindAck, Token: ackToken}); err != nil {
		t.Fatal(err)
	}
	second, err := store.GetCaseAck(opened.ID, "slog", "ops")
	if err != nil {
		t.Fatal(err)
	}
	if first == nil || second == nil || !second.AckedAt.After(first.AckedAt) {
		t.Fatalf("repeated ack did not update acked_at: %#v %#v", first, second)
	}
}
