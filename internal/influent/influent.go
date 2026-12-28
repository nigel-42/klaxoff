// Package influent holds input adapter interfaces and implementations.
package influent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"

	"github.com/nigel-42/klaxoff/internal/core"
	"github.com/nigel-42/klaxoff/internal/storage"
)

// Sink accepts a notice from an adapter. A nil error means it is safe to
// acknowledge. Invalid and temporary errors tell the adapter whether to
// reject the message or ask for a retry.
type Sink interface {
	Submit(ctx context.Context, notice core.Notice) error
}

// SourcePublisher replaces the adapter's published source list.
type SourcePublisher interface {
	PublishSources(ctx context.Context, sources []string) error
}

// AckSourcePublisher replaces the adapter's published ack-source list.
type AckSourcePublisher interface {
	PublishAckSources(ctx context.Context, ackSources []string) error
}

const (
	// ActionKindAck is a user acknowledgement.
	ActionKindAck = core.ActionKindAck
	// ActionKindResolve is a user resolve.
	ActionKindResolve = core.ActionKindResolve
)

// UserAction is a recipient ack or resolve submitted through ActionSink.
type UserAction = core.UserAction

// ActionSink accepts a user ack or resolve from an adapter.
type ActionSink interface {
	SubmitAction(ctx context.Context, action UserAction) error
}

// ActionFormatRequest is the input to FormatAction at delivery time.
type ActionFormatRequest = core.ActionFormatRequest

// UserActionAdapter is the optional influent interface for user actions.
type UserActionAdapter = core.UserActionAdapter

// Options are opaque launch inputs passed to an adapter. Core does not
// interpret Config or Setup.
type Options struct {
	Config             json.RawMessage
	Setup              json.RawMessage
	LookupEnv          func(string) (string, bool)
	Store              storage.Storage
	Sink               Sink
	SourcePublisher    SourcePublisher
	ActionSink         ActionSink
	AckSourcePublisher AckSourcePublisher
}

// Adapter is one compiled-in input plugin. Prepare runs before the run loop
// so startup, config, and bind errors fail launch. Start runs until ctx is
// cancelled. Health reports whether a running adapter is still healthy.
type Adapter interface {
	Name() string
	Prepare(ctx context.Context, opts Options) error
	Start(ctx context.Context) error
	Health(ctx context.Context) error
	ValidateConfig(raw json.RawMessage) (json.RawMessage, error)
}

// ConfigAPIProvider is the optional influent interface for runtime config routes.
// Handlers see paths such as /config after the central server strips /influent/{name}.
type ConfigAPIProvider interface {
	RegisterConfigRoutes(mux *http.ServeMux)
}

// Registry holds compiled-in adapters. Only enabled names are returned.
type Registry struct {
	factories map[string]func() Adapter
}

// NewRegistry returns an empty adapter registry.
func NewRegistry() *Registry {
	return &Registry{factories: map[string]func() Adapter{}}
}

// Register adds a compiled-in adapter factory.
func (r *Registry) Register(name string, factory func() Adapter) {
	if r.factories == nil {
		r.factories = map[string]func() Adapter{}
	}
	r.factories[name] = factory
}

// Lookup returns the factory for a compiled-in adapter.
func (r *Registry) Lookup(name string) (func() Adapter, bool) {
	factory, ok := r.factories[name]
	return factory, ok
}

// Enable returns adapters for the enabled names, in the given order.
// Unknown names are an error. Adapters that are compiled in but not enabled
// are left out.
func (r *Registry) Enable(names []string) ([]Adapter, error) {
	out := make([]Adapter, 0, len(names))
	seen := map[string]struct{}{}
	for _, name := range names {
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		factory, ok := r.factories[name]
		if !ok {
			return nil, fmt.Errorf("unknown influent plugin %q", name)
		}
		out = append(out, factory())
	}
	return out, nil
}

var (
	compiledMu       sync.Mutex
	compiledRegistry = NewRegistry()
)

// RegisterCompiled adds an adapter factory to the production registry.
// Adapter files call this from init() so adding a file does not require
// editing core.
func RegisterCompiled(name string, factory func() Adapter) {
	compiledMu.Lock()
	defer compiledMu.Unlock()
	compiledRegistry.Register(name, factory)
}

// CompiledRegistry returns the influent adapters compiled into the production
// binary. Test adapters are not registered here.
func CompiledRegistry() *Registry {
	compiledMu.Lock()
	defer compiledMu.Unlock()
	return compiledRegistry
}
