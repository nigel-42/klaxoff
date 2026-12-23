package influent

import (
	"context"
	"testing"
	"time"

	"github.com/nigel-42/klaxoff/internal/core"
)

type stubAdapter struct {
	name string
}

func (s stubAdapter) Name() string { return s.name }

func (s stubAdapter) Prepare(ctx context.Context, opts Options) error {
	return nil
}

func (s stubAdapter) Start(ctx context.Context, sink Sink) error {
	<-ctx.Done()
	return nil
}

func (s stubAdapter) Health(ctx context.Context) error {
	return nil
}

type recordingSink struct {
	err error
}

func (s recordingSink) Submit(ctx context.Context, notice core.Notice) error {
	return s.err
}

func TestEnableRegistersOnlyEnabledAdapters(t *testing.T) {
	reg := NewRegistry()
	reg.Register("alpha", func() Adapter { return stubAdapter{name: "alpha"} })
	reg.Register("beta", func() Adapter { return stubAdapter{name: "beta"} })
	reg.Register("gamma", func() Adapter { return stubAdapter{name: "gamma"} })

	enabled, err := reg.Enable([]string{"beta", "alpha"})
	if err != nil {
		t.Fatal(err)
	}
	if len(enabled) != 2 {
		t.Fatalf("enabled count = %d, want 2", len(enabled))
	}
	if enabled[0].Name() != "beta" || enabled[1].Name() != "alpha" {
		t.Fatalf("enabled = %q, %q, want beta, alpha", enabled[0].Name(), enabled[1].Name())
	}

	if _, err := reg.Enable([]string{"missing"}); err == nil {
		t.Fatal("expected error for unknown plugin")
	}

	available := reg.Available([]string{"beta", "missing"})
	if len(available) != 1 || available[0].Name() != "beta" {
		t.Fatalf("available = %#v, want only beta", available)
	}
}

func TestRegisterCompiledAddsFactory(t *testing.T) {
	RegisterCompiled("compiled-test", func() Adapter { return stubAdapter{name: "compiled-test"} })
	enabled, err := CompiledRegistry().Enable([]string{"compiled-test"})
	if err != nil {
		t.Fatal(err)
	}
	if len(enabled) != 1 || enabled[0].Name() != "compiled-test" {
		t.Fatalf("enabled = %#v", enabled)
	}
}

func TestAdapterCanTellInvalidFromTemporary(t *testing.T) {
	notice := core.Notice{
		ID:       "n-1",
		Source:   "src",
		Type:     core.TypeNotify,
		Subject:  "subj",
		Time:     time.Now().UTC(),
		Topic:    "topic",
		Severity: "info",
	}

	invalidSink := recordingSink{err: core.Invalid("missing field")}
	err := invalidSink.Submit(context.Background(), notice)
	if !core.IsInvalid(err) || core.IsTemporary(err) {
		t.Fatalf("invalid submit err = %v", err)
	}

	tempSink := recordingSink{err: core.Temporary(context.DeadlineExceeded)}
	err = tempSink.Submit(context.Background(), notice)
	if !core.IsTemporary(err) || core.IsInvalid(err) {
		t.Fatalf("temporary submit err = %v", err)
	}

	okSink := recordingSink{}
	if err := okSink.Submit(context.Background(), notice); err != nil {
		t.Fatalf("nil submit error should mean safe to acknowledge: %v", err)
	}
}
