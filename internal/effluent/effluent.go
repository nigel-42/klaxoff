// Package effluent holds outbound delivery types and the send contract used by core.
package effluent

import (
	"context"
	"time"
)

// DigestItem is one summarized message inside a digest delivery.
type DigestItem struct {
	ID               string
	Source           string
	Subject          string
	Topic            string
	Severity         string
	Time             time.Time
	ReceivedAt       time.Time
	Title            string
	Body             string
	ResolutionNotice bool
	Times            []time.Time
	AckActions       []string
	ResolveActions   []string
}

// Delivery is one outbound send. Core fills this after the scheduled message
// has been moved to the outbox.
type Delivery struct {
	ID               string
	Source           string
	Subject          string
	Topic            string
	Severity         string
	Time             time.Time
	ReceivedAt       time.Time
	Title            string
	Body             string
	OutboxID         int64
	Adapter          string
	Target           string
	CaseID           *int64
	ResolutionNotice bool
	Kind             string
	Digest           []DigestItem
	AckActions       []string
	ResolveActions   []string
}

// Receipt is a delivery confirmation reported by an adapter.
type Receipt struct {
	OutboxID int64
	Value    string
	Failed   bool
}

// ReceiptSink accepts a delivery receipt from an effluent adapter. Core then
// clears the matching outbox entry. A late receipt after give-up is ignored.
type ReceiptSink interface {
	DeliveryReceipt(ctx context.Context, receipt Receipt) error
}

// Adapter is the send contract core uses for one effluent kind.
type Adapter interface {
	Send(ctx context.Context, delivery Delivery) error
	SupportsDeliveryReceipts() bool
	Backoff(attempt int) time.Duration
	GiveUpAfter() time.Duration
	DeadAfterConsecutiveFailures() int
}
