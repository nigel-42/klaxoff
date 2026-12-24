package core

import (
	"context"
)

const (
	sourceUpdateFailure    = "klaxoffCore.sourceUpdateFailure"
	targetUpdateFailure    = "klaxoffCore.targetUpdateFailure"
	ackSourceUpdateFailure = "klaxoffCore.ackSourceUpdateFailure"
)

// PublishSources replaces one influent adapter's published source list.
func (h *Handler) PublishSources(ctx context.Context, adapter string, sources []string) error {
	if err := h.Store.PublishSources(ctx, adapter, sources); err != nil {
		h.reportPublishFailure(ctx, sourceUpdateFailure, adapter, firstName(sources, adapter), err)
		return err
	}
	return nil
}

// PublishTargets replaces one effluent adapter's published target list.
func (h *Handler) PublishTargets(ctx context.Context, adapter string, targets []string) error {
	if err := h.Store.PublishTargets(ctx, adapter, targets); err != nil {
		h.reportPublishFailure(ctx, targetUpdateFailure, adapter, firstName(targets, adapter), err)
		return err
	}
	return nil
}

// PublishAckSources replaces one influent adapter's published ack-source list.
func (h *Handler) PublishAckSources(ctx context.Context, adapter string, ackSources []string) error {
	if err := h.Store.PublishAckSources(ctx, adapter, ackSources); err != nil {
		h.reportPublishFailure(ctx, ackSourceUpdateFailure, adapter, firstName(ackSources, adapter), err)
		return err
	}
	return nil
}

func (h *Handler) reportPublishFailure(ctx context.Context, topic, adapter, name string, cause error) {
	notice := Notice{
		ID:       nextCoreNoticeID("publish", adapter+"-"+name),
		Source:   CoreFailureSource,
		Type:     TypeNotify,
		Subject:  adapter + "/" + name,
		Time:     h.now(),
		Topic:    topic,
		Severity: SeverityWarning,
		Data: NoticeData{
			Title: "config update failed",
			Body:  cause.Error(),
		},
	}
	if err := h.Submit(ctx, notice); err != nil {
		h.log().Error("internal notice failed", "topic", topic, "err", err)
	}
}

func firstName(names []string, fallback string) string {
	if len(names) == 0 || names[0] == "" {
		return fallback
	}
	return names[0]
}

// BoundSourcePublisher binds PublishSources to one influent adapter name.
type BoundSourcePublisher struct {
	Handler *Handler
	Adapter string
}

// PublishSources publishes sources for the bound adapter.
func (p BoundSourcePublisher) PublishSources(ctx context.Context, sources []string) error {
	return p.Handler.PublishSources(ctx, p.Adapter, sources)
}

// BoundTargetPublisher binds PublishTargets to one effluent adapter name.
type BoundTargetPublisher struct {
	Handler *Handler
	Adapter string
}

// PublishTargets publishes targets for the bound adapter.
func (p BoundTargetPublisher) PublishTargets(ctx context.Context, targets []string) error {
	return p.Handler.PublishTargets(ctx, p.Adapter, targets)
}

// BoundAckSourcePublisher binds PublishAckSources to one influent adapter name.
type BoundAckSourcePublisher struct {
	Handler *Handler
	Adapter string
}

// PublishAckSources publishes ack sources for the bound adapter.
func (p BoundAckSourcePublisher) PublishAckSources(ctx context.Context, ackSources []string) error {
	return p.Handler.PublishAckSources(ctx, p.Adapter, ackSources)
}
