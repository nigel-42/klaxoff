package main

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestAdapterCLIDispatchesHTTPKeygen(t *testing.T) {
	var out, stderr bytes.Buffer
	orig := stdout
	stdout = &out
	t.Cleanup(func() { stdout = orig })

	code := run([]string{"influent", "http", "keygen", "--source", "https://status.example/hypervisor1"}, func(string) (string, bool) { return "", false }, nil, &stderr)
	if code != 0 {
		t.Fatalf("adapter CLI exit %d stderr=%q", code, stderr.String())
	}
	if !strings.Contains(out.String(), "key: ") || !strings.Contains(out.String(), "entry: ") {
		t.Fatalf("stdout = %q", out.String())
	}
}

func TestAdapterCLIDoesNotNeedDatabaseOrEnabledAdapter(t *testing.T) {
	var out, stderr bytes.Buffer
	orig := stdout
	stdout = &out
	t.Cleanup(func() { stdout = orig })

	code := run([]string{"influent", "http", "keygen", "--source", "src"}, func(string) (string, bool) { return "", false }, nil, &stderr)
	if code != 0 {
		t.Fatalf("adapter CLI exit %d stderr=%q", code, stderr.String())
	}
}

func TestTopLevelKeygenIsRemoved(t *testing.T) {
	var stderr bytes.Buffer
	code := run([]string{"keygen", "--source", "src"}, func(string) (string, bool) { return "", false }, nil, &stderr)
	if code == 0 {
		t.Fatal("expected top-level keygen to fail")
	}
}

func TestProcessAdapterCLIKeygen(t *testing.T) {
	bin := buildKlaxoff(t)
	cmd := exec.Command(bin, "influent", "http", "keygen", "--source", "src")
	cmd.Dir = t.TempDir()
	cmd.Env = withoutKlaxoffEnv(os.Environ())
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("process keygen: %v output=%q", err, out)
	}
	if !strings.Contains(string(out), "key: ") || !strings.Contains(string(out), "entry: ") {
		t.Fatalf("output = %q", out)
	}
}

func TestUnknownAdapterCLICommandFails(t *testing.T) {
	var stderr bytes.Buffer
	code := run([]string{"influent", "http", "missing"}, func(string) (string, bool) { return "", false }, nil, &stderr)
	if code == 0 {
		t.Fatal("expected unknown adapter command to fail")
	}
	if !strings.Contains(stderr.String(), "unknown influent adapter command") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}
