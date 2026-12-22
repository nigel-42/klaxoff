package main

import (
	"context"
	"fmt"
	"sync"

	"github.com/nigel-42/klaxoff/internal/core"
	"github.com/nigel-42/klaxoff/internal/influent"
)

const testAdapterName = "test"

// testAdapter is a test-only input adapter. It is not compiled into the
// production binary.
type testAdapter struct {
	mu      sync.Mutex
	sink    influent.Sink
	started chan struct{}
}

func newTestAdapter() *testAdapter {
	return &testAdapter{started: make(chan struct{})}
}

func (a *testAdapter) Name() string { return testAdapterName }

func (a *testAdapter) Start(ctx context.Context, sink influent.Sink) error {
	a.mu.Lock()
	a.sink = sink
	started := a.started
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
	return nil
}

func (a *testAdapter) Submit(ctx context.Context, notice core.Notice) error {
	a.mu.Lock()
	sink := a.sink
	a.mu.Unlock()
	if sink == nil {
		return fmt.Errorf("test adapter is not started")
	}
	return sink.Submit(ctx, notice)
}

func (a *testAdapter) Started() <-chan struct{} {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.started
}

func registerTestAdapter(adapter *testAdapter) *influent.Registry {
	registry := influent.NewRegistry()
	registry.Register(testAdapterName, func() influent.Adapter { return adapter })
	return registry
}
