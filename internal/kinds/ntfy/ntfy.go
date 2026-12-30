// Package ntfy is the compiled-in ntfy effluent kind.
package ntfy

import (
	"context"
	"fmt"
	"net/http"

	"github.com/nigel-42/klaxoff/internal/effluent"
	"github.com/nigel-42/klaxoff/internal/kind"
	"github.com/nigel-42/klaxoff/internal/kinds/shared"
	"github.com/nigel-42/klaxoff/internal/storage"
)

func init() {
	kind.Register(&Kind{})
}

// Kind publishes deliveries to an ntfy server.
type Kind struct {
	store  storage.Storage
	client *http.Client
}

type targetSettings struct {
	ServerURL   string `json:"server_url" format:"url" default:"https://ntfy.sh"`
	Topic       string `json:"topic" required:"true" pattern:"^[-_A-Za-z0-9]{1,64}$"`
	AccessToken string `json:"access_token" secret:"true"`
	Actor       string `json:"actor"`
	ClickURL    string `json:"click_url" format:"url"`
}

func (targetSettings) Describe() map[string]kind.FieldDesc {
	return map[string]kind.FieldDesc{
		"server_url":   {Label: "Server URL"},
		"topic":        {Label: "Topic"},
		"access_token": {Label: "Access token"},
		"actor":        {Label: "Actor"},
		"click_url":    {Label: "Click URL", Advanced: true},
	}
}

func (k *Kind) Name() string         { return "ntfy" }
func (k *Kind) Label() string        { return "ntfy" }
func (k *Kind) Description() string  { return "Publish deliveries to an ntfy server" }
func (k *Kind) Directions() []string { return []string{kind.DirectionEffluent} }
func (k *Kind) RowTypes() []string   { return []string{kind.RowTarget} }
func (k *Kind) Settings() any        { return &shared.RetrySettings{} }
func (k *Kind) Row(string) any       { return &targetSettings{} }
func (k *Kind) DescribeSettings() map[string]kind.FieldDesc {
	return shared.RetrySettings{}.Describe()
}
func (k *Kind) DescribeRow(string) map[string]kind.FieldDesc {
	return targetSettings{}.Describe()
}
func (k *Kind) ValidateSettings(any) []kind.FieldError    { return nil }
func (k *Kind) ValidateRow(string, any) []kind.FieldError { return nil }
func (k *Kind) HasWorker() bool                           { return false }
func (k *Kind) Actions() []kind.Action {
	return []kind.Action{{Name: "send_test", Label: "Send test", Scope: kind.ScopeItem}}
}

// BindStore records the store used by this kind.
func (k *Kind) BindStore(store storage.Storage) {
	k.store = store
	k.client = http.DefaultClient
}

func (k *Kind) Send(ctx context.Context, target kind.Row, delivery any) error {
	d, ok := delivery.(effluent.Delivery)
	if !ok {
		return fmt.Errorf("ntfy delivery type")
	}
	cfg := targetSettings{}
	_ = kind.DecodeMap(&cfg, shared.MergeMaps(target.Settings, target.Secrets))
	if cfg.ServerURL == "" {
		cfg.ServerURL = defaultNtfyServerURL
	}
	client := k.client
	if client == nil {
		client = http.DefaultClient
	}
	tc := targetConfig{ServerURL: cfg.ServerURL, Topic: cfg.Topic, AccessToken: cfg.AccessToken, Actor: cfg.Actor, ClickURL: cfg.ClickURL}
	payload, err := k.renderNtfyPayload(tc, d)
	if err != nil {
		return err
	}
	payload.Actions = ntfyActions(tc, d)
	return publishNtfy(ctx, client, tc, payload)
}

func (k *Kind) RunAction(ctx context.Context, name string, row *kind.Row, input map[string]any) kind.ActionResult {
	if name != "send_test" || row == nil {
		return kind.ActionResult{Message: "unknown action"}
	}
	err := k.Send(ctx, *row, effluent.Delivery{Title: "Klaxoff test", Body: "This is a test message", Subject: "test", Source: "klaxoff", Topic: "klaxoff.test", Severity: "info", Target: row.Name, Adapter: "ntfy"})
	if err != nil {
		return kind.ActionResult{Message: err.Error()}
	}
	return kind.ActionResult{OK: true, Message: "test sent"}
}
