package influent

import (
	"context"
	"fmt"
	"sync"

	"github.com/nigel-42/klaxoff/internal/core"
)

// TestAdapterName is the compiled-in test-only influent adapter.
const TestAdapterName = "test"

// TestAdapter is a test-only input adapter. It waits until ctx is cancelled
// and lets a test submit notices through the sink.
type TestAdapter struct {
	mu      sync.Mutex
	sink    Sink
	started chan struct{}
	stopped chan struct{}
}

var defaultTestAdapter = NewTestAdapter()

// NewTestAdapter returns a test-only adapter.
func NewTestAdapter() *TestAdapter {
	return &TestAdapter{
		started: make(chan struct{}),
		stopped: make(chan struct{}),
	}
}

// DefaultTestAdapter is the compiled-in test adapter instance.
func DefaultTestAdapter() *TestAdapter {
	return defaultTestAdapter
}

func (a *TestAdapter) Name() string { return TestAdapterName }

// Start records the sink and waits until ctx is cancelled.
func (a *TestAdapter) Start(ctx context.Context, sink Sink) error {
	a.mu.Lock()
	a.sink = sink
	started := a.started
	stopped := a.stopped
	a.mu.Unlock()

	select {
	case <-started:
	default:
		close(started)
	}

	<-ctx.Done()

	a.mu.Lock()
	a.sink = nil
	a.mu.Unlock()

	select {
	case <-stopped:
	default:
		close(stopped)
	}
	return nil
}

// Submit sends a notice through the sink after Start.
func (a *TestAdapter) Submit(ctx context.Context, notice core.Notice) error {
	a.mu.Lock()
	sink := a.sink
	a.mu.Unlock()
	if sink == nil {
		return fmt.Errorf("test adapter is not started")
	}
	return sink.Submit(ctx, notice)
}

// Started is closed when Start has received the sink.
func (a *TestAdapter) Started() <-chan struct{} {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.started
}

// Reset prepares the adapter for another Start in tests.
func (a *TestAdapter) Reset() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sink = nil
	a.started = make(chan struct{})
	a.stopped = make(chan struct{})
}

// CompiledRegistry returns the compiled-in influent adapters.
func CompiledRegistry() *Registry {
	r := NewRegistry()
	r.Register(TestAdapterName, func() Adapter { return DefaultTestAdapter() })
	return r
}
