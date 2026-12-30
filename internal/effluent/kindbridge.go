package effluent

import (
	"context"
	"net/http"
	"sync"

	"github.com/nigel-42/klaxoff/internal/storage"
)

// FormatSlogDelivery formats one delivery for a slog target.
func FormatSlogDelivery(delivery Delivery, format string) (string, error) {
	return formatSlogDelivery(delivery, format)
}

// WriteSlogRecord writes one formatted slog record.
func WriteSlogRecord(files map[string]*sync.Mutex, output, format string, limit int, record string) error {
	return (&slogAdapter{files: files}).writeRecord(slogTargetConfig{Output: output, Format: format, Limit: &limit}, record)
}

// PruneSlogFile trims a slog file to limit bytes.
func PruneSlogFile(path string, limit int) error {
	return pruneSlogFile(path, limit)
}

// NtfyTarget is the ntfy destination used by the compiled ntfy kind.
type NtfyTarget struct {
	ServerURL   string
	Topic       string
	AccessToken string
	Actor       string
	ClickURL    string
}

// DefaultNtfyServerURL is the public ntfy server.
const DefaultNtfyServerURL = defaultNtfyServerURL

// PublishNtfyDelivery renders and publishes one ntfy delivery.
func PublishNtfyDelivery(ctx context.Context, store storage.Storage, client *http.Client, target NtfyTarget, delivery Delivery) error {
	if client == nil {
		client = http.DefaultClient
	}
	adapter := &ntfyAdapter{store: store, client: client}
	cfg := ntfyTargetConfig{
		ServerURL:   target.ServerURL,
		Topic:       target.Topic,
		AccessToken: target.AccessToken,
		Actor:       target.Actor,
		ClickURL:    target.ClickURL,
	}
	payload, err := adapter.renderNtfyPayload(cfg, delivery)
	if err != nil {
		return err
	}
	payload.Actions = ntfyActions(cfg, delivery)
	return publishNtfy(ctx, client, cfg, payload)
}
