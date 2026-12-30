package api

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nigel-42/klaxoff/internal/config"
	"github.com/nigel-42/klaxoff/internal/core"
	"github.com/nigel-42/klaxoff/internal/supervise"
)

type configTestAdapter struct {
	name    string
	label   atomic.Value
	started atomic.Int32
}

func (a *configTestAdapter) Name() string { return a.name }
func (a *configTestAdapter) Start(ctx context.Context) error {
	a.started.Add(1)
	<-ctx.Done()
	return nil
}
func (a *configTestAdapter) Health(ctx context.Context) error { return nil }
func (a *configTestAdapter) RegisterConfigRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /config", func(w http.ResponseWriter, r *http.Request) {
		label, _ := a.label.Load().(string)
		writeJSON(w, http.StatusOK, map[string]string{"adapter": a.name, "label": label})
	})
}

func TestAdapterConfigRoutesMountAndFollowRestart(t *testing.T) {
	store, handler := openAPIStore(t)
	cfg := config.Defaults().WithSupervisionDefaults()
	cfg.InfluentPlugins = []string{"demo"}
	cfg.EffluentPlugins = []string{"demo"}
	cfg.SupervisionRestartBackoffInitial = 20 * time.Millisecond

	firstIn := &configTestAdapter{name: "demo"}
	firstIn.label.Store("in-1")
	firstOut := &configTestAdapter{name: "demo"}
	firstOut.label.Store("out-1")

	supervisor := supervise.New(cfg, handler, nil)
	inHandle := supervisor.Add(supervise.Item{
		Name:      "demo",
		Direction: core.DirectionInfluent,
		Adapter:   firstIn,
		Factory: func() supervise.Adapter {
			next := &configTestAdapter{name: "demo"}
			next.label.Store("in-2")
			return next
		},
	})
	outHandle := supervisor.Add(supervise.Item{
		Name:      "demo",
		Direction: core.DirectionEffluent,
		Adapter:   firstOut,
		Factory: func() supervise.Adapter {
			next := &configTestAdapter{name: "demo"}
			next.label.Store("out-2")
			return next
		},
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go supervisor.Run(ctx, inHandle)
	go supervisor.Run(ctx, outHandle)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if firstIn.started.Load() > 0 && firstOut.started.Load() > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	server := New(Options{Config: cfg, Handler: handler, Store: store, Supervisor: supervisor})
	h := server.Handler()

	rec := doJSON(t, h, http.MethodGet, "/influent/demo/config", nil, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("influent config = %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodGet, "/effluent/demo/config", nil, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("effluent config = %d %s", rec.Code, rec.Body.String())
	}
}
