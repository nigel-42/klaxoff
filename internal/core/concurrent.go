package core

import (
	"context"
	"sync"
	"time"

	"github.com/nigel-42/klaxoff/internal/storage"
)

const defaultSendConcurrency = 10

func (h *Handler) sendConcurrency() int {
	if h.SendConcurrency > 0 {
		return h.SendConcurrency
	}
	return defaultSendConcurrency
}

func (h *Handler) sendScheduledConcurrently(ctx context.Context, msgs []storage.ScheduledMessage, now time.Time) error {
	groups, order := groupScheduledByTarget(msgs)
	return h.runTargetSends(ctx, order, func(ctx context.Context, key string) error {
		for _, msg := range groups[key] {
			if err := h.dispatchLiveScheduledMessage(ctx, msg, now); err != nil {
				return err
			}
		}
		return nil
	})
}

func (h *Handler) sendOutboxConcurrently(ctx context.Context, entries []storage.OutboxEntry, now time.Time) error {
	groups, order := groupOutboxByTarget(entries)
	return h.runTargetSends(ctx, order, func(ctx context.Context, key string) error {
		for _, entry := range groups[key] {
			if err := h.sendOutboxEntry(ctx, entry, now, true); err != nil {
				return err
			}
		}
		return nil
	})
}

func (h *Handler) runTargetSends(ctx context.Context, targets []string, send func(context.Context, string) error) error {
	if len(targets) == 0 {
		return nil
	}
	sem := make(chan struct{}, h.sendConcurrency())
	errCh := make(chan error, len(targets))
	var wg sync.WaitGroup
	for _, target := range targets {
		wg.Add(1)
		go func(target string) {
			defer wg.Done()
			select {
			case <-ctx.Done():
				errCh <- ctx.Err()
				return
			case sem <- struct{}{}:
			}
			defer func() { <-sem }()
			if err := send(ctx, target); err != nil {
				errCh <- err
			}
		}(target)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		if err != nil {
			return err
		}
	}
	return nil
}

func groupScheduledByTarget(msgs []storage.ScheduledMessage) (map[string][]storage.ScheduledMessage, []string) {
	groups := map[string][]storage.ScheduledMessage{}
	var order []string
	for _, msg := range msgs {
		key := targetKey(msg.Adapter, msg.Target)
		if _, ok := groups[key]; !ok {
			order = append(order, key)
		}
		groups[key] = append(groups[key], msg)
	}
	return groups, order
}

func groupOutboxByTarget(entries []storage.OutboxEntry) (map[string][]storage.OutboxEntry, []string) {
	groups := map[string][]storage.OutboxEntry{}
	var order []string
	for _, entry := range entries {
		key := targetKey(entry.Adapter, entry.Target)
		if _, ok := groups[key]; !ok {
			order = append(order, key)
		}
		groups[key] = append(groups[key], entry)
	}
	return groups, order
}
