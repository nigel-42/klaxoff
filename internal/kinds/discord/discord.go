// Package discord is the compiled-in Discord webhook effluent kind.
package discord

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/nigel-42/klaxoff/internal/effluent"
	"github.com/nigel-42/klaxoff/internal/kind"
	"github.com/nigel-42/klaxoff/internal/kinds/shared"
	"github.com/nigel-42/klaxoff/internal/storage"
)

func init() {
	kind.Register(&Kind{})
}

var snowflake = regexp.MustCompile(`^[0-9]{1,20}$`)

// Kind posts deliveries to a Discord webhook.
type Kind struct {
	store  storage.Storage
	client *http.Client
}

type targetSettings struct {
	WebhookURL         string `json:"webhook_url" required:"true" secret:"true" format:"url"`
	Username           string `json:"username"`
	AvatarURL          string `json:"avatar_url" format:"url"`
	Mention            string `json:"mention" pattern:"^[0-9]{1,20}$"`
	MentionType        string `json:"mention_type" enum:"user|User,role|Role"`
	MentionMinSeverity string `json:"mention_min_severity" default:"critical" enum:"info|Info,warning|Warning,error|Error,critical|Critical"`
	Actor              string `json:"actor"`
}

func (targetSettings) Describe() map[string]kind.FieldDesc {
	return map[string]kind.FieldDesc{
		"webhook_url":          {Label: "Webhook URL", Help: "Discord webhook URL. Stored as a secret because it contains the token."},
		"username":             {Label: "Username", Help: "Optional override of the webhook display name"},
		"avatar_url":           {Label: "Avatar URL"},
		"mention":              {Label: "Mention", Help: "Discord user or role id. Set mention type to user or role."},
		"mention_type":         {Label: "Mention type", Help: "user renders <@id>; role renders <@&id>"},
		"mention_min_severity": {Label: "Mention minimum severity"},
		"actor":                {Label: "Actor"},
	}
}

func (k *Kind) Name() string         { return "discord" }
func (k *Kind) Label() string        { return "Discord" }
func (k *Kind) Description() string  { return "Post deliveries to a Discord webhook" }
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
func (k *Kind) ValidateSettings(any) []kind.FieldError { return nil }
func (k *Kind) ValidateRow(_ string, settings any) []kind.FieldError {
	row, _ := settings.(*targetSettings)
	if row == nil {
		return nil
	}
	var errs []kind.FieldError
	if row.Mention != "" && !snowflake.MatchString(row.Mention) {
		errs = append(errs, kind.FieldError{Field: "mention", Message: "must be a Discord user or role id"})
	}
	if row.Mention != "" && row.MentionType != "user" && row.MentionType != "role" {
		errs = append(errs, kind.FieldError{Field: "mention_type", Message: "must be user or role when mention is set"})
	}
	if row.Mention == "" && row.MentionType != "" {
		errs = append(errs, kind.FieldError{Field: "mention", Message: "is required when mention type is set"})
	}
	if row.WebhookURL != "" {
		parsed, err := url.Parse(row.WebhookURL)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			errs = append(errs, kind.FieldError{Field: "webhook_url", Message: "must be an http or https URL"})
		}
	}
	return errs
}
func (k *Kind) HasWorker() bool { return false }
func (k *Kind) Actions() []kind.Action {
	return []kind.Action{
		{Name: "send_test", Label: "Send test", Scope: kind.ScopeItem},
		{Name: "verify_connection", Label: "Verify connection", Scope: kind.ScopeItem},
	}
}

// BindStore records the store used by this kind.
func (k *Kind) BindStore(store storage.Storage) {
	k.store = store
	k.client = &http.Client{}
}

func (k *Kind) target(row kind.Row) targetSettings {
	cfg := targetSettings{}
	_ = kind.DecodeMap(&cfg, shared.MergeMaps(row.Settings, row.Secrets))
	if cfg.MentionMinSeverity == "" {
		cfg.MentionMinSeverity = "critical"
	}
	return cfg
}

func (k *Kind) Send(ctx context.Context, target kind.Row, delivery any) error {
	d, ok := delivery.(effluent.Delivery)
	if !ok {
		return fmt.Errorf("discord delivery type")
	}
	cfg := k.target(target)
	payload := k.render(cfg, d)
	return k.post(ctx, cfg, payload)
}

func (k *Kind) RunAction(ctx context.Context, name string, row *kind.Row, input map[string]any) kind.ActionResult {
	if row == nil {
		return kind.ActionResult{Message: "item action requires a target"}
	}
	cfg := k.target(*row)
	switch name {
	case "send_test":
		err := k.Send(ctx, *row, effluent.Delivery{
			Title: "Klaxoff test", Body: "This is a test message", Subject: "test",
			Source: "klaxoff", Topic: "klaxoff.test", Severity: "info", Target: row.Name, Adapter: "discord",
		})
		if err != nil {
			return kind.ActionResult{Message: publicError(err)}
		}
		return kind.ActionResult{OK: true, Message: "test sent"}
	case "verify_connection":
		if err := k.verify(ctx, cfg); err != nil {
			return kind.ActionResult{Message: publicError(err)}
		}
		return kind.ActionResult{OK: true, Message: "webhook reachable"}
	default:
		return kind.ActionResult{Message: "unknown action"}
	}
}

func publicError(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	if strings.Contains(msg, "http://") || strings.Contains(msg, "https://") {
		return "discord request failed"
	}
	return msg
}
