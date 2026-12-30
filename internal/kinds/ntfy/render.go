package ntfy

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/nigel-42/klaxoff/internal/effluent"
)

func (a *Kind) renderNtfyPayload(target targetConfig, delivery effluent.Delivery) (ntfyPublish, error) {
	payload := ntfyPublish{
		Topic: target.Topic,
		Click: target.ClickURL,
	}
	switch {
	case delivery.ResolutionNotice || delivery.Kind == "resolution_notice":
		payload.Title = "Resolved: " + delivery.Title
		payload.Message = ntfyFooter(delivery.Subject, delivery.Source, a.lookupLevel(delivery))
		payload.Priority = 2
		payload.Tags = []string{"white_check_mark"}
	case delivery.Kind == "digest" || len(delivery.Digest) > 0:
		topic := digestTopic(delivery)
		payload.Title = fmt.Sprintf("%d alerts on %s", len(delivery.Digest), topic)
		payload.Message = truncateNtfyBody(digestLines(delivery), ntfyMaxBodyBytes)
		payload.Priority = digestPriority(delivery)
		payload.Tags = []string{ntfySeverityTag(digestSeverity(delivery))}
	default:
		payload.Title = delivery.Title
		payload.Message = ntfyNoticeBody(delivery.Body, delivery.Subject, delivery.Source, a.lookupLevel(delivery))
		payload.Priority = ntfyPriority(delivery.Severity)
		payload.Tags = []string{ntfySeverityTag(delivery.Severity)}
	}
	if payload.Title == "" {
		payload.Title = delivery.Subject
	}
	if payload.Message == "" {
		payload.Message = payload.Title
	}
	return payload, nil
}

func ntfyNoticeBody(body, subject, source string, level *int) string {
	footer := ntfyFooter(subject, source, level)
	body = strings.TrimSpace(body)
	if body == "" {
		return footer
	}
	if footer == "" {
		return body
	}
	return body + "\n" + footer
}

func ntfyFooter(subject, source string, level *int) string {
	parts := make([]string, 0, 3)
	if strings.TrimSpace(subject) != "" {
		parts = append(parts, subject)
	}
	if strings.TrimSpace(source) != "" {
		parts = append(parts, "source "+source)
	}
	if level != nil {
		parts = append(parts, fmt.Sprintf("level %d", *level))
	}
	return strings.Join(parts, " · ")
}

func (a *Kind) lookupLevel(delivery effluent.Delivery) *int {
	if delivery.CaseID == nil || a.store == nil {
		return nil
	}
	open, err := a.store.GetCase(*delivery.CaseID)
	if err != nil || open == nil {
		return nil
	}
	level := open.EscalationLevel
	return &level
}

func digestTopic(delivery effluent.Delivery) string {
	if delivery.Topic != "" {
		return delivery.Topic
	}
	if len(delivery.Digest) > 0 {
		return delivery.Digest[0].Topic
	}
	return ""
}

func digestLines(delivery effluent.Delivery) []string {
	lines := make([]string, 0, len(delivery.Digest))
	for _, item := range delivery.Digest {
		line := strings.TrimSpace(item.Title)
		if line == "" {
			line = item.Subject
		}
		if body := strings.TrimSpace(item.Body); body != "" {
			if line != "" {
				line += ": " + body
			} else {
				line = body
			}
		}
		lines = append(lines, line)
	}
	return lines
}

func digestSeverity(delivery effluent.Delivery) string {
	best := ""
	bestRank := -1
	for _, item := range delivery.Digest {
		rank := ntfySeverityRank(item.Severity)
		if rank > bestRank {
			bestRank = rank
			best = item.Severity
		}
	}
	return best
}

func digestPriority(delivery effluent.Delivery) int {
	return ntfyPriority(digestSeverity(delivery))
}

func ntfyPriority(severity string) int {
	switch severity {
	case "info":
		return 2
	case "warning":
		return 3
	case "error":
		return 4
	case "critical":
		return 5
	default:
		return 3
	}
}

func ntfySeverityTag(severity string) string {
	switch severity {
	case "info":
		return "information_source"
	case "warning":
		return "warning"
	case "error":
		return "red_circle"
	case "critical":
		return "rotating_light"
	default:
		return "warning"
	}
}

func ntfySeverityRank(severity string) int {
	switch severity {
	case "info":
		return 0
	case "warning":
		return 1
	case "error":
		return 2
	case "critical":
		return 3
	default:
		return -1
	}
}

func truncateNtfyBody(lines []string, limit int) string {
	body := strings.Join(lines, "\n")
	if len(body) <= limit {
		return body
	}
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		next := append(append([]string{}, kept...), line)
		left := len(lines) - len(next)
		nextBody := strings.Join(next, "\n")
		if left == 0 {
			if len(nextBody) <= limit {
				return nextBody
			}
			break
		}
		marked := nextBody + "\n" + fmt.Sprintf("…and %d more", left)
		if len(marked) <= limit {
			kept = next
			continue
		}
		break
	}
	omitted := len(lines) - len(kept)
	if omitted == 0 {
		omitted = 1
		if len(kept) > 0 {
			kept = kept[:len(kept)-1]
			omitted = len(lines) - len(kept)
		}
	}
	suffix := fmt.Sprintf("…and %d more", omitted)
	if len(kept) == 0 {
		return trimToBytes(suffix, limit)
	}
	out := strings.Join(kept, "\n") + "\n" + suffix
	if len(out) <= limit {
		return out
	}
	return trimToBytes(out, limit)
}

func trimToBytes(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit]
}
