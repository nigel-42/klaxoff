package supervise

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nigel-42/klaxoff/internal/config"
	"github.com/nigel-42/klaxoff/internal/core"
)

type stubAdapter struct {
	name   string
	starts atomic.Int32
	block  chan struct{}
}

func (s *stubAdapter) Name() string { return s.name }

func (s *stubAdapter) Start(ctx context.Context) error {
	s.starts.Add(1)
	if s.block != nil {
		select {
		case <-ctx.Done():
			return nil
		case <-s.block:
			return nil
		}
	}
	<-ctx.Done()
	return nil
}

func (s *stubAdapter) Health(ctx context.Context) error { return nil }

func TestStatusListsInfluentAndEffluentSeparately(t *testing.T) {
	cfg := config.Defaults().WithSupervisionDefaults()
	cfg.SupervisionRestartBackoffInitial = 20 * time.Millisecond
	supervisor := New(cfg, nil, nil)

	in := &stubAdapter{name: "http"}
	out := &stubAdapter{name: "http"}
	inHandle := supervisor.Add(Item{Name: "http", Direction: core.DirectionInfluent, Adapter: in, Factory: func() Adapter { return &stubAdapter{name: "http"} }})
	outHandle := supervisor.Add(Item{Name: "http", Direction: core.DirectionEffluent, Adapter: out, Factory: func() Adapter { return &stubAdapter{name: "http"} }})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go supervisor.Run(ctx, inHandle)
	go supervisor.Run(ctx, outHandle)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if in.starts.Load() > 0 && out.starts.Load() > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	status := supervisor.Status()
	if len(status) != 2 {
		t.Fatalf("status = %#v, want two adapters", status)
	}
	seen := map[string]AdapterStatus{}
	for _, item := range status {
		seen[item.Direction+"/"+item.Name] = item
	}
	if _, ok := seen["influent/http"]; !ok {
		t.Fatalf("missing influent status: %#v", status)
	}
	if _, ok := seen["effluent/http"]; !ok {
		t.Fatalf("missing effluent status: %#v", status)
	}

	if supervisor.CurrentAdapter(core.DirectionInfluent, "http") != in {
		t.Fatal("influent current adapter mismatch")
	}
	if supervisor.CurrentAdapter(core.DirectionEffluent, "http") != out {
		t.Fatal("effluent current adapter mismatch")
	}
}

func TestRestartAdapterByDirectionAndName(t *testing.T) {
	cfg := config.Defaults().WithSupervisionDefaults()
	cfg.SupervisionRestartBackoffInitial = 20 * time.Millisecond
	supervisor := New(cfg, nil, nil)

	in := &stubAdapter{name: "shared"}
	out := &stubAdapter{name: "shared"}
	inHandle := supervisor.Add(Item{
		Name:      "shared",
		Direction: core.DirectionInfluent,
		Adapter:   in,
		Factory:   func() Adapter { return &stubAdapter{name: "shared"} },
	})
	outHandle := supervisor.Add(Item{
		Name:      "shared",
		Direction: core.DirectionEffluent,
		Adapter:   out,
		Factory:   func() Adapter { return &stubAdapter{name: "shared"} },
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go supervisor.Run(ctx, inHandle)
	go supervisor.Run(ctx, outHandle)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if in.starts.Load() > 0 && out.starts.Load() > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	beforeOut := out.starts.Load()
	if err := supervisor.RestartAdapter(core.DirectionInfluent, "shared"); err != nil {
		t.Fatal(err)
	}

	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		live := supervisor.CurrentAdapter(core.DirectionInfluent, "shared")
		if live != nil && live != in {
			if out.starts.Load() != beforeOut {
				t.Fatalf("effluent adapter restarted: %d -> %d", beforeOut, out.starts.Load())
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("direction-aware restart did not replace the influent adapter")
}

func TestRestartUnknownDirectionOrName(t *testing.T) {
	supervisor := New(config.Defaults(), nil, nil)
	if err := supervisor.RestartAdapter("influent", "missing"); err == nil {
		t.Fatal("expected unknown adapter restart to fail")
	}
}
