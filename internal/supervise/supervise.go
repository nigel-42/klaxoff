// Package supervise runs influent and effluent adapters with one supervisor.
package supervise

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/nigel-42/klaxoff/internal/config"
	"github.com/nigel-42/klaxoff/internal/core"
)

// Adapter is the shared runnable and health-checked adapter surface.
type Adapter interface {
	Name() string
	Start(ctx context.Context) error
	Health(ctx context.Context) error
}

// Item is one prepared adapter the supervisor can restart.
type Item struct {
	Name      string
	Direction string
	Factory   func() Adapter
	Prepare   func(ctx context.Context, adapter Adapter) error
	Adapter   Adapter
}

// Supervisor runs enabled adapters and can restart one adapter on request.
type Supervisor struct {
	cfg     config.Config
	handler influentSink
	logger  *slog.Logger

	mu       sync.Mutex
	adapters map[string]*supervisedAdapter
}

// AdapterStatus is one supervised adapter snapshot.
type AdapterStatus struct {
	Direction string
	Name      string
	Dead      bool
	Failures  int
	Backoff   time.Duration
}

type influentSink interface {
	Submit(ctx context.Context, notice core.Notice) error
}

type supervisedAdapter struct {
	item Item

	mu            sync.Mutex
	failures      int
	backoff       time.Duration
	dead          bool
	hadFailure    bool
	manualRestart bool
	cancelRun     context.CancelFunc
	restartCh     chan struct{}
	current       Adapter
}

// New returns a supervisor using the resolved supervision settings.
func New(cfg config.Config, handler influentSink, logger *slog.Logger) *Supervisor {
	cfg = cfg.WithSupervisionDefaults()
	if logger == nil {
		logger = slog.Default()
	}
	return &Supervisor{
		cfg:      cfg,
		handler:  handler,
		logger:   logger,
		adapters: map[string]*supervisedAdapter{},
	}
}

func adapterKey(direction, name string) string {
	return direction + "/" + name
}

func (s *Supervisor) lookup(direction, name string) *supervisedAdapter {
	s.mu.Lock()
	defer s.mu.Unlock()
	if direction != "" {
		return s.adapters[adapterKey(direction, name)]
	}
	var found *supervisedAdapter
	for _, adapter := range s.adapters {
		if adapter.item.Name != name {
			continue
		}
		if found != nil {
			return nil
		}
		found = adapter
	}
	return found
}

func (s *Supervisor) restartAdapter(adapter *supervisedAdapter) {
	adapter.mu.Lock()
	adapter.failures = 0
	adapter.backoff = s.cfg.SupervisionRestartBackoffInitial
	adapter.dead = false
	adapter.manualRestart = true
	cancel := adapter.cancelRun
	adapter.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	select {
	case adapter.restartCh <- struct{}{}:
	default:
	}
}

// Restart clears the adapter's consecutive-failure counter and backoff and
// starts it again, including when it has been declared dead. A running
// adapter is stopped and started again. Lookup is by name when the name is
// unique across directions.
func (s *Supervisor) Restart(name string) error {
	adapter := s.lookup("", name)
	if adapter == nil {
		return fmt.Errorf("unknown supervised adapter %q", name)
	}
	s.restartAdapter(adapter)
	return nil
}

// RestartAdapter restarts one adapter identified by direction and name.
func (s *Supervisor) RestartAdapter(direction, name string) error {
	adapter := s.lookup(direction, name)
	if adapter == nil {
		return fmt.Errorf("unknown supervised adapter %s/%s", direction, name)
	}
	s.restartAdapter(adapter)
	return nil
}

// Dead reports whether the named adapter has been declared dead.
func (s *Supervisor) Dead(name string) bool {
	return s.DeadAdapter("", name)
}

// DeadAdapter reports whether the direction-qualified adapter is dead.
func (s *Supervisor) DeadAdapter(direction, name string) bool {
	adapter := s.lookup(direction, name)
	if adapter == nil {
		return false
	}
	adapter.mu.Lock()
	defer adapter.mu.Unlock()
	return adapter.dead
}

// Failures returns the consecutive-failure count for the named adapter.
func (s *Supervisor) Failures(name string) int {
	return s.FailuresAdapter("", name)
}

// FailuresAdapter returns the consecutive-failure count for a direction-qualified adapter.
func (s *Supervisor) FailuresAdapter(direction, name string) int {
	adapter := s.lookup(direction, name)
	if adapter == nil {
		return 0
	}
	adapter.mu.Lock()
	defer adapter.mu.Unlock()
	return adapter.failures
}

