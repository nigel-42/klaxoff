// Package influent holds input adapter interfaces and implementations.
package influent

import (
	"context"
	"fmt"

	"github.com/nigel-42/klaxoff/internal/core"
)

// Sink accepts a notice from an adapter. A nil error means it is safe to
// acknowledge. Invalid and temporary errors tell the adapter whether to
// reject the message or ask for a retry.
type Sink interface {
	Submit(ctx context.Context, notice core.Notice) error
}

// Adapter is one compiled-in input plugin. Start runs until ctx is cancelled.
type Adapter interface {
	Name() string
	Start(ctx context.Context, sink Sink) error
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
