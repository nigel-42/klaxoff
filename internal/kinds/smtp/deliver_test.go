package smtp

import (
	"context"
	"strings"
	"testing"

	"github.com/nigel-42/klaxoff/internal/effluent"
	"github.com/nigel-42/klaxoff/internal/kind"
)

func TestSMTPTargetValidation(t *testing.T) {
	k := &Kind{}
	if errs := kind.CompletenessErrors("smtp.target", k.Row("target"), k.DescribeRow("target")); len(errs) > 0 {
		t.Fatal(errs)
	}
	if errs := k.ValidateRow("target", &targetSettings{}); len(errs) == 0 {
		t.Fatal("expected empty recipients to fail")
	}
	if errs := k.ValidateRow("target", &targetSettings{To: []string{"not-an-email"}}); len(errs) == 0 {
		t.Fatal("expected invalid address to fail")
	}
}

func TestSMTPDeliveryRenderingAndLinks(t *testing.T) {
	server := startSMTP(t, smtpServerOpt{})
	k := boundKind(server, "none", nil)
	row := kind.Row{Name: "ops", Settings: map[string]any{"to": []string{"will@example.com", "sam@example.com"}, "actor": "will"}}
	err := k.Send(context.Background(), row, effluent.Delivery{
		Title: "Disk <full>", Body: "low & slow", Subject: "disk", Source: "ops", Topic: "servers.nas", Severity: "critical",
		AckActions: []string{"http://ack.example/v1/ack/tok"}, ResolveActions: []string{"http://ack.example/v1/resolve/tok"},
	})
	if err != nil {
		t.Fatal(err)
	}
	msg := server.last()
	for _, want := range []string{
		"Subject: [CRITICAL] Disk <full>",
		"will@example.com",
		"sam@example.com",
		"multipart/alternative",
		"low & slow",
		"low &amp; slow",
		"servers.nas · source ops",
		"Ack: http://ack.example/v1/ack/tok?actor=will",
		`href="http://ack.example/v1/ack/tok?actor=will"`,
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("message missing %q:\n%s", want, msg)
		}
	}
}

func TestSMTPDigestResolutionAndNoLinks(t *testing.T) {
	k := &Kind{}
	digest := make([]effluent.DigestItem, 0, 45)
	for i := 0; i < 45; i++ {
		digest = append(digest, effluent.DigestItem{Title: "Disk", Body: "low", Topic: "servers.nas"})
	}
	rendered := k.render(func(effluent.Delivery) *int { return nil }, targetSettings{}, effluent.Delivery{Kind: "digest", Topic: "servers.nas", Digest: digest})
	if rendered.Subject != "45 alerts on servers.nas" || !strings.Contains(rendered.Text, "…and 5 more") {
		t.Fatalf("digest = %#v", rendered)
	}
	resolved := k.render(func(effluent.Delivery) *int { return nil }, targetSettings{Actor: "will"}, effluent.Delivery{
		ResolutionNotice: true, Title: "Disk", Topic: "servers.nas", Source: "ops",
		AckActions: []string{"http://ack.example/v1/ack/tok"},
	})
	if resolved.Subject != "Resolved: Disk" || strings.Contains(resolved.Text, "Ack:") {
		t.Fatalf("resolution = %#v", resolved)
	}
	plain := k.render(func(effluent.Delivery) *int { return nil }, targetSettings{}, effluent.Delivery{Title: "Disk", Severity: "info", Body: "low"})
	if strings.Contains(plain.Text, "Ack:") {
		t.Fatalf("unexpected links: %s", plain.Text)
	}
}

func TestSMTPSendTestAndHeaderBreaks(t *testing.T) {
	server := startSMTP(t, smtpServerOpt{})
	k := boundKind(server, "none", nil)
	row := kind.Row{Name: "ops", Settings: map[string]any{"to": []any{"will@example.com"}}}
	if got := k.RunAction(context.Background(), "send_test", &row, nil); !got.OK {
		t.Fatalf("send test = %#v", got)
	}
	if server.messages() != 1 || !strings.Contains(server.last(), "Klaxoff test") {
		t.Fatalf("send test message = %q", server.last())
	}
	if got := sanitizeHeader("bad\r\nSubject: x"); strings.Contains(got, "\n") {
		t.Fatalf("header = %q", got)
	}
}

func (s *smtpServer) last() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.received) == 0 {
		return ""
	}
	return s.received[len(s.received)-1]
}