// Backoff returns the current restart backoff for the named adapter.
func (s *Supervisor) Backoff(name string) time.Duration {
	return s.BackoffAdapter("", name)
}

// BackoffAdapter returns the current restart backoff for a direction-qualified adapter.
func (s *Supervisor) BackoffAdapter(direction, name string) time.Duration {
	adapter := s.lookup(direction, name)
	if adapter == nil {
		return 0
	}
	adapter.mu.Lock()
	defer adapter.mu.Unlock()
	return adapter.backoff
}

// Status returns a snapshot of every supervised adapter.
func (s *Supervisor) Status() []AdapterStatus {
	s.mu.Lock()
	adapters := make([]*supervisedAdapter, 0, len(s.adapters))
	for _, adapter := range s.adapters {
		adapters = append(adapters, adapter)
	}
	s.mu.Unlock()

	out := make([]AdapterStatus, 0, len(adapters))
	for _, adapter := range adapters {
		adapter.mu.Lock()
		out = append(out, AdapterStatus{
			Direction: adapter.item.Direction,
			Name:      adapter.item.Name,
			Dead:      adapter.dead,
			Failures:  adapter.failures,
			Backoff:   adapter.backoff,
		})
		adapter.mu.Unlock()
	}
	return out
}

// List returns the same snapshot as Status.
func (s *Supervisor) List() []AdapterStatus {
	return s.Status()
}

// CurrentAdapter returns the live adapter instance from the latest Prepare.
func (s *Supervisor) CurrentAdapter(direction, name string) Adapter {
	adapter := s.lookup(direction, name)
	if adapter == nil {
		return nil
	}
	adapter.mu.Lock()
	defer adapter.mu.Unlock()
	if adapter.current != nil {
		return adapter.current
	}
	return adapter.item.Adapter
}

// Add registers a prepared adapter.
func (s *Supervisor) Add(item Item) *supervisedAdapter {
	adapter := &supervisedAdapter{
		item:      item,
		backoff:   s.cfg.SupervisionRestartBackoffInitial,
		restartCh: make(chan struct{}, 1),
		current:   item.Adapter,
	}
	s.mu.Lock()
	s.adapters[adapterKey(item.Direction, item.Name)] = adapter
	s.mu.Unlock()
	return adapter
}

// Run supervises one adapter until ctx is cancelled.
func (s *Supervisor) Run(ctx context.Context, adapter *supervisedAdapter) {
	adapter.mu.Lock()
	current := adapter.current
	if current == nil {
		current = adapter.item.Adapter
	}
	adapter.mu.Unlock()
	for ctx.Err() == nil {
		adapter.mu.Lock()
		dead := adapter.dead
		adapter.mu.Unlock()
		if dead {
			select {
			case <-ctx.Done():
				return
			case <-adapter.restartCh:
				continue
			}
		}

		if current == nil {
			current = adapter.item.Factory()
			if adapter.item.Prepare != nil {
				if err := adapter.item.Prepare(ctx, current); err != nil {
					s.logger.Error(adapter.item.Direction+" adapter prepare failed", "name", adapter.item.Name, "err", err)
					current = nil
					adapter.mu.Lock()
					adapter.current = nil
					adapter.mu.Unlock()
					if s.recordFailure(ctx, adapter, err) {
						continue
					}
					if !s.sleepBackoff(ctx, adapter) {
						return
					}
					continue
				}
			}
			adapter.mu.Lock()
			adapter.current = current
			adapter.item.Adapter = current
			adapter.mu.Unlock()
		}

		err, manual := s.runOnce(ctx, adapter, current)
		current = nil
		adapter.mu.Lock()
		adapter.current = nil
		adapter.mu.Unlock()
		if ctx.Err() != nil {
			return
		}
		if manual {
			continue
		}
		if err != nil {
			s.logger.Error(adapter.item.Direction+" adapter stopped", "name", adapter.item.Name, "err", err)
		} else {
			s.logger.Error(adapter.item.Direction+" adapter exited", "name", adapter.item.Name)
		}
		if s.recordFailure(ctx, adapter, err) {
			continue
		}
		if !s.sleepBackoff(ctx, adapter) {
			return
		}
	}
}

