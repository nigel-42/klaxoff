package adaptercli

import (
	"io"
	"testing"
)

func TestRegisterAndLookup(t *testing.T) {
	Register(DirectionInfluent, "demo", "ping", func(args []string, stdout, stderr io.Writer) int {
		return 0
	})
	if _, ok := Lookup(DirectionInfluent, "demo", "ping"); !ok {
		t.Fatal("expected registered command")
	}
	if _, ok := Lookup(DirectionEffluent, "demo", "ping"); ok {
		t.Fatal("effluent lookup should not see influent command")
	}
	if !IsDirection(DirectionInfluent) || !IsDirection(DirectionEffluent) {
		t.Fatal("expected influent and effluent directions")
	}
}
