// Package kind defines compiled-in adapter kinds and their config schemas.
package kind

import (
	"context"
	"time"

	"github.com/nigel-42/klaxoff/internal/effluent"
)

const (
	DirectionInfluent = "influent"
	DirectionEffluent = "effluent"
	DirectionAck      = "ack"

	ScopeItem = "item"
	ScopeKind = "kind"

	RowTarget    = "target"
	RowSource    = "source"
	RowAckSource = "ack_source"

	SettingsVersion = 1
	ActionTimeout   = 15 * time.Second
)

// FieldError is one per-field validation failure.
type FieldError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

func (e FieldError) Error() string {
	if e.Field == "" {
		return e.Message
	}
	return e.Field + ": " + e.Message
}

// FieldDesc is UI metadata for one schema field.
type FieldDesc struct {
	Label       string `json:"label"`
	Help        string `json:"help,omitempty"`
	Placeholder string `json:"placeholder,omitempty"`
	Group       string `json:"group,omitempty"`
	Advanced    bool   `json:"advanced,omitempty"`
}

// EnumOption is one allowed enum value.
type EnumOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// FieldSchema is the generated schema for one struct field.
type FieldSchema struct {
	Name      string       `json:"name"`
	Type      string       `json:"type"`
	Required  bool         `json:"required,omitempty"`
	Default   any          `json:"default,omitempty"`
	Secret    bool         `json:"secret,omitempty"`
	Format    string       `json:"format,omitempty"`
	Pattern   string       `json:"pattern,omitempty"`
	Min       *float64     `json:"min,omitempty"`
	Max       *float64     `json:"max,omitempty"`
	MinLength *int         `json:"min_length,omitempty"`
	MaxLength *int         `json:"max_length,omitempty"`
	MinItems  *int         `json:"min_items,omitempty"`
	MaxItems  *int         `json:"max_items,omitempty"`
	Enum      []EnumOption `json:"enum,omitempty"`
	Unit      string       `json:"unit,omitempty"`
	Label     string       `json:"label"`
	Help      string       `json:"help,omitempty"`
	Placeholder string     `json:"placeholder,omitempty"`
	Group     string       `json:"group,omitempty"`
	Advanced  bool         `json:"advanced,omitempty"`
}

// Action describes one kind or item action.
type Action struct {
	Name   string        `json:"name"`
	Label  string        `json:"label"`
	Help   string        `json:"help,omitempty"`
	Scope  string        `json:"scope"`
	Inputs []FieldSchema `json:"inputs,omitempty"`
}

// ActionResult is the synchronous action response.
type ActionResult struct {
	OK      bool   `json:"ok"`
	Message string `json:"message"`
}

// Row is one stored target, source, or ack source with decoded settings.
type Row struct {
	ID       int64
	Kind     string
	Name     string
	Enabled  bool
	Settings map[string]any
	Secrets  map[string]any
}

// Runtime is the live snapshot a kind worker reads.
type Runtime struct {
	Settings map[string]any
	Secrets  map[string]any
	Rows     []Row
	Sink     NoticeSink
	Actions  ActionSink
}

// NoticeSink accepts influent notices.
type NoticeSink interface {
	Submit(ctx context.Context, notice any) error
}

// ActionSink accepts user ack and resolve actions.
type ActionSink interface {
	SubmitAction(ctx context.Context, action any) error
}

// Kind is one compiled-in adapter kind.
type Kind interface {
	Name() string
	Label() string
	Description() string
	Directions() []string
	RowTypes() []string
	Settings() any
	Row(rowType string) any
	DescribeSettings() map[string]FieldDesc
	DescribeRow(rowType string) map[string]FieldDesc
	ValidateSettings(settings any) []FieldError
	ValidateRow(rowType string, settings any) []FieldError
	Actions() []Action
}

// EffluentKind sends deliveries to one target row.
type EffluentKind interface {
	Kind
	Send(ctx context.Context, target Row, delivery effluent.Delivery) error
	HasWorker() bool
}

// ListenerKind runs while it has enabled rows.
type ListenerKind interface {
	Kind
	Start(ctx context.Context, rt Runtime) error
}

// WorkerKind runs a background worker.
type WorkerKind interface {
	Kind
	StartWorker(ctx context.Context, rt Runtime) error
}

// ActionRunner executes a declared action.
type ActionRunner interface {
	RunAction(ctx context.Context, name string, row *Row, input map[string]any) ActionResult
}

// Describer is implemented by settings and row structs.
type Describer interface {
	Describe() map[string]FieldDesc
}

// Validator is optional cross-field validation.
type Validator interface {
	Validate() []FieldError
}
