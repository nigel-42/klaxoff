// Package effluent holds output channel interfaces and implementations.
package effluent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/nigel-42/klaxoff/internal/storage"
)

// DigestItem is one summarized message inside a digest delivery.
type DigestItem struct {
	ID               string
	Source           string
	Subject          string
	Topic            string
	Severity         string
	Time             time.Time
	ReceivedAt       time.Time
	Title            string
	Body             string
	ResolutionNotice bool
	Times            []time.Time
	AckActions       []string
	ResolveActions   []string
}

// Delivery is one outbound send. Core fills this after the scheduled message
// has been moved to the outbox.
type Delivery struct {
	ID               string
	Source           string
	Subject          string
	Topic            string
	Severity         string
	Time             time.Time
	ReceivedAt       time.Time
	Title            string
	Body             string
	OutboxID         int64
	Adapter          string
	Target           string
	CaseID           *int64
	ResolutionNotice bool
	Kind             string
	Digest           []DigestItem
	AckActions       []string
	ResolveActions   []string
}

// Receipt is a delivery confirmation reported by an adapter.
type Receipt struct {
	OutboxID int64
	Value    string
	Failed   bool
}

// ReceiptSink accepts a delivery receipt from an effluent adapter. Core then
// clears the matching outbox entry. A late receipt after give-up is ignored.
type ReceiptSink interface {
	DeliveryReceipt(ctx context.Context, receipt Receipt) error
}

// TargetPublisher replaces the adapter's published target list.
type TargetPublisher interface {
	PublishTargets(ctx context.Context, targets []string) error
}

// Options are opaque launch inputs passed to an effluent adapter.
type Options struct {
	Config          json.RawMessage
	Setup           json.RawMessage
	LookupEnv       func(string) (string, bool)
	Store           storage.Storage
	TargetPublisher TargetPublisher
	ReceiptSink     ReceiptSink
}

// Adapter is one compiled-in output plugin. Send returns an error when the
// send fails. SupportsDeliveryReceipts is declared by the adapter. Backoff
// and GiveUpAfter are owned by the adapter. GiveUpAfter is one duration.
type Adapter interface {
	Name() string
	Prepare(ctx context.Context, opts Options) error
	Start(ctx context.Context) error
	Health(ctx context.Context) error
	ValidateConfig(raw json.RawMessage) (json.RawMessage, error)
	Send(ctx context.Context, delivery Delivery) error
	SupportsDeliveryReceipts() bool
	Backoff(attempt int) time.Duration
	GiveUpAfter() time.Duration
	DeadAfterConsecutiveFailures() int
}

// ConfigAPIProvider is the optional effluent interface for runtime config routes.
// Handlers see paths such as /config after the central server strips /effluent/{name}.
type ConfigAPIProvider interface {
	RegisterConfigRoutes(mux *http.ServeMux)
}

// SecretTargetConfig is optional. Adapters that store write-only target fields
// implement it so admin API target responses can hide those values.
type SecretTargetConfig interface {
	SecretTargetFields() []string
}

// SecretStatus is the admin API shape for a write-only target field.
type SecretStatus struct {
	Set bool `json:"set"`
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
			return nil, fmt.Errorf("unknown effluent plugin %q", name)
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

// CompiledRegistry returns the effluent adapters compiled into the production
// binary. Test adapters are not registered here.
func CompiledRegistry() *Registry {
	compiledMu.Lock()
	defer compiledMu.Unlock()
	return compiledRegistry
}