func (s *Supervisor) runOnce(ctx context.Context, adapter *supervisedAdapter, current Adapter) (error, bool) {
	runCtx, cancel := context.WithCancel(ctx)
	adapter.mu.Lock()
	adapter.cancelRun = cancel
	adapter.manualRestart = false
	adapter.mu.Unlock()
	defer func() {
		cancel()
		adapter.mu.Lock()
		adapter.cancelRun = nil
		adapter.mu.Unlock()
	}()

	done := make(chan error, 1)
	go func() {
		defer func() {
			if rec := recover(); rec != nil {
				done <- fmt.Errorf("panic: %v", rec)
			}
		}()
		done <- current.Start(runCtx)
	}()

	ticker := time.NewTicker(s.cfg.SupervisionHealthPollInterval)
	defer ticker.Stop()
	healthFailures := 0

	for {
		select {
		case <-ctx.Done():
			cancel()
			<-done
			return ctx.Err(), false
		case <-adapter.restartCh:
			adapter.mu.Lock()
			manual := adapter.manualRestart
			adapter.mu.Unlock()
			if manual {
				cancel()
				<-done
				return nil, true
			}
		case err := <-done:
			adapter.mu.Lock()
			manual := adapter.manualRestart
			adapter.mu.Unlock()
			return err, manual
		case <-ticker.C:
			if herr := current.Health(runCtx); herr != nil {
				healthFailures++
				s.logger.Error(adapter.item.Direction+" adapter healthcheck failed", "name", current.Name(), "err", herr, "failures", healthFailures)
				if healthFailures >= s.cfg.SupervisionHealthFailureThreshold {
					cancel()
					<-done
					return fmt.Errorf("healthcheck failed %d times: %w", healthFailures, herr), false
				}
				continue
			}
			healthFailures = 0
			s.recordHealthy(ctx, adapter)
		}
	}
}

func (s *Supervisor) recordFailure(ctx context.Context, adapter *supervisedAdapter, cause error) bool {
	adapter.mu.Lock()
	adapter.failures++
	failures := adapter.failures
	adapter.hadFailure = true
	deadNow := failures >= s.cfg.SupervisionDeadAfterFailures
	if deadNow {
		adapter.dead = true
	}
	adapter.mu.Unlock()

	reason := "adapter failed"
	if cause != nil {
		reason = cause.Error()
	}
	s.submitCoreNotice(ctx, core.AdapterFailureNotice(
		adapter.item.Direction,
		adapter.item.Name,
		core.SeverityWarning,
		adapter.item.Direction+" adapter failed",
		reason,
	))
	if deadNow {
		s.logger.Error(adapter.item.Direction+" adapter declared dead", "name", adapter.item.Name, "failures", failures)
		s.submitCoreNotice(ctx, core.AdapterFailureNotice(
			adapter.item.Direction,
			adapter.item.Name,
			core.SeverityCritical,
			adapter.item.Direction+" adapter dead",
			reason,
		))
		return true
	}
	return false
}

func (s *Supervisor) recordHealthy(ctx context.Context, adapter *supervisedAdapter) {
	adapter.mu.Lock()
	hadFailure := adapter.hadFailure
	adapter.failures = 0
	adapter.hadFailure = false
	if adapter.backoff != s.cfg.SupervisionRestartBackoffInitial {
		adapter.backoff = s.cfg.SupervisionRestartBackoffInitial
	}
	adapter.mu.Unlock()
	if !hadFailure {
		return
	}
	s.submitCoreNotice(ctx, core.AdapterRecoveryNotice(adapter.item.Direction, adapter.item.Name))
}

func (s *Supervisor) submitCoreNotice(ctx context.Context, notice core.Notice) {
	if s.handler == nil {
		return
	}
	if err := s.handler.Submit(ctx, notice); err != nil {
		s.logger.Error("core adapter notice failed", "id", notice.ID, "type", notice.Type, "subject", notice.Subject, "err", err)
	}
}

func (s *Supervisor) sleepBackoff(ctx context.Context, adapter *supervisedAdapter) bool {
	adapter.mu.Lock()
	delay := adapter.backoff
	next := delay * 2
	if next > s.cfg.SupervisionRestartBackoffMax {
		next = s.cfg.SupervisionRestartBackoffMax
	}
	adapter.backoff = next
	adapter.mu.Unlock()

	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-adapter.restartCh:
		return true
	case <-timer.C:
		return true
	}
}

// Handle is the exported supervised adapter handle used by cmd tests.
type Handle = supervisedAdapter
