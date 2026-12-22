package core

import (
	"errors"
	"testing"
)

func TestInvalidAndTemporaryErrorsAreDistinct(t *testing.T) {
	invalid := Invalid("missing id")
	if !IsInvalid(invalid) || IsTemporary(invalid) {
		t.Fatalf("invalid error classified wrong: %v", invalid)
	}

	temp := Temporary(errors.New("database busy"))
	if !IsTemporary(temp) || IsInvalid(temp) {
		t.Fatalf("temporary error classified wrong: %v", temp)
	}
}
