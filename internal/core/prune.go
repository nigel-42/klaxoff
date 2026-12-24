package core

import (
	"context"
	"fmt"
	"time"
)

const defaultLogPruneInterval = 3600 * time.Second

// RunLogPruner runs a dedicated supervised prune loop. It prunes immediately
// on startup, then repeats on the stored message_log_prune_interval_seconds,
// re-reading that interval each cycle. Context cancellation waits for any
// in-progress pass to finish.
func (h *Handler) RunLogPruner(ctx context.Context) {
	initial, maxBackoff, deadAfter := h.supervisionLimits()
	state := logPrunerState{backoff: initial}
	for ctx.Err() == nil {
		err := h.runLogPrunerLoop(ctx, &state, initial)
		if ctx.Err() != nil {
			return
		}
		state.failures++
		reason := "log pruner stopped"
		if err != nil {
			reason = err.Error()
		}
		h.log().Error("log pruner stopped", "err", err, "failures", state.failures)
		h.submitLogPruningFailed(context.WithoutCancel(ctx), SeverityWarning, "log pruning restarted", reason)
		if state.failures >= deadAfter {
			h.log().Error("log pruner declared dead", "failures", state.failures)
			h.submitLogPruningFailed(context.WithoutCancel(ctx), SeverityCritical, "log pruning stopped", reason)
			return
		}
		if !h.sleepLogPruneBackoff(ctx, state.backoff) {
			return
		}
		next := state.backoff * 2
		if next > maxBackoff {
			next = maxBackoff
		}
		state.backoff = next
	}
}

type logPrunerState struct {
	failures int
	backoff  time.Duration
}

func (h *Handler) runLogPrunerLoop(ctx context.Context, state *logPrunerState, initialBackoff time.Duration) (err error) {
	defer func() {
		if rec := recover(); rec != nil {
			err = fmt.Errorf("panic: %v", rec)
		}
	}()
	for {
		if ctx.Err() != nil {
			return nil
		}
		h.runLogPrunePass(context.WithoutCancel(ctx))
		if state.failures > 0 {
			state.failures = 0
			state.backoff = initialBackoff
		}
		interval, ierr := h.logPruneInterval()
		if ierr != nil {
			h.log().Error("read log prune interval failed", "err", ierr)
			h.submitLogPruningFailed(context.WithoutCancel(ctx), SeverityWarning, "log pruning failed", ierr.Error())
			interval = defaultLogPruneInterval
		}
		if !h.waitLogPruneInterval(ctx, interval) {
			return nil
		}
	}
}

func (h *Handler) runLogPrunePass(ctx context.Context) {
	now := h.now()
	if err := h.Store.PruneInputLog(now); err != nil {
		h.log().Error("input log prune failed", "err", err)
		h.submitLogPruningFailed(ctx, SeverityWarning, "log pruning failed", err.Error())
	}
	if err := h.Store.PruneOutputLog(now); err != nil {
		h.log().Error("output log prune failed", "err", err)
		h.submitLogPruningFailed(ctx, SeverityWarning, "log pruning failed", err.Error())
	}
	if err := h.Store.PruneExpiredActionTokens(now); err != nil {
		h.log().Error("action token prune failed", "err", err)
		h.submitLogPruningFailed(ctx, SeverityWarning, "log pruning failed", err.Error())
	}
}

func (h *Handler) logPruneInterval() (time.Duration, error) {
	seconds, err := h.Store.GetMessageLogPruneIntervalSeconds()
	if err != nil {
		return 0, err
	}
	if seconds < 1 {
		seconds = int(defaultLogPruneInterval / time.Second)
	}
	return time.Duration(seconds) * time.Second, nil
}

func (h *Handler) waitLogPruneInterval(ctx context.Context, d time.Duration) bool {
	if h.logPruneWait != nil {
		return h.logPruneWait(ctx, d)
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (h *Handler) sleepLogPruneBackoff(ctx context.Context, delay time.Duration) bool {
	if h.logPruneBackoffWait != nil {
		return h.logPruneBackoffWait(ctx, delay)
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (h *Handler) supervisionLimits() (time.Duration, time.Duration, int) {
	initial := h.SupervisionRestartBackoffInitial
	if initial <= 0 {
		initial = 200 * time.Millisecond
	}
	maxBackoff := h.SupervisionRestartBackoffMax
	if maxBackoff <= 0 {
		maxBackoff = 5 * time.Second
	}
	deadAfter := h.SupervisionDeadAfterFailures
	if deadAfter <= 0 {
		deadAfter = 10
	}
	return initial, maxBackoff, deadAfter
}

func (h *Handler) submitLogPruningFailed(ctx context.Context, severity, title, body string) {
	notice := Notice{
		ID:       nextCoreNoticeID("log", "pruning"),
		Source:   CoreFailureSource,
		Type:     TypeNotify,
		Subject:  logPruningSubject,
		Time:     h.now(),
		Topic:    logPruningFailed,
		Severity: severity,
		Data: NoticeData{
			Title: title,
			Body:  body,
		},
	}
	if err := h.Submit(ctx, notice); err != nil {
		h.log().Error("internal notice failed", "topic", logPruningFailed, "err", err)
	}
}
