package version

import (
	"strings"
	"testing"
)

func TestCurrentUnstampedDefaultsAreDevish(t *testing.T) {
	info := Current()
	if info.Version == "" {
		t.Fatal("version is empty")
	}
	if !strings.HasPrefix(info.Version, "dev") && info.Version != Version {
		t.Fatalf("unstamped version = %q, want a dev-ish value", info.Version)
	}
	if info.Commit == "" || info.BuildTime == "" {
		t.Fatalf("commit/build_time empty: %#v", info)
	}
}

func TestStringIncludesAllFields(t *testing.T) {
	got := String()
	for _, key := range []string{"version:", "commit:", "build_time:"} {
		if !strings.Contains(got, key) {
			t.Fatalf("String() = %q, missing %s", got, key)
		}
	}
}
