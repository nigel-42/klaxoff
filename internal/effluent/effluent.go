// Package effluent holds output channel interfaces and implementations.
package effluent

import (
	"context"
	"time"
)

// Delivery is one outbound send. Core fills this after the scheduled message
// has been moved to the outbox.
type Delivery struct {
	OutboxID         int64
	Adapter          string
	Target           string
	Payload          string
	CaseID           *int64
	ResolutionNotice bool
}

// Receipt is a delivery confirmation reported by an adapter.
type Receipt struct {
	OutboxID int64
	Value    string
}

// ReceiptSink accepts a delivery receipt from an effluent adapter. Core then
// clears the matching outbox entry. A late receipt after give-up is ignored.
type ReceiptSink interface {
	DeliveryReceipt(ctx context.Context, receipt Receipt) error
}

// Adapter is one compiled-in output plugin. Send returns an error when the
// send fails. SupportsDeliveryReceipts is declared by the adapter. Backoff
// and GiveUpAfter are owned by the adapter. GiveUpAfter is one duration.
type Adapter interface {
	Name() string
	Send(ctx context.Context, delivery Delivery) error
	SupportsDeliveryReceipts() bool
	Backoff(attempt int) time.Duration
	GiveUpAfter() time.Duration
	DeadAfterConsecutiveFailures() int
}
