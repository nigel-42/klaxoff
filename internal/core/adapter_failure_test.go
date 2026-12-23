package core

import "testing"

func TestAdapterFailureNoticeUsesCoreTopicAndSubject(t *testing.T) {
	notice := AdapterFailureNotice(DirectionInfluent, "http", SeverityWarning, "failed", "panic")
	if err := notice.Validate(); err != nil {
		t.Fatal(err)
	}
	if notice.Source != "klaxoffcore" || notice.Subject != "influent/http" || notice.Topic != "klaxoffcore.influent.http" {
		t.Fatalf("notice = %#v", notice)
	}
	if notice.Severity != "warning" {
		t.Fatalf("severity = %q", notice.Severity)
	}

	dead := AdapterFailureNotice(DirectionEffluent, "slog", SeverityCritical, "dead", "stopped")
	if dead.Topic != "klaxoffcore.effluent.slog" || dead.Subject != "effluent/slog" {
		t.Fatalf("effluent notice = %#v", dead)
	}

	resolve := AdapterRecoveryNotice(DirectionInfluent, "http")
	if err := resolve.Validate(); err != nil {
		t.Fatal(err)
	}
	if resolve.Type != TypeResolve || resolve.Subject != "influent/http" {
		t.Fatalf("resolve = %#v", resolve)
	}
}
