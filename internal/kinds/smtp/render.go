package smtp

import (
	"fmt"
	"html"
	"strings"

	"github.com/nigel-42/klaxoff/internal/effluent"
)

const digestLimit = 40

type renderedMail struct {
	Subject string
	Text    string
	HTML    string
}

func (k *Kind) render(storeLevel func(effluent.Delivery) *int, cfg targetSettings, delivery effluent.Delivery) renderedMail {
	footer := mailFooter(delivery, storeLevel(delivery))
	var subject, text, htmlBody string
	switch {
	case delivery.ResolutionNotice || delivery.Kind == "resolution_notice":
		subject = "Resolved: " + delivery.Title
		text = footer
		htmlBody = "<p>" + html.EscapeString(footer) + "</p>"
	case delivery.Kind == "digest" || len(delivery.Digest) > 0:
		topic := delivery.Topic
		if topic == "" && len(delivery.Digest) > 0 {
			topic = delivery.Digest[0].Topic
		}
		subject = fmt.Sprintf("%d alerts on %s", len(delivery.Digest), topic)
		lines := digestLines(delivery)
		text = strings.Join(lines, "\n")
		if footer != "" {
			text += "\n" + footer
		}
		htmlBody = htmlLines(lines) + "<p>" + html.EscapeString(footer) + "</p>"
	default:
		title := delivery.Title
		if title == "" {
			title = delivery.Subject
		}
		subject = "[" + strings.ToUpper(delivery.Severity) + "] " + title
		text = strings.TrimSpace(delivery.Body)
		if footer != "" {
			if text != "" {
				text += "\n"
			}
			text += footer
		}
		htmlBody = "<p>" + html.EscapeString(strings.TrimSpace(delivery.Body)) + "</p><p>" + html.EscapeString(footer) + "</p>"
	}
	if links := actionLinks(cfg, delivery); links != "" {
		text += "\n" + links
		htmlBody += "<p>" + htmlLinks(cfg, delivery) + "</p>"
	}
	return renderedMail{Subject: sanitizeHeader(subject), Text: text, HTML: htmlBody}
}

func mailFooter(delivery effluent.Delivery, level *int) string {
	parts := make([]string, 0, 3)
	topic := delivery.Topic
	if topic == "" {
		topic = delivery.Subject
	}
	if strings.TrimSpace(topic) != "" {
		parts = append(parts, topic)
	}
	if strings.TrimSpace(delivery.Source) != "" {
		parts = append(parts, "source "+delivery.Source)
	}
	if level != nil {
		parts = append(parts, fmt.Sprintf("level %d", *level))
	}
	return strings.Join(parts, " · ")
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
	if len(lines) <= digestLimit {
		return lines
	}
	kept := lines[:digestLimit]
	return append(kept, fmt.Sprintf("…and %d more", len(lines)-digestLimit))
}

func htmlLines(lines []string) string {
	var b strings.Builder
	b.WriteString("<ul>")
	for _, line := range lines {
		b.WriteString("<li>")
		b.WriteString(html.EscapeString(line))
		b.WriteString("</li>")
	}
	b.WriteString("</ul>")
	return b.String()
}

func actionLinks(cfg targetSettings, delivery effluent.Delivery) string {
	if delivery.ResolutionNotice || delivery.Kind == "resolution_notice" {
		return ""
	}
	acks, resolves := delivery.AckActions, delivery.ResolveActions
	if delivery.Kind == "digest" || len(delivery.Digest) > 0 {
		acks, resolves = digestActions(delivery)
	}
	var parts []string
	for _, actionURL := range acks {
		parts = append(parts, "Ack: "+withActor(actionURL, cfg.Actor))
	}
	for _, actionURL := range resolves {
		parts = append(parts, "Resolve: "+withActor(actionURL, cfg.Actor))
	}
	return strings.Join(parts, "\n")
}

func htmlLinks(cfg targetSettings, delivery effluent.Delivery) string {
	acks, resolves := delivery.AckActions, delivery.ResolveActions
	if delivery.Kind == "digest" || len(delivery.Digest) > 0 {
		acks, resolves = digestActions(delivery)
	}
	var parts []string
	for _, actionURL := range acks {
		href := html.EscapeString(withActor(actionURL, cfg.Actor))
		parts = append(parts, `<a href="`+href+`">Ack</a>`)
	}
	for _, actionURL := range resolves {
		href := html.EscapeString(withActor(actionURL, cfg.Actor))
		parts = append(parts, `<a href="`+href+`">Resolve</a>`)
	}
	return strings.Join(parts, " ")
}

func digestActions(delivery effluent.Delivery) ([]string, []string) {
	for i := len(delivery.Digest) - 1; i >= 0; i-- {
		item := delivery.Digest[i]
		if len(item.AckActions) > 0 || len(item.ResolveActions) > 0 {
			return item.AckActions, item.ResolveActions
		}
	}
	return delivery.AckActions, delivery.ResolveActions
}

func withActor(raw, actor string) string {
	if strings.TrimSpace(actor) == "" {
		return raw
	}
	sep := "?"
	if strings.Contains(raw, "?") {
		sep = "&"
	}
	return raw + sep + "actor=" + strings.ReplaceAll(actor, " ", "%20")
}

func sanitizeHeader(value string) string {
	value = strings.ReplaceAll(value, "\r", " ")
	value = strings.ReplaceAll(value, "\n", " ")
	return value
}
