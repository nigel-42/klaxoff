package main

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/nigel-42/klaxoff/internal/core"
	"github.com/nigel-42/klaxoff/internal/influent"
)

const testAdapterName = "test"

// testAdapter is a test-only input adapter. It is not compiled into the
// production binary.
type testAdapter struct {
	mu           sync.Mutex
	sink         influent.Sink
	started      chan struct{}
	startCount   atomic.Int32
	healthErr    error
	startErr     error
	failStarts   int
	panicOnStart bool
	prepareErr   error
}

func newTestAdapter() *testAdapter {
	return &testAdapter{started: make(chan struct{})}
}

func (a *testAdapter) Name() string { return testAdapterName }

func (a *testAdapter) Prepare(ctx context.Context, opts influent.Options) error {
	a.mu.Lock()
	a.sink = opts.Sink
	a.mu.Unlock()
	return a.prepareErr
}

func (a *testAdapter) ValidateConfig(raw json.RawMessage) (json.RawMessage, error) {
	return raw, nil
}

func (a *testAdapter) Start(ctx context.Context) error {
	a.startCount.Add(1)
	a.mu.Lock()
	panicOnStart := a.panicOnStart
	a.mu.Unlock()
	if panicOnStart {
		panic("test adapter panic")
	}
	a.mu.Lock()
	if a.failStarts > 0 {
		a.failStarts--
		a.mu.Unlock()
		return fmt.Errorf("runtime failed")
	}
	a.mu.Unlock()
	if a.startErr != nil {
		err := a.startErr
		a.startErr = nil
		return err
	}

	a.mu.Lock()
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

func (a *testAdapter) Health(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.healthErr
}

func (a *testAdapter) setHealthErr(err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.healthErr = err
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

func noEnv(string) (string, bool) { return "", false }
