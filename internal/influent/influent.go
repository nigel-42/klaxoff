// Package influent holds inbound notice types and the HTTP keygen CLI.
package influent

import (
	"github.com/nigel-42/klaxoff/internal/core"
	"github.com/nigel-42/klaxoff/internal/kinds/httpio"
)

const (
	httpAdapterName    = "http"
	httpAckAdapterName = "http-ack"

	// ActionKindAck is a user acknowledgement.
	ActionKindAck = core.ActionKindAck
	// ActionKindResolve is a user resolve.
	ActionKindResolve = core.ActionKindResolve
)

// UserActionAdapter formats ack and resolve links.
type UserActionAdapter = core.UserActionAdapter

// GenerateAPIKey returns a high-entropy API key and its salted hash entry.
func GenerateAPIKey(sources []string) (string, httpio.HTTPKeyEntry, error) {
	return httpio.GenerateAPIKey(sources)
}
