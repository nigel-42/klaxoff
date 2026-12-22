package core

import "fmt"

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

// IsInvalid reports whether err is an invalid-notice error.
func IsInvalid(err error) bool {
	_, ok := err.(*InvalidError)
	return ok
}

func invalidf(format string, args ...any) error {
	return Invalid(fmt.Sprintf(format, args...))
}
