package core

import (
	"strings"
	"time"
)

const (
	// TypeNotify is a normal alert or reminder.
	TypeNotify = "klaxoff.notify"
	// TypeResolve is a source resolve. It is its own message type.
	TypeResolve = "klaxoff.resolve"

	// SeverityInfo is the lowest severity.
	SeverityInfo = "info"
	// SeverityError sits between warning and critical.
	SeverityError = "error"
)

// SeverityRank returns the ordered rank of a severity. The fixed set, lowest
// to highest, is info, warning, error, critical. Unknown values return -1.
func SeverityRank(severity string) int {
	switch severity {
	case SeverityInfo:
		return 0
	case SeverityWarning:
		return 1
	case SeverityError:
		return 2
	case SeverityCritical:
		return 3
	default:
		return -1
	}
}

// IsValidSeverity reports whether severity is one of the fixed core values.
func IsValidSeverity(severity string) bool {
	return SeverityRank(severity) >= 0
}

// Notice is the internal notify or resolve message. Incoming notices carry
// no one-time flag. Klaxoff decides one-time versus case from the routing rule.
type Notice struct {
	ID               string     `json:"id"`
	Source           string     `json:"source"`
	Type             string     `json:"type"`
	Subject          string     `json:"subject"`
	Time             time.Time  `json:"time"`
	Topic            string     `json:"topic,omitempty"`
	Severity         string     `json:"severity,omitempty"`
	SeverityDecrease bool       `json:"severitydecrease,omitempty"`
	Data             NoticeData `json:"data,omitempty"`
	ReceivedAt       time.Time  `json:"received_at,omitempty"`
}

// NoticeData holds title, body, and optional extra fields for output channels.
type NoticeData struct {
	Title string         `json:"title,omitempty"`
	Body  string         `json:"body,omitempty"`
	Extra map[string]any `json:"extra,omitempty"`
}

// Validate rejects a notice that is missing a required field.
func (n Notice) Validate() error {
	if strings.TrimSpace(n.ID) == "" {
		return invalidf("id is required")
	}
	if strings.TrimSpace(n.Source) == "" {
		return invalidf("source is required")
	}
	if strings.TrimSpace(n.Type) == "" {
		return invalidf("type is required")
	}
	if n.Type != TypeNotify && n.Type != TypeResolve {
		return invalidf("type must be %s or %s", TypeNotify, TypeResolve)
	}
	if strings.TrimSpace(n.Subject) == "" {
		return invalidf("subject is required")
	}
	if n.Time.IsZero() {
		return invalidf("time is required")
	}
	if n.Type == TypeNotify {
		if strings.TrimSpace(n.Topic) == "" {
			return invalidf("topic is required")
		}
		if strings.TrimSpace(n.Severity) == "" {
			return invalidf("severity is required")
		}
		if !IsValidSeverity(n.Severity) {
			return invalidf("invalid severity %q", n.Severity)
		}
	}
	return nil
}
