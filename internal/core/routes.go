package core

import (
	"strings"

	"github.com/nigel-42/klaxoff/internal/storage"
)

var coreSeverities = map[string]struct{}{
	SeverityInfo:     {},
	SeverityWarning:  {},
	SeverityError:    {},
	SeverityCritical: {},
}

// SaveTopicRoute writes one routing rule. A missing topic is created with that
// one route. Open cases for the topic reconcile through applyTopicConfig.
func (h *Handler) SaveTopicRoute(topic, severity string, rule storage.RoutingRule) error {
	topic = strings.TrimSpace(topic)
	severity = strings.TrimSpace(severity)
	if topic == "" {
		return Invalid("topic is required")
	}
	if _, ok := coreSeverities[severity]; !ok {
		return Invalid("severity must be info, warning, error, or critical")
	}
	if rule.Severity == "" {
		rule.Severity = severity
	}
	if rule.Severity != severity {
		return Invalid("path severity must match body severity")
	}
	rule.Topic = topic

	cfg, err := h.Store.GetTopicConfig(topic)
	if err != nil {
		return Temporary(err)
	}
	if cfg == nil {
		return h.SaveTopicConfig(storage.TopicConfig{Topic: topic, Routes: []storage.RoutingRule{rule}})
	}
	replaced := false
	routes := make([]storage.RoutingRule, 0, len(cfg.Routes)+1)
	for _, existing := range cfg.Routes {
		if existing.Severity == severity {
			routes = append(routes, rule)
			replaced = true
			continue
		}
		routes = append(routes, existing)
	}
	if !replaced {
		routes = append(routes, rule)
	}
	return h.SaveTopicConfig(storage.TopicConfig{Topic: topic, Routes: routes})
}

// SaveRoutingRule writes one routing rule and reconciles open cases.
func (h *Handler) SaveRoutingRule(topic, severity string, rule storage.RoutingRule) error {
	return h.SaveTopicRoute(topic, severity, rule)
}

// DeleteTopicRoute removes one severity from a topic. Deleting the last
// remaining route is rejected; delete the topic instead.
func (h *Handler) DeleteTopicRoute(topic, severity string) error {
	topic = strings.TrimSpace(topic)
	severity = strings.TrimSpace(severity)
	cfg, err := h.Store.GetTopicConfig(topic)
	if err != nil {
		return Temporary(err)
	}
	if cfg == nil {
		return ErrNotFound
	}
	found := false
	remaining := make([]storage.RoutingRule, 0, len(cfg.Routes))
	for _, rule := range cfg.Routes {
		if rule.Severity == severity {
			found = true
			continue
		}
		remaining = append(remaining, rule)
	}
	if !found {
		return ErrNotFound
	}
	if len(remaining) == 0 {
		return ErrLastRoute
	}
	return h.SaveTopicConfig(storage.TopicConfig{Topic: topic, Routes: remaining})
}

// DeleteRoutingRule removes one routing rule and reconciles open cases.
func (h *Handler) DeleteRoutingRule(topic, severity string) error {
	return h.DeleteTopicRoute(topic, severity)
}
