package smtp

import "github.com/nigel-42/klaxoff/internal/kind"

type targetSettings struct {
	To    []string `json:"to" required:"true" min_items:"1"`
	Actor string   `json:"actor"`
}

func (targetSettings) Describe() map[string]kind.FieldDesc {
	return map[string]kind.FieldDesc{
		"to":    {Label: "To", Help: "Recipient email addresses"},
		"actor": {Label: "Actor"},
	}
}

func validateTarget(row *targetSettings) []kind.FieldError {
	if row == nil {
		return nil
	}
	var errs []kind.FieldError
	if len(row.To) == 0 {
		errs = append(errs, kind.FieldError{Field: "to", Message: "is required"})
	}
	for _, addr := range row.To {
		if !validEmail(addr) {
			errs = append(errs, kind.FieldError{Field: "to", Message: "must be an email address"})
			break
		}
	}
	if stringsContainBreak(row.Actor) {
		errs = append(errs, kind.FieldError{Field: "actor", Message: "must not contain line breaks"})
	}
	return errs
}

func stringsContainBreak(value string) bool {
	for _, r := range value {
		if r == '\r' || r == '\n' {
			return true
		}
	}
	return false
}
