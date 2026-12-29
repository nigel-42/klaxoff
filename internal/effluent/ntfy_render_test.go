package effluent

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestNtfyRenderNoticePriorityAndTags(t *testing.T) {
	adapter := &ntfyAdapter{}
	cases := []struct {
		severity string
		priority int
		tag      string
	}{
		{"info", 2, "information_source"},
		{"warning", 3, "warning"},
		{"error", 4, "red_circle"},
		{"critical", 5, "rotating_light"},
	}
	for _, tc := range cases {
		payload, err := adapter.renderNtfyPayload(ntfyTargetConfig{Topic: "alerts"}, Delivery{
			Title: "Disk", Body: "low", Subject: "servers.nas", Source: "ops", Severity: tc.severity,
		})
		if err != nil {
			t.Fatal(err)
		}
		if payload.Title != "Disk" || payload.Priority != tc.priority || len(payload.Tags) != 1 || payload.Tags[0] != tc.tag {
			t.Fatalf("%s payload = %#v", tc.severity, payload)
		}
		if !strings.Contains(payload.Message, "low") || !strings.Contains(payload.Message, "servers.nas · source ops") {
			t.Fatalf("body = %q", payload.Message)
		}
	}
}

func TestNtfyRenderResolutionNotice(t *testing.T) {
	adapter := &ntfyAdapter{}
	payload, err := adapter.renderNtfyPayload(ntfyTargetConfig{Topic: "alerts"}, Delivery{
		Title: "Disk", Subject: "servers.nas", Source: "ops", Severity: "critical", ResolutionNotice: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if payload.Title != "Resolved: Disk" || payload.Priority != 2 || payload.Tags[0] != "white_check_mark" {
		t.Fatalf("resolution = %#v", payload)
	}
	if len(payload.Actions) != 0 {
		t.Fatalf("resolution actions = %#v", payload.Actions)
	}
}

func TestNtfyRenderDigestTitleAndLines(t *testing.T) {
	adapter := &ntfyAdapter{}
	payload, err := adapter.renderNtfyPayload(ntfyTargetConfig{Topic: "alerts"}, Delivery{
		Kind: "digest",
		Digest: []DigestItem{
			{Title: "Disk", Body: "low", Topic: "infra.storage", Severity: "warning"},
			{Title: "CPU", Body: "high", Topic: "infra.storage", Severity: "critical"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if payload.Title != "2 alerts on infra.storage" {
		t.Fatalf("title = %q", payload.Title)
	}
	if payload.Message != "Disk: low\nCPU: high" {
		t.Fatalf("message = %q", payload.Message)
	}
	if payload.Priority != 5 {
		t.Fatalf("priority = %d", payload.Priority)
	}
}

func TestTruncateNtfyBodyMultibyte(t *testing.T) {
	lines := []string{
		"alpha",
		"bravo café 🚨",
		"charlie more text that should not fit",
		"delta",
	}
	got := truncateNtfyBody(lines, 40)
	if len(got) > 40 {
		t.Fatalf("truncated length %d > 40: %q", len(got), got)
	}
	if !utf8.ValidString(got) {
		t.Fatalf("truncated body is not valid UTF-8: %q", got)
	}
	if !strings.Contains(got, "…and ") {
		t.Fatalf("missing truncation marker: %q", got)
	}
	if strings.Contains(got, "delta") {
		t.Fatalf("kept too many lines: %q", got)
	}
}
