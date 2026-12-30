package ntfy

import (
	"github.com/nigel-42/klaxoff/internal/effluent"
	"log/slog"
	"net/url"
)

func ntfyActions(target targetConfig, delivery effluent.Delivery) []ntfyAction {
	if delivery.ResolutionNotice || delivery.Kind == "resolution_notice" {
		return nil
	}
	acks, resolves := delivery.AckActions, delivery.ResolveActions
	if delivery.Kind == "digest" || len(delivery.Digest) > 0 {
		acks, resolves = digestActions(delivery)
	}
	if len(acks) == 0 && len(resolves) == 0 {
		slog.Debug("ntfy send has no action links", "target", delivery.Target)
		return nil
	}
	body := "actor=" + url.QueryEscape(target.Actor)
	out := make([]ntfyAction, 0, len(acks)+len(resolves))
	for _, actionURL := range acks {
		out = append(out, ntfyHTTPAction("Ack", actionURL, body))
	}
	for _, actionURL := range resolves {
		out = append(out, ntfyHTTPAction("Resolve", actionURL, body))
	}
	return out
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

func ntfyHTTPAction(label, actionURL, body string) ntfyAction {
	return ntfyAction{
		Action: "http",
		Label:  label,
		URL:    actionURL,
		Method: "POST",
		Headers: map[string]string{
			"Content-Type": "application/x-www-form-urlencoded",
		},
		Body:  body,
		Clear: true,
	}
}
