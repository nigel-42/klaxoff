package main

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/nigel-42/klaxoff/internal/config"
	"github.com/nigel-42/klaxoff/internal/core"
	"github.com/nigel-42/klaxoff/internal/influent"
)

// Supervisor runs enabled adapters and can restart one adapter on request.
type Supervisor struct {
	cfg     config.Config
	handler influent.Sink
	logger  *slog.Logger

	mu       sync.Mutex
	adapters map[string]*supervisedAdapter
}

type supervisedAdapter struct {
	item preparedAdapter

	mu            sync.Mutex
	failures      int
	backoff       time.Duration
	dead          bool
	hadFailure    bool
	manualRestart bool
	cancelRun     context.CancelFunc
	restartCh     chan struct{}
}

func newSupervisor(cfg config.Config, handler influent.Sink, logger *slog.Logger) *Supervisor {
	cfg = cfg.WithSupervisionDefaults()
	return &Supervisor{
		cfg:      cfg,
		handler:  handler,
		logger:   logger,
		adapters: map[string]*supervisedAdapter{},
	}
}

// Restart clears the adapter's consecutive-failure counter and backoff and
// starts it again, including when it has been declared dead. A running
// adapter is stopped and started again.
func (s *Supervisor) Restart(name string) error {
	s.mu.Lock()
	adapter, ok := s.adapters[name]
	s.mu.Unlock()
	if !ok {
		return fmt.Errorf("unknown supervised adapter %q", name)
	}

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
	return nil
}

func (s *Supervisor) Dead(name string) bool {
	s.mu.Lock()
	adapter, ok := s.adapters[name]
	s.mu.Unlock()
	if !ok {
		return false
	}
	adapter.mu.Lock()
	defer adapter.mu.Unlock()
	return adapter.dead
}

func (s *Supervisor) Failures(name string) int {
	s.mu.Lock()
	adapter, ok := s.adapters[name]
	s.mu.Unlock()
	if !ok {
		return 0
	}
	adapter.mu.Lock()
	defer adapter.mu.Unlock()
	return adapter.failures
}

func (s *Supervisor) Backoff(name string) time.Duration {
	s.mu.Lock()
	adapter, ok := s.adapters[name]
	s.mu.Unlock()
	if !ok {
		return 0
	}
	adapter.mu.Lock()
	defer adapter.mu.Unlock()
	return adapter.backoff
}

func (s *Supervisor) add(item preparedAdapter) *supervisedAdapter {
	adapter := &supervisedAdapter{
		item:      item,
		backoff:   s.cfg.SupervisionRestartBackoffInitial,
		restartCh: make(chan struct{}, 1),
	}
	s.mu.Lock()
	s.adapters[item.name] = adapter
	s.mu.Unlock()
	return adapter
}

func (s *Supervisor) run(ctx context.Context, adapter *supervisedAdapter) {
	current := adapter.item.adapter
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
			current = adapter.item.factory()
			if err := current.Prepare(ctx, adapter.item.opts); err != nil {
				s.logger.Error("influent adapter prepare failed", "name", adapter.item.name, "err", err)
				current = nil
				if s.recordFailure(ctx, adapter, err, false) {
					continue
				}
				if !s.sleepBackoff(ctx, adapter) {
					return
				}
				continue
			}
		}

		err, manual := s.runOnce(ctx, adapter, current)
		current = nil
		if ctx.Err() != nil {
			return
		}
		if manual {
			continue
		}
		if err != nil {
			s.logger.Error("influent adapter stopped", "name", adapter.item.name, "err", err)
		} else {
			s.logger.Error("influent adapter exited", "name", adapter.item.name)
		}
		if s.recordFailure(ctx, adapter, err, true) {
			continue
		}
		if !s.sleepBackoff(ctx, adapter) {
			return
		}
	}
}

func (s *Supervisor) runOnce(ctx context.Context, adapter *supervisedAdapter, current influent.Adapter) (error, bool) {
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
		done <- current.Start(runCtx, s.handler)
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
				s.logger.Error("influent adapter healthcheck failed", "name", current.Name(), "err", herr, "failures", healthFailures)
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

func (s *Supervisor) recordFailure(ctx context.Context, adapter *supervisedAdapter, cause error, _ bool) bool {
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
		core.DirectionInfluent,
		adapter.item.name,
		core.SeverityWarning,
		"influent adapter failed",
		reason,
	))
	if deadNow {
		s.logger.Error("influent adapter declared dead", "name", adapter.item.name, "failures", failures)
		s.submitCoreNotice(ctx, core.AdapterFailureNotice(
			core.DirectionInfluent,
			adapter.item.name,
			core.SeverityCritical,
			"influent adapter dead",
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
	s.submitCoreNotice(ctx, core.AdapterRecoveryNotice(core.DirectionInfluent, adapter.item.name))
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
