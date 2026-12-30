// Package shared holds helpers used by compiled-in kinds.
package shared

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/nigel-42/klaxoff/internal/core"
	"github.com/nigel-42/klaxoff/internal/effluent"
	"github.com/nigel-42/klaxoff/internal/influent"
	"github.com/nigel-42/klaxoff/internal/kind"
	"github.com/nigel-42/klaxoff/internal/storage"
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

// RotateSourceKey generates, stores, and returns a new source key.
func RotateSourceKey(store storage.Storage, table, name string, row *kind.Row) kind.ActionResult {
	if name != "rotate_key" || row == nil || store == nil {
		return kind.ActionResult{Message: "unknown action"}
	}
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return kind.ActionResult{Message: err.Error()}
	}
	plain := hex.EncodeToString(buf)
	stored, err := store.GetKindRow(table, row.ID)
	if err != nil || stored == nil {
		return kind.ActionResult{Message: "source not found"}
	}
	secrets, _ := storage.DecodeJSONMap(stored.Secrets)
	secrets["key"] = plain
	raw, err := json.Marshal(secrets)
	if err != nil {
		return kind.ActionResult{Message: err.Error()}
	}
	stored.Secrets = string(raw)
	if err := store.SaveKindRow(table, *stored); err != nil {
		return kind.ActionResult{Message: err.Error()}
	}
	return kind.ActionResult{OK: true, Message: plain}
}

// KeysFromRows builds hashed HTTP keys from enabled source rows.
func KeysFromRows(rows []kind.Row, requireEnabled bool) influent.HTTPRuntimeConfig {
	cfg := influent.HTTPRuntimeConfig{}
	for _, row := range rows {
		plain, _ := row.Secrets["key"].(string)
		if plain == "" || (requireEnabled && !row.Enabled) {
			continue
		}
		entry, err := influent.HashAPIKey(plain, []string{row.Name})
		if err != nil {
			continue
		}
		cfg.Keys = append(cfg.Keys, entry)
	}
	return cfg
}

type sinkAdapter struct{ sink kind.NoticeSink }

func (s sinkAdapter) Submit(ctx context.Context, notice core.Notice) error {
	if s.sink == nil {
		return fmt.Errorf("sink unavailable")
	}
	return s.sink.Submit(ctx, notice)
}

type actionAdapter struct{ sink kind.ActionSink }

func (s actionAdapter) SubmitAction(ctx context.Context, action core.UserAction) error {
	if s.sink == nil {
		return fmt.Errorf("action sink unavailable")
	}
	return s.sink.SubmitAction(ctx, action)
}

// NoticeSink adapts a kind sink to the influent notice handler.
func NoticeSink(sink kind.NoticeSink) influent.Sink { return sinkAdapter{sink} }

// ActionSink adapts a kind action sink to the influent action handler.
func ActionSink(sink kind.ActionSink) influent.ActionSink { return actionAdapter{sink} }

// Serve runs an HTTP listener until ctx is cancelled.
func Serve(ctx context.Context, ln net.Listener, mux http.Handler) error {
	server := &http.Server{Handler: mux}
	errCh := make(chan error, 1)
	go func() {
		err := server.Serve(ln)
		if err != nil && err != http.ErrServerClosed {
			errCh <- err
			return
		}
		errCh <- nil
	}()
	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
		<-errCh
		return nil
	case err := <-errCh:
		return err
	}
}
