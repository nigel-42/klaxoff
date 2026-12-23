package core

import (
	"testing"
	"time"
)

func TestNotifyAndResolveUseInternalFormat(t *testing.T) {
	when := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	notify := Notice{
		ID:       "n-1",
		Source:   "https://status.example/hypervisor1",
		Type:     TypeNotify,
		Subject:  "hypervisor1/disk6/low-space",
		Time:     when,
		Topic:    "infra.storage",
		Severity: "critical",
		Data: NoticeData{
			Title: "Disk low",
			Body:  "disk6 is under 5%",
			Extra: map[string]any{"host": "hypervisor1"},
		},
	}
	if err := notify.Validate(); err != nil {
		t.Fatalf("valid notify: %v", err)
	}
	if notify.Type != "klaxoff.notify" {
		t.Fatalf("notify type = %q", notify.Type)
	}
	if notify.SeverityDecrease {
		t.Fatal("severitydecrease should default to false")
	}

	resolve := Notice{
		ID:      "r-1",
		Source:  notify.Source,
		Type:    TypeResolve,
		Subject: notify.Subject,
		Time:    when,
	}
	if err := resolve.Validate(); err != nil {
		t.Fatalf("valid resolve: %v", err)
	}
	if resolve.Type != "klaxoff.resolve" {
		t.Fatalf("resolve type = %q", resolve.Type)
	}
}

func TestNoticeMissingRequiredFieldIsInvalid(t *testing.T) {
	when := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	validNotify := Notice{
		ID:       "n-1",
		Source:   "https://status.example/hypervisor1",
		Type:     TypeNotify,
		Subject:  "hypervisor1/disk6/low-space",
		Time:     when,
		Topic:    "infra.storage",
		Severity: "critical",
	}

	cases := []struct {
		name   string
		mutate func(*Notice)
	}{
		{"id", func(n *Notice) { n.ID = "" }},
		{"source", func(n *Notice) { n.Source = "" }},
		{"type", func(n *Notice) { n.Type = "" }},
		{"subject", func(n *Notice) { n.Subject = "" }},
		{"time", func(n *Notice) { n.Time = time.Time{} }},
		{"topic", func(n *Notice) { n.Topic = "" }},
		{"severity", func(n *Notice) { n.Severity = "" }},
		{"unknown severity", func(n *Notice) { n.Severity = "fatal" }},
	}
	for _, tc := range cases {
		n := validNotify
		tc.mutate(&n)
		err := n.Validate()
		if !IsInvalid(err) {
			t.Fatalf("missing %s: err = %v, want invalid", tc.name, err)
		}
	}

	resolve := Notice{
		ID:      "r-1",
		Source:  validNotify.Source,
		Type:    TypeResolve,
		Subject: validNotify.Subject,
		Time:    when,
	}
	resolve.Subject = ""
	if err := resolve.Validate(); !IsInvalid(err) {
		t.Fatalf("resolve missing subject: err = %v, want invalid", err)
	}

	unknown := validNotify
	unknown.Type = "klaxoff.ack"
	if err := unknown.Validate(); !IsInvalid(err) {
		t.Fatalf("user action type: err = %v, want invalid", err)
	}
}

func TestFixedSeverityOrder(t *testing.T) {
	order := []string{SeverityInfo, SeverityWarning, SeverityError, SeverityCritical}
	for i, severity := range order {
		if !IsValidSeverity(severity) {
			t.Fatalf("%q should be valid", severity)
		}
		if SeverityRank(severity) != i {
			t.Fatalf("rank(%q) = %d, want %d", severity, SeverityRank(severity), i)
		}
		n := Notice{
			ID:       "n-1",
			Source:   "src",
			Type:     TypeNotify,
			Subject:  "subj",
			Time:     time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC),
			Topic:    "infra.storage",
			Severity: severity,
		}
		if err := n.Validate(); err != nil {
			t.Fatalf("valid severity %q: %v", severity, err)
		}
	}
	if IsValidSeverity("warn") || IsValidSeverity("CRITICAL") || IsValidSeverity("fatal") {
		t.Fatal("severity outside the fixed set should be invalid")
	}
}
