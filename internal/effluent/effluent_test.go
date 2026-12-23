package effluent

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

type stubAdapter struct {
	name string
}

func (s stubAdapter) Name() string { return s.name }

func (s stubAdapter) Prepare(ctx context.Context, opts Options) error { return nil }

func (s stubAdapter) Start(ctx context.Context) error {
	<-ctx.Done()
	return nil
}

func (s stubAdapter) Health(ctx context.Context) error { return nil }

func (s stubAdapter) ValidateConfig(raw json.RawMessage) (json.RawMessage, error) {
	return raw, nil
}

func (s stubAdapter) Send(ctx context.Context, delivery Delivery) error { return nil }

func (s stubAdapter) SupportsDeliveryReceipts() bool { return false }

func (s stubAdapter) Backoff(attempt int) time.Duration { return time.Second }

func (s stubAdapter) GiveUpAfter() time.Duration { return time.Minute }

func (s stubAdapter) DeadAfterConsecutiveFailures() int { return 10 }

func TestEnableRegistersOnlyEnabledAdapters(t *testing.T) {
	reg := NewRegistry()
	reg.Register("alpha", func() Adapter { return stubAdapter{name: "alpha"} })
	reg.Register("beta", func() Adapter { return stubAdapter{name: "beta"} })

	enabled, err := reg.Enable([]string{"beta", "alpha"})
	if err != nil {
		t.Fatal(err)
	}
	if len(enabled) != 2 || enabled[0].Name() != "beta" || enabled[1].Name() != "alpha" {
		t.Fatalf("enabled = %#v", enabled)
	}
	if _, err := reg.Enable([]string{"missing"}); err == nil {
		t.Fatal("expected error for unknown plugin")
	}
}

func TestRegisterCompiledAddsFactory(t *testing.T) {
	RegisterCompiled("compiled-effluent-test", func() Adapter { return stubAdapter{name: "compiled-effluent-test"} })
	enabled, err := CompiledRegistry().Enable([]string{"compiled-effluent-test"})
	if err != nil {
		t.Fatal(err)
	}
	if len(enabled) != 1 || enabled[0].Name() != "compiled-effluent-test" {
		t.Fatalf("enabled = %#v", enabled)
	}
}
