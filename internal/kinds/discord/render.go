package discord

import (
	"fmt"
	"strings"

	"github.com/nigel-42/klaxoff/internal/effluent"
)

const (
	embedTitleLimit       = 256
	embedDescriptionLimit = 4096
	embedFooterLimit      = 2048
	embedTotalLimit       = 6000
	contentLimit          = 2000
)

type webhookPayload struct {
	Content         string          `json:"content,omitempty"`
	Username        string          `json:"username,omitempty"`
	AvatarURL       string          `json:"avatar_url,omitempty"`
	Embeds          []embed         `json:"embeds"`
	AllowedMentions allowedMentions `json:"allowed_mentions"`
}

type embed struct {
	Title       string       `json:"title,omitempty"`
	Description string       `json:"description,omitempty"`
	Color       int          `json:"color"`
	Footer      *embedFooter `json:"footer,omitempty"`
}

type embedFooter struct {
	Text string `json:"text"`
}

type allowedMentions struct {
	Parse []string `json:"parse"`
	Users []string `json:"users,omitempty"`
	Roles []string `json:"roles,omitempty"`
}

func (k *Kind) render(cfg targetSettings, delivery effluent.Delivery) webhookPayload {
	payload := webhookPayload{
		Username:  cfg.Username,
		AvatarURL: cfg.AvatarURL,
		AllowedMentions: allowedMentions{
			Parse: []string{},
		},
	}
	item := embed{Color: severityColor(delivery.Severity)}
	switch {
	case delivery.ResolutionNotice || delivery.Kind == "resolution_notice":
		item.Title = "Resolved: " + delivery.Title
		item.Description = k.footer(delivery)
		item.Color = 0x2ecc71
	case delivery.Kind == "digest" || len(delivery.Digest) > 0:
		topic := digestTopic(delivery)
		item.Title = fmt.Sprintf("%d alerts on %s", len(delivery.Digest), topic)
		item.Description = truncateDigest(digestLines(delivery), embedDescriptionLimit)
		item.Color = severityColor(digestSeverity(delivery))
		item.Footer = footerOf(k.footer(delivery))
	default:
		item.Title = delivery.Title
		if item.Title == "" {
			item.Title = delivery.Subject
		}
		item.Description = strings.TrimSpace(delivery.Body)
		item.Footer = footerOf(k.footer(delivery))
	}
	item.Title = clip(item.Title, embedTitleLimit)
	item.Description = clip(item.Description, embedDescriptionLimit)
	if item.Footer != nil {
		item.Footer.Text = clip(item.Footer.Text, embedFooterLimit)
	}
	payload.Embeds = []embed{item}
	if mention := mentionText(cfg, delivery); mention != "" {
		payload.Content = mention
		if cfg.MentionType == "role" {
			payload.AllowedMentions.Roles = []string{cfg.Mention}
		} else {
			payload.AllowedMentions.Users = []string{cfg.Mention}
		}
	}
	if links := actionLinks(cfg, delivery); links != "" {
		if payload.Embeds[0].Description == "" {
			payload.Embeds[0].Description = links
		} else {
			payload.Embeds[0].Description += "\n" + links
		}
		payload.Embeds[0].Description = clip(payload.Embeds[0].Description, embedDescriptionLimit)
	}
	return payload
}

func footerOf(text string) *embedFooter {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	return &embedFooter{Text: text}
}

func (k *Kind) footer(delivery effluent.Delivery) string {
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
	if level := k.lookupLevel(delivery); level != nil {
		parts = append(parts, fmt.Sprintf("level %d", *level))
	}
	return strings.Join(parts, " · ")
}

func (k *Kind) lookupLevel(delivery effluent.Delivery) *int {
	if delivery.CaseID == nil || k.store == nil {
		return nil
	}
	open, err := k.store.GetCase(*delivery.CaseID)
	if err != nil || open == nil {
		return nil
	}
	level := open.EscalationLevel
	return &level
}

func mentionText(cfg targetSettings, delivery effluent.Delivery) string {
	if cfg.Mention == "" || delivery.ResolutionNotice || delivery.Kind == "resolution_notice" {
		return ""
	}
	severity := delivery.Severity
	if delivery.Kind == "digest" || len(delivery.Digest) > 0 {
		severity = digestSeverity(delivery)
	}
	if severityRank(severity) < severityRank(cfg.MentionMinSeverity) {
		return ""
	}
	if cfg.MentionType == "role" {
		return "<@&" + cfg.Mention + ">"
	}
	return "<@" + cfg.Mention + ">"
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
		parts = append(parts, "[Ack]("+withActor(actionURL, cfg.Actor)+")")
	}
	for _, actionURL := range resolves {
		parts = append(parts, "[Resolve]("+withActor(actionURL, cfg.Actor)+")")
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

func severityColor(severity string) int {
	switch severity {
	case "info":
		return 0x3498db
	case "warning":
		return 0xf1c40f
	case "error":
		return 0xe67e22
	case "critical":
		return 0xe74c3c
	default:
		return 0x95a5a6
	}
}

func severityRank(severity string) int {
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

func digestTopic(delivery effluent.Delivery) string {
	if delivery.Topic != "" {
		return delivery.Topic
	}
	if len(delivery.Digest) > 0 {
		return delivery.Digest[0].Topic
	}
	return ""
}

func digestSeverity(delivery effluent.Delivery) string {
	best := ""
	bestRank := -1
	for _, item := range delivery.Digest {
		if rank := severityRank(item.Severity); rank > bestRank {
			bestRank = rank
			best = item.Severity
		}
	}
	return best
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

func truncateDigest(lines []string, limit int) string {
	body := strings.Join(lines, "\n")
	if len([]rune(body)) <= limit {
		return body
	}
	kept := []string{}
	for _, line := range lines {
		next := append(append([]string{}, kept...), line)
		left := len(lines) - len(next)
		nextBody := strings.Join(next, "\n")
		if left == 0 {
			if len([]rune(nextBody)) <= limit {
				return nextBody
			}
			break
		}
		marked := nextBody + "\n" + fmt.Sprintf("…and %d more", left)
		if len([]rune(marked)) <= limit {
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
		return clip(suffix, limit)
	}
	return clip(strings.Join(kept, "\n")+"\n"+suffix, limit)
}

func clip(s string, limit int) string {
	runes := []rune(s)
	if len(runes) <= limit {
		return s
	}
	return string(runes[:limit])
}
