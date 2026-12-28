package core

import (
	"errors"
	"fmt"
)

// ErrInvalidActionToken means the ack or resolve token is missing, unknown, or expired.
var ErrInvalidActionToken = errors.New("invalid action token")

// ErrCaseAlreadyClosed means the action token named a case that is no longer open.
var ErrCaseAlreadyClosed = errors.New("case already closed")

// ErrNotFound means the named topic, route, case, target, or similar resource is missing.
var ErrNotFound = errors.New("not found")

// ErrLastRoute means a topic route delete would leave the topic with no routes.
var ErrLastRoute = errors.New("cannot delete the last remaining route")

// IsInvalidActionToken reports whether err is an invalid or expired action token.
func IsInvalidActionToken(err error) bool {
	return errors.Is(err, ErrInvalidActionToken)
}

// IsCaseAlreadyClosed reports whether err is an already-closed case.
func IsCaseAlreadyClosed(err error) bool {
	return errors.Is(err, ErrCaseAlreadyClosed)
}

// IsNotFound reports whether err is a missing resource.
func IsNotFound(err error) bool {
	return errors.Is(err, ErrNotFound)
}

// IsLastRoute reports whether err is a last-route delete.
func IsLastRoute(err error) bool {
	return errors.Is(err, ErrLastRoute)
}

// InvalidError means the notice must be rejected. Retrying will not help.
type InvalidError struct {
	Reason string
}

func (e *InvalidError) Error() string {
	if e == nil || e.Reason == "" {
		return "invalid notice"
	}
	return "invalid notice: " + e.Reason
}

// Invalid returns an invalid-notice error.
func Invalid(reason string) error {
	return &InvalidError{Reason: reason}
}

// TemporaryError means the adapter may ask the source to retry.
type TemporaryError struct {
	Err error
}

func (e *TemporaryError) Error() string {
	if e == nil || e.Err == nil {
		return "temporary failure"
	}
	return "temporary failure: " + e.Err.Error()
}

func (e *TemporaryError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// Temporary wraps err as a temporary failure.
func Temporary(err error) error {
	if err == nil {
		return nil
	}
	return &TemporaryError{Err: err}
}

// IsInvalid reports whether err is an invalid-notice error.
func IsInvalid(err error) bool {
	_, ok := err.(*InvalidError)
	return ok
}

// IsTemporary reports whether err is a temporary failure.
func IsTemporary(err error) bool {
	_, ok := err.(*TemporaryError)
	return ok
}

func invalidf(format string, args ...any) error {
	return Invalid(fmt.Sprintf(format, args...))
}
