// Package influent holds input adapter interfaces and implementations.
package influent

import (
	"context"
	"encoding/json"
	"fmt"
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

// Options are opaque launch inputs passed to an adapter. Core does not
// interpret Config or Setup.
type Options struct {
	Config    json.RawMessage
	Setup     json.RawMessage
	LookupEnv func(string) (string, bool)
	Store     storage.Storage
}

// Adapter is one compiled-in input plugin. Prepare runs before the run loop
// so startup, config, and bind errors fail launch. Start runs until ctx is
// cancelled. Health reports whether a running adapter is still healthy.
type Adapter interface {
	Name() string
	Prepare(ctx context.Context, opts Options) error
	Start(ctx context.Context, sink Sink) error
	Health(ctx context.Context) error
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

// Available returns adapters for enabled names that are registered. Unknown
// names are left out so launch can succeed before a named adapter is compiled
// in.
func (r *Registry) Available(names []string) []Adapter {
	out := make([]Adapter, 0, len(names))
	seen := map[string]struct{}{}
	for _, name := range names {
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		factory, ok := r.factories[name]
		if !ok {
			continue
		}
		out = append(out, factory())
	}
	return out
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
