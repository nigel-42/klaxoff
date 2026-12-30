// Package reconcile starts and stops kind listeners from the config snapshot.
package reconcile

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/nigel-42/klaxoff/internal/configsvc"
	"github.com/nigel-42/klaxoff/internal/kind"
	"github.com/nigel-42/klaxoff/internal/storage"
)

const (
	safetyInterval = 60 * time.Second
	giveUpAfter    = 10
)

// Status is the live state of one kind.
type Status struct {
	State     string `json:"state"`
	LastError string `json:"last_error"`
}

// Reconciler runs kind listeners and workers.
type Reconciler struct {
	Config *configsvc.Service
	Logger *slog.Logger
	Sink   kind.NoticeSink
	Actions kind.ActionSink

	mu       sync.Mutex
	runs     map[string]*runState
	parent   context.Context
	failures map[string]int
}

type runState struct {
	cancel context.CancelFunc
	status Status
	listen string
}

// New returns a reconciler.
func New(cfg *configsvc.Service, logger *slog.Logger) *Reconciler {
	if logger == nil {
		logger = slog.Default()
	}
	return &Reconciler{
		Config:   cfg,
		Logger:   logger,
		runs:     map[string]*runState{},
		failures: map[string]int{},
	}
}

// Start begins reconciliation and the safety resync loop.
func (r *Reconciler) Start(ctx context.Context) {
	r.mu.Lock()
	r.parent = ctx
	r.mu.Unlock()
	r.Reconcile()
	go func() {
		ticker := time.NewTicker(safetyInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				r.stopAll()
				return
			case <-ticker.C:
				r.Reconcile()
			}
		}
	}()
}

// Status returns the live status for a kind.
func (r *Reconciler) Status(name string) map[string]any {
	r.mu.Lock()
	defer r.mu.Unlock()
	if run, ok := r.runs[name]; ok {
		return map[string]any{"state": run.status.State, "last_error": run.status.LastError}
	}
	if r.failures[name] >= giveUpAfter {
		return map[string]any{"state": "failed", "last_error": "gave up after consecutive failures"}
	}
	return map[string]any{"state": "idle", "last_error": ""}
}

// Restart clears failure state and reconciles the kind again.
func (r *Reconciler) Restart(name string) {
	r.mu.Lock()
	r.failures[name] = 0
	if run, ok := r.runs[name]; ok {
		run.cancel()
		delete(r.runs, name)
	}
	r.mu.Unlock()
	r.Reconcile()
}

// SettingsSaved resets failures for a kind after a settings write.
func (r *Reconciler) SettingsSaved(name string) {
	r.Restart(name)
}

// Reconcile starts or stops kinds from the current snapshot.
func (r *Reconciler) Reconcile() {
	if r.Config == nil {
		return
	}
	snap := r.Config.Snapshot()
	for _, k := range kind.All() {
		want := r.shouldRun(k, snap)
		r.mu.Lock()
		run, running := r.runs[k.Name()]
		failed := r.failures[k.Name()] >= giveUpAfter
		listen := listenOf(snap, k.Name())
		r.mu.Unlock()
		if !want {
			if running {
				run.cancel()
				r.mu.Lock()
				delete(r.runs, k.Name())
				r.mu.Unlock()
			}
			continue
		}
		if failed {
			continue
		}
		if running && run.listen == listen {
			continue
		}
		if running {
			run.cancel()
		}
		r.startKind(k, snap, listen)
	}
}

func (r *Reconciler) shouldRun(k kind.Kind, snap configsvc.Snapshot) bool {
	switch k.Name() {
	case "http":
		return enabledCount(snap.Sources, "http") > 0
	case "http-ack":
		return enabledCount(snap.Sources, "http-ack") > 0 || enabledCount(snap.Acks, "http-ack") > 0
	}
	if _, ok := k.(kind.ListenerKind); ok {
		return enabledCount(snap.Sources, k.Name()) > 0 || enabledCount(snap.Acks, k.Name()) > 0
	}
	if worker, ok := k.(kind.WorkerKind); ok && worker != nil {
		return enabledCount(snap.Targets, k.Name()) > 0
	}
	return false
}

func (r *Reconciler) startKind(k kind.Kind, snap configsvc.Snapshot, listen string) {
	r.mu.Lock()
	parent := r.parent
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	state := &runState{cancel: cancel, status: Status{State: "starting"}, listen: listen}
	r.runs[k.Name()] = state
	r.mu.Unlock()

	rt := runtimeFrom(k.Name(), snap, r.Sink, r.Actions)
	go func() {
		var err error
		if listener, ok := k.(kind.ListenerKind); ok {
			r.setState(k.Name(), "running", "")
			err = listener.Start(ctx, rt)
		} else if worker, ok := k.(kind.WorkerKind); ok {
			r.setState(k.Name(), "running", "")
			err = worker.StartWorker(ctx, rt)
		}
		if ctx.Err() != nil {
			return
		}
		msg := ""
		if err != nil {
			msg = err.Error()
		}
		r.mu.Lock()
		r.failures[k.Name()]++
		count := r.failures[k.Name()]
		delete(r.runs, k.Name())
		r.mu.Unlock()
		if count >= giveUpAfter {
			r.setState(k.Name(), "failed", msg)
			r.Logger.Error("kind failed", "kind", k.Name(), "err", msg)
			return
		}
		r.Logger.Error("kind stopped", "kind", k.Name(), "err", msg, "failures", count)
		time.Sleep(200 * time.Millisecond)
		r.Reconcile()
	}()
}

func (r *Reconciler) setState(name, state, last string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if run, ok := r.runs[name]; ok {
		run.status = Status{State: state, LastError: last}
	}
}

func (r *Reconciler) stopAll() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for name, run := range r.runs {
		run.cancel()
		delete(r.runs, name)
	}
}

func runtimeFrom(name string, snap configsvc.Snapshot, sink kind.NoticeSink, actions kind.ActionSink) kind.Runtime {
	rt := kind.Runtime{Sink: sink, Actions: actions, Settings: map[string]any{}, Secrets: map[string]any{}}
	if item, ok := snap.Settings[name]; ok {
		rt.Settings, _ = storage.DecodeJSONMap(item.Settings)
		rt.Secrets, _ = storage.DecodeJSONMap(item.Secrets)
	}
	for _, row := range append(append([]storage.KindRow{}, snap.Sources...), snap.Acks...) {
		if row.Kind != name || !row.Enabled {
			continue
		}
		rt.Rows = append(rt.Rows, toKindRow(row))
	}
	for _, row := range snap.Targets {
		if row.Kind != name || !row.Enabled {
			continue
		}
		rt.Rows = append(rt.Rows, toKindRow(row))
	}
	return rt
}

func toKindRow(row storage.KindRow) kind.Row {
	settings, _ := storage.DecodeJSONMap(row.Settings)
	secrets, _ := storage.DecodeJSONMap(row.Secrets)
	return kind.Row{ID: row.ID, Kind: row.Kind, Name: row.Name, Enabled: row.Enabled, Settings: settings, Secrets: secrets}
}

func enabledCount(rows []storage.KindRow, name string) int {
	n := 0
	for _, row := range rows {
		if row.Kind == name && row.Enabled {
			n++
		}
	}
	return n
}

func listenOf(snap configsvc.Snapshot, name string) string {
	item, ok := snap.Settings[name]
	if !ok {
		return ""
	}
	values, _ := storage.DecodeJSONMap(item.Settings)
	listen, _ := values["listen"].(string)
	return listen
}
