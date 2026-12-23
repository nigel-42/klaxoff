package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/nigel-42/klaxoff/internal/influent"
)

func TestKeygenPrintsKeyAndSaltedHashEntry(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := runKeygen([]string{"--source", "https://status.example/hypervisor1"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("keygen exit %d stderr=%q", code, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "key: ") || !strings.Contains(out, "entry: ") {
		t.Fatalf("keygen output = %q", out)
	}

	var key, entryLine string
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if strings.HasPrefix(line, "key: ") {
			key = strings.TrimPrefix(line, "key: ")
		}
		if strings.HasPrefix(line, "entry: ") {
			entryLine = strings.TrimPrefix(line, "entry: ")
		}
	}
	if key == "" {
		t.Fatal("missing generated key")
	}
	if strings.Contains(entryLine, key) {
		t.Fatal("salted hash entry must not contain the plaintext key")
	}
	var entry influent.HTTPKeyEntry
	if err := json.Unmarshal([]byte(entryLine), &entry); err != nil {
		t.Fatal(err)
	}
	if err := influent.ValidateHTTPRuntimeConfig([]byte(`{"keys":[` + entryLine + `]}`)); err != nil {
		t.Fatal(err)
	}
	if len(entry.Sources) != 1 || entry.Sources[0] != "https://status.example/hypervisor1" {
		t.Fatalf("entry sources = %#v", entry.Sources)
	}
}

func TestKeygenRequiresSource(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := runKeygen(nil, &stdout, &stderr)
	if code == 0 {
		t.Fatal("expected keygen without --source to fail")
	}
	if !strings.Contains(stderr.String(), "--source") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestRunKeygenSubcommand(t *testing.T) {
	var out, stderr bytes.Buffer
	orig := stdout
	stdout = &out
	t.Cleanup(func() { stdout = orig })

	code := run([]string{"keygen", "--source", "src"}, func(string) (string, bool) { return "", false }, nil, &stderr)
	if code != 0 {
		t.Fatalf("run keygen exit %d stderr=%q", code, stderr.String())
	}
	if !strings.Contains(out.String(), "key: ") {
		t.Fatalf("stdout = %q", out.String())
	}
}
