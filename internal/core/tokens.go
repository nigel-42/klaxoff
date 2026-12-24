package core

import (
	"context"
	"strings"
	"time"

	"github.com/nigel-42/klaxoff/internal/effluent"
	"github.com/nigel-42/klaxoff/internal/storage"
)

func (h *Handler) attachActionStrings(ctx context.Context, delivery *effluent.Delivery, entry storage.OutboxEntry, now time.Time) {
	if delivery.Kind == storage.KindDigest || len(delivery.Digest) > 0 {
		h.attachDigestActions(ctx, delivery, entry, now)
		return
	}
	if entry.CaseID == nil {
		return
	}
	open, err := h.caseByID(*entry.CaseID)
	if err != nil || open == nil {
		return
	}
	ack, resolve := h.actionStringsForCase(ctx, *open, entry.Adapter, entry.Target, now)
	delivery.AckActions = ack
	delivery.ResolveActions = resolve
}

func (h *Handler) attachDigestActions(ctx context.Context, delivery *effluent.Delivery, entry storage.OutboxEntry, now time.Time) {
	newest := newestEligibleDigestIndex(delivery.Digest)
	if newest < 0 {
		return
	}
	item := delivery.Digest[newest]
	open, err := h.Store.FindOpenCase(item.Source, item.Subject)
	if err != nil || open == nil {
		return
	}
	ack, resolve := h.actionStringsForCase(ctx, *open, entry.Adapter, entry.Target, now)
	delivery.Digest[newest].AckActions = ack
	delivery.Digest[newest].ResolveActions = resolve
}

func newestEligibleDigestIndex(items []effluent.DigestItem) int {
	newest := -1
	var newestAt time.Time
	for i, item := range items {
		if item.ResolutionNotice {
			continue
		}
		at := item.ReceivedAt
		if at.IsZero() && len(item.Times) > 0 {
			at = item.Times[len(item.Times)-1]
		}
		if newest < 0 || at.After(newestAt) || (at.Equal(newestAt) && i > newest) {
			newest = i
			newestAt = at
		}
	}
	return newest
}

func (h *Handler) actionStringsForCase(ctx context.Context, open storage.Case, adapter, target string, now time.Time) ([]string, []string) {
	rule, err := h.lookupRule(open.Topic, open.Severity)
	if err != nil || rule == nil || rule.OneTime {
		return nil, nil
	}
	level := levelByNumber(*rule, open.EscalationLevel)
	var acks, resolves []string
	for _, ackSource := range level.AckSources {
		influentAdapter, name, ok := splitAckSource(ackSource)
		if !ok {
			h.log().Warn("invalid ack source", "ack_source", ackSource)
			continue
		}
		published, err := h.Store.AckSourcePublished(influentAdapter, name)
		if err != nil {
			h.log().Warn("ack source lookup failed", "ack_source", ackSource, "err", err)
			continue
		}
		if !published {
			h.log().Warn("ack source is not published", "ack_source", ackSource)
			continue
		}
		formatter := h.influentActionAdapter(influentAdapter)
		if formatter == nil {
			h.log().Warn("ack source adapter is not running", "adapter", influentAdapter, "ack_source", name)
			continue
		}
		if level.AckTimeoutSeconds > 0 {
			if formatted, ok := h.formatAction(ctx, formatter, influentAdapter, name, ActionKindAck, open.ID, adapter, target, now); ok {
				acks = append(acks, formatted)
			}
		}
		if formatted, ok := h.formatAction(ctx, formatter, influentAdapter, name, ActionKindResolve, open.ID, adapter, target, now); ok {
			resolves = append(resolves, formatted)
		}
	}
	return acks, resolves
}

func (h *Handler) formatAction(ctx context.Context, formatter UserActionAdapter, influentAdapter, ackSource, kind string, caseID int64, adapter, target string, now time.Time) (string, bool) {
	plain, err := h.Store.MintActionToken(storage.ActionToken{
		CaseID:     caseID,
		Adapter:    adapter,
		Target:     target,
		ActionKind: kind,
		CreatedAt:  now,
	})
	if err != nil {
		h.log().Warn("mint action token failed", "kind", kind, "err", err)
		return "", false
	}
	formatted, err := formatter.FormatAction(ctx, ActionFormatRequest{
		Kind:      kind,
		Token:     plain,
		AckSource: ackSource,
		CaseID:    caseID,
		Adapter:   adapter,
		Target:    target,
	})
	if err != nil {
		h.log().Warn("format action failed", "adapter", influentAdapter, "ack_source", ackSource, "kind", kind, "err", err)
		return "", false
	}
	if strings.TrimSpace(formatted) == "" {
		h.log().Warn("format action returned empty string", "adapter", influentAdapter, "ack_source", ackSource, "kind", kind)
		return "", false
	}
	return formatted, true
}

func splitAckSource(value string) (string, string, bool) {
	adapter, name, ok := strings.Cut(value, "/")
	if !ok || adapter == "" || name == "" {
		return "", "", false
	}
	return adapter, name, true
}
