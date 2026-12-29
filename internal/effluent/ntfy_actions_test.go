package effluent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNtfyActionsPostAckAndResolve(t *testing.T) {
	var payload ntfyPublish
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &payload)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	adapter := preparedNtfy(t, srv.URL, "")
	err := adapter.Send(context.Background(), Delivery{
		Target:         "will",
		Title:          "Disk",
		Body:           "low",
		Severity:       "critical",
		AckActions:     []string{"http://127.0.0.1:8081/v1/ack/tok"},
		ResolveActions: []string{"http://127.0.0.1:8081/v1/resolve/tok"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(payload.Actions) != 2 {
		t.Fatalf("actions = %#v", payload.Actions)
	}
	if payload.Actions[0].Label != "Ack" || payload.Actions[0].Method != "POST" || !payload.Actions[0].Clear {
		t.Fatalf("ack action = %#v", payload.Actions[0])
	}
	if payload.Actions[0].Body != "actor=will" {
		t.Fatalf("ack body = %q", payload.Actions[0].Body)
	}
	if payload.Actions[1].Label != "Resolve" || payload.Actions[1].URL != "http://127.0.0.1:8081/v1/resolve/tok" {
		t.Fatalf("resolve action = %#v", payload.Actions[1])
	}
}

func TestNtfySendWithoutActions(t *testing.T) {
	var payload ntfyPublish
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &payload)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	adapter := preparedNtfy(t, srv.URL, "")
	if err := adapter.Send(context.Background(), Delivery{Target: "will", Title: "Disk", Body: "low", Severity: "warning"}); err != nil {
		t.Fatal(err)
	}
	if len(payload.Actions) != 0 {
		t.Fatalf("expected no actions, got %#v", payload.Actions)
	}
}

func TestNtfyDigestUsesNewestItemActions(t *testing.T) {
	actions := ntfyActions(ntfyTargetConfig{Actor: "will"}, Delivery{
		Kind: "digest",
		Digest: []DigestItem{
			{Title: "old"},
			{Title: "new", AckActions: []string{"http://ack"}, ResolveActions: []string{"http://resolve"}},
		},
	})
	if len(actions) != 2 || actions[0].URL != "http://ack" || actions[1].URL != "http://resolve" {
		t.Fatalf("digest actions = %#v", actions)
	}
}

func TestNtfyResolutionHasNoActions(t *testing.T) {
	actions := ntfyActions(ntfyTargetConfig{Actor: "will"}, Delivery{
		ResolutionNotice: true,
		AckActions:       []string{"http://ack"},
		ResolveActions:   []string{"http://resolve"},
	})
	if len(actions) != 0 {
		t.Fatalf("resolution actions = %#v", actions)
	}
}
