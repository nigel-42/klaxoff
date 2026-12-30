package discord

import (
	"strings"
	"testing"

	"github.com/nigel-42/klaxoff/internal/effluent"
)

func TestDiscordRenderingSeveritiesFooterAndLinks(t *testing.T) {
	k := &Kind{}
	cfg := targetSettings{Mention: "42", MentionType: "role", MentionMinSeverity: "error", Actor: "will"}
	for _, severity := range []string{"info", "warning", "error", "critical"} {
		payload := k.render(cfg, effluent.Delivery{
			Title: "Disk", Body: "low", Topic: "servers.nas", Source: "ops", Severity: severity,
			AckActions: []string{"http://ack.example/v1/ack/tok"}, ResolveActions: []string{"http://ack.example/v1/resolve/tok"},
		})
		if len(payload.Embeds) != 1 || payload.Embeds[0].Title != "Disk" || payload.Embeds[0].Color != severityColor(severity) {
			t.Fatalf("%s embed = %#v", severity, payload.Embeds)
		}
		if payload.Embeds[0].Footer == nil || payload.Embeds[0].Footer.Text != "servers.nas · source ops" {
			t.Fatalf("%s footer = %#v", severity, payload.Embeds[0].Footer)
		}
		if !strings.Contains(payload.Embeds[0].Description, "[Ack](http://ack.example/v1/ack/tok?actor=will)") {
			t.Fatalf("%s links = %q", severity, payload.Embeds[0].Description)
		}
		wantMention := severity == "error" || severity == "critical"
		if wantMention {
			if payload.Content != "<@&42>" || len(payload.AllowedMentions.Roles) != 1 || payload.AllowedMentions.Roles[0] != "42" {
				t.Fatalf("%s mention = %#v", severity, payload)
			}
		} else if payload.Content != "" || len(payload.AllowedMentions.Roles) != 0 || len(payload.AllowedMentions.Users) != 0 {
			t.Fatalf("%s mentioned below threshold: %#v", severity, payload)
		}
		if len(payload.AllowedMentions.Parse) != 0 {
			t.Fatalf("allowed_mentions parse = %#v", payload.AllowedMentions.Parse)
		}
	}
}

func TestDiscordDigestTruncationAndResolution(t *testing.T) {
	k := &Kind{}
	lines := make([]effluent.DigestItem, 0, 40)
	for i := 0; i < 40; i++ {
		lines = append(lines, effluent.DigestItem{Title: strings.Repeat("alert ", 30), Body: "body", Severity: "warning", Topic: "servers.nas"})
	}
	payload := k.render(targetSettings{}, effluent.Delivery{Kind: "digest", Topic: "servers.nas", Digest: lines})
	if payload.Embeds[0].Title != "40 alerts on servers.nas" {
		t.Fatalf("title = %q", payload.Embeds[0].Title)
	}
	if !strings.Contains(payload.Embeds[0].Description, "…and ") || len([]rune(payload.Embeds[0].Description)) > embedDescriptionLimit {
		t.Fatalf("digest description length %d", len([]rune(payload.Embeds[0].Description)))
	}
	resolved := k.render(targetSettings{Mention: "42", MentionType: "user", MentionMinSeverity: "info"}, effluent.Delivery{
		ResolutionNotice: true, Title: "Disk", Topic: "servers.nas", Source: "ops", Severity: "critical",
		AckActions: []string{"http://ack.example/v1/ack/tok"},
	})
	if resolved.Embeds[0].Title != "Resolved: Disk" || resolved.Embeds[0].Color != 0x2ecc71 {
		t.Fatalf("resolution = %#v", resolved.Embeds[0])
	}
	if resolved.Content != "" || strings.Contains(resolved.Embeds[0].Description, "Ack") {
		t.Fatalf("resolution kept mention or links: %#v", resolved)
	}
}

func TestDiscordOmitsLinksWithoutAckActions(t *testing.T) {
	payload := (&Kind{}).render(targetSettings{}, effluent.Delivery{Title: "Disk", Body: "low", Severity: "info"})
	if strings.Contains(payload.Embeds[0].Description, "Ack") || strings.Contains(payload.Embeds[0].Description, "Resolve") {
		t.Fatalf("unexpected links: %q", payload.Embeds[0].Description)
	}
}
