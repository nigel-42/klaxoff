package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestVersionSubcommandPrintsIdentity(t *testing.T) {
	var stderr bytes.Buffer
	orig := stdout
	var out bytes.Buffer
	stdout = &out
	t.Cleanup(func() { stdout = orig })

	code := run([]string{"version"}, func(string) (string, bool) { return "", false }, nil, &stderr)
	if code != 0 {
		t.Fatalf("version exit %d stderr=%q", code, stderr.String())
	}
	got := out.String()
	for _, key := range []string{"version:", "commit:", "build_time:"} {
		if !strings.Contains(got, key) {
			t.Fatalf("stdout = %q, missing %s", got, key)
		}
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
}
