// Package shared holds helpers used by compiled-in kinds.
package shared

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/nigel-42/klaxoff/internal/effluent"
	"github.com/nigel-42/klaxoff/internal/kind"
)

// RetrySettings are the shared effluent retry knobs.
type RetrySettings struct {
	Backoff                      time.Duration `json:"backoff" default:"1"`
	BackoffMax                   time.Duration `json:"backoff_max" default:"30"`
	GiveUpAfter                  time.Duration `json:"give_up_after" default:"60"`
	DeadAfterConsecutiveFailures int           `json:"dead_after_consecutive_failures" default:"10" min:"1"`
}

func (RetrySettings) Describe() map[string]kind.FieldDesc {
	return map[string]kind.FieldDesc{
		"backoff":                         {Label: "Backoff", Help: "Initial retry delay"},
		"backoff_max":                     {Label: "Backoff max"},
		"give_up_after":                   {Label: "Give up after"},
		"dead_after_consecutive_failures": {Label: "Dead after consecutive failures"},
	}
}

// ListenSettings are kind-wide listen settings.
type ListenSettings struct {
	Listen string `json:"listen" format:"hostport"`
}

func (ListenSettings) Describe() map[string]kind.FieldDesc {
	return map[string]kind.FieldDesc{"listen": {Label: "Listen address"}}
}

// SourceSettings are source row settings.
type SourceSettings struct {
	Key string `json:"key" secret:"true"`
}

func (SourceSettings) Describe() map[string]kind.FieldDesc {
	return map[string]kind.FieldDesc{"key": {Label: "API key"}}
}

// AckSourceSettings are ack-source row settings.
type AckSourceSettings struct {
	BaseURL string `json:"base_url" required:"true" format:"url"`
}

func (AckSourceSettings) Describe() map[string]kind.FieldDesc {
	return map[string]kind.FieldDesc{"base_url": {Label: "Base URL"}}
}

// MergeMaps copies settings and then secrets.
func MergeMaps(a, b map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range a {
		out[k] = v
	}
	for k, v := range b {
		out[k] = v
	}
	return out
}

// KindAdapter adapts an effluent kind to the core send interface.
type KindAdapter struct {
	Kind interface {
		Send(context.Context, kind.Row, any) error
	}
	Lookup func(name string) (kind.Row, bool)
}

func (a KindAdapter) Name() string                                                { return "" }
func (a KindAdapter) Prepare(context.Context, effluent.Options) error             { return nil }
func (a KindAdapter) Start(context.Context) error                                 { return nil }
func (a KindAdapter) Health(context.Context) error                                { return nil }
func (a KindAdapter) ValidateConfig(raw json.RawMessage) (json.RawMessage, error) { return raw, nil }
func (a KindAdapter) SupportsDeliveryReceipts() bool                              { return false }
func (a KindAdapter) Backoff(attempt int) time.Duration {
	delay := time.Second
	for i := 1; i < attempt; i++ {
		delay *= 2
		if delay >= 30*time.Second {
			return 30 * time.Second
		}
	}
	return delay
}
func (a KindAdapter) GiveUpAfter() time.Duration        { return time.Minute }
func (a KindAdapter) DeadAfterConsecutiveFailures() int { return 10 }
func (a KindAdapter) Send(ctx context.Context, delivery effluent.Delivery) error {
	row, ok := a.Lookup(delivery.Target)
	if !ok {
		return fmt.Errorf("unknown target %q", delivery.Target)
	}
	if !row.Enabled {
		return nil
	}
	return a.Kind.Send(ctx, row, delivery)
}
