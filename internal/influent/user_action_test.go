package influent

import (
	"context"
	"testing"
)

type stubUserActionAdapter struct {
	stubAdapter
	formatted []ActionFormatRequest
}

func (s *stubUserActionAdapter) FormatAction(ctx context.Context, req ActionFormatRequest) (string, error) {
	s.formatted = append(s.formatted, req)
	return "https://ack.example/" + req.Kind + "/" + req.Token, nil
}

type recordingActionSink struct {
	actions []UserAction
}

func (s *recordingActionSink) SubmitAction(ctx context.Context, action UserAction) error {
	s.actions = append(s.actions, action)
	return nil
}

func TestUserActionAdapterIsOptional(t *testing.T) {
	var adapter Adapter = stubAdapter{name: "http"}
	if _, ok := adapter.(UserActionAdapter); ok {
		t.Fatal("source-only adapter unexpectedly implements UserActionAdapter")
	}

	dual := &stubUserActionAdapter{stubAdapter: stubAdapter{name: "http-ack"}}
	var user UserActionAdapter = dual
	got, err := user.FormatAction(context.Background(), ActionFormatRequest{
		Kind: ActionKindAck, Token: "tok", AckSource: "web",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got != "https://ack.example/ack/tok" {
		t.Fatalf("FormatAction = %q", got)
	}
}

func TestActionSinkReceivesUserAction(t *testing.T) {
	sink := &recordingActionSink{}
	if err := sink.SubmitAction(context.Background(), UserAction{Kind: ActionKindResolve, Token: "tok", Actor: "will"}); err != nil {
		t.Fatal(err)
	}
	if len(sink.actions) != 1 || sink.actions[0].Kind != ActionKindResolve || sink.actions[0].Actor != "will" {
		t.Fatalf("actions = %#v", sink.actions)
	}
}

func TestOptionsCarryActionSinkAndAckSourcePublisher(t *testing.T) {
	opts := Options{
		ActionSink:         &recordingActionSink{},
		AckSourcePublisher: stubAckPublisher{},
	}
	if opts.ActionSink == nil || opts.AckSourcePublisher == nil {
		t.Fatal("expected Options to carry action sink and ack source publisher")
	}
}

type stubAckPublisher struct{}

func (stubAckPublisher) PublishAckSources(ctx context.Context, ackSources []string) error {
	return nil
}
