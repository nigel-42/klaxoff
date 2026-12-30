package influent

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/nigel-42/klaxoff/internal/adaptercli"
	"github.com/nigel-42/klaxoff/internal/kinds/httpio"
)

func TestHTTPKeygenPrintsKeyAndSaltedHashEntry(t *testing.T) {
	fn, ok := adaptercli.Lookup(adaptercli.DirectionInfluent, "http", "keygen")
	if !ok {
		t.Fatal("http keygen command is not registered")
	}
	var stdout, stderr bytes.Buffer
	code := fn([]string{"--source", "https://status.example/hypervisor1"}, &stdout, &stderr)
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
	var entry httpio.HTTPKeyEntry
	if err := json.Unmarshal([]byte(entryLine), &entry); err != nil {
		t.Fatal(err)
	}
	if err := httpio.ValidateHTTPRuntimeConfig([]byte(`{"keys":[` + entryLine + `]}`)); err != nil {
		t.Fatal(err)
	}
	if len(entry.Sources) != 1 || entry.Sources[0] != "https://status.example/hypervisor1" {
		t.Fatalf("entry sources = %#v", entry.Sources)
	}
}

func TestHTTPKeygenRequiresSource(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := runHTTPKeygen(nil, &stdout, &stderr)
	if code == 0 {
		t.Fatal("expected keygen without --source to fail")
	}
	if !strings.Contains(stderr.String(), "--source") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}
