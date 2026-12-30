// Package slog is the compiled-in slog effluent kind.
package slog

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/nigel-42/klaxoff/internal/effluent"
	"github.com/nigel-42/klaxoff/internal/kind"
	"github.com/nigel-42/klaxoff/internal/kinds/shared"
	"github.com/nigel-42/klaxoff/internal/storage"
)

func init() {
	kind.Register(&Kind{})
}

// Kind writes deliveries to stdout, stderr, or a file.
type Kind struct {
	mu    sync.Mutex
	store storage.Storage
	files map[string]*sync.Mutex
}

type targetSettings struct {
	Output string `json:"output" required:"true"`
	Format string `json:"format" default:"text" enum:"text|Text,json|JSON"`
	Limit  int    `json:"limit" default:"32768" min:"1"`
}

func (targetSettings) Describe() map[string]kind.FieldDesc {
	return map[string]kind.FieldDesc{
		"output": {Label: "Output", Help: "stdout, stderr, or a file path"},
		"format": {Label: "Format"},
		"limit":  {Label: "File size limit", Advanced: true},
	}
}

func (k *Kind) Name() string         { return "slog" }
func (k *Kind) Label() string        { return "Slog" }
func (k *Kind) Description() string  { return "Write deliveries to stdout, stderr, or a file" }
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
	if row.Output != "stdout" && row.Output != "stderr" && !strings.Contains(row.Output, "/") && row.Output != "" {
		// file paths may be relative
	}
	return nil
}
func (k *Kind) HasWorker() bool { return false }
func (k *Kind) Actions() []kind.Action {
	return []kind.Action{
		{Name: "send_test", Label: "Send test", Scope: kind.ScopeItem},
		{Name: "prune_now", Label: "Prune now", Scope: kind.ScopeItem},
	}
}

// BindStore records the store used by this kind.
func (k *Kind) BindStore(store storage.Storage) { k.store = store }

func (k *Kind) Send(ctx context.Context, target kind.Row, delivery any) error {
	d, ok := delivery.(effluent.Delivery)
	if !ok {
		return fmt.Errorf("slog delivery type")
	}
	cfg := targetSettings{}
	_ = kind.DecodeMap(&cfg, shared.MergeMaps(target.Settings, target.Secrets))
	record, err := effluent.FormatSlogDelivery(d, cfg.Format)
	if err != nil {
		return err
	}
	return effluent.WriteSlogRecord(k.fileMap(), cfg.Output, cfg.Format, cfg.Limit, record)
}

func (k *Kind) fileMap() map[string]*sync.Mutex {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.files == nil {
		k.files = map[string]*sync.Mutex{}
	}
	return k.files
}

func (k *Kind) RunAction(ctx context.Context, name string, row *kind.Row, input map[string]any) kind.ActionResult {
	if row == nil {
		return kind.ActionResult{Message: "item action requires a target"}
	}
	switch name {
	case "send_test":
		err := k.Send(ctx, *row, effluent.Delivery{Title: "Klaxoff test", Body: "This is a test message", Subject: "test", Source: "klaxoff", Topic: "klaxoff.test", Severity: "info", Target: row.Name, Adapter: "slog"})
		if err != nil {
			return kind.ActionResult{Message: err.Error()}
		}
		return kind.ActionResult{OK: true, Message: "test sent"}
	case "prune_now":
		cfg := targetSettings{}
		_ = kind.DecodeMap(&cfg, row.Settings)
		if cfg.Output == "stdout" || cfg.Output == "stderr" {
			return kind.ActionResult{OK: true, Message: "nothing to prune"}
		}
		if err := effluent.PruneSlogFile(cfg.Output, cfg.Limit); err != nil {
			return kind.ActionResult{Message: err.Error()}
		}
		return kind.ActionResult{OK: true, Message: "pruned"}
	default:
		return kind.ActionResult{Message: "unknown action"}
	}
}
