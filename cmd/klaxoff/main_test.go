package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunMissingRequiredSettingWritesError(t *testing.T) {
	var stderr bytes.Buffer
	code := run(nil, func(string) (string, bool) { return "", false }, &stderr)
	if code == 0 {
		t.Fatal("expected nonzero status when required plugin lists are missing")
	}
	if !strings.Contains(stderr.String(), "influent_plugins") || !strings.Contains(stderr.String(), "effluent_plugins") {
		t.Fatalf("stderr = %q, want missing plugin list names", stderr.String())
	}
}

func TestProcessMissingRequiredSettingExitsNonzero(t *testing.T) {
	bin := buildKlaxoff(t)
	cmd := exec.Command(bin)
	cmd.Dir = t.TempDir()
	cmd.Env = withoutKlaxoffEnv(os.Environ())
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected nonzero exit, output=%q", out)
	}
	if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() == 0 {
		t.Fatalf("exit error = %v, output=%q", err, out)
	}
	if len(bytes.TrimSpace(out)) == 0 {
		t.Fatal("expected an error message on missing required settings")
	}
}

func TestProcessMissingFileSucceedsWithEnvPlugins(t *testing.T) {
	bin := buildKlaxoff(t)
	cmd := exec.Command(bin)
	cmd.Dir = t.TempDir()
	cmd.Env = append(withoutKlaxoffEnv(os.Environ()),
		"KLAXOFF_INFLUENT_PLUGINS=http",
		"KLAXOFF_EFFLUENT_PLUGINS=slog",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("expected success with env plugin lists, err=%v output=%q", err, out)
	}
}

func TestProcessMissingFileSucceedsWithFlagPlugins(t *testing.T) {
	bin := buildKlaxoff(t)
	cmd := exec.Command(bin, "--influent-plugins", "http", "--effluent-plugins", "slog")
	cmd.Dir = t.TempDir()
	cmd.Env = withoutKlaxoffEnv(os.Environ())
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("expected success with flag plugin lists, err=%v output=%q", err, out)
	}
}

func buildKlaxoff(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "klaxoff")
	cmd := exec.Command("go", "build", "-o", bin, ".")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return bin
}

func withoutKlaxoffEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, item := range env {
		if strings.HasPrefix(item, "KLAXOFF_") {
			continue
		}
		out = append(out, item)
	}
	return out
}
