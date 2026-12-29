package main

import (
	"bytes"
	"database/sql"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/nigel-42/klaxoff/internal/storage"
	_ "modernc.org/sqlite"
)

func TestRunMissingRequiredSettingWritesError(t *testing.T) {
	var stderr bytes.Buffer
	code := run(nil, func(string) (string, bool) { return "", false }, nil, &stderr)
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
	proc := startKlaxoff(t, bin, httpListenArgs(t, nil), append(withoutKlaxoffEnv(os.Environ()),
		"KLAXOFF_INFLUENT_PLUGINS=http",
		"KLAXOFF_EFFLUENT_PLUGINS=slog",
	))
	proc.assertStillRunning(t)
	proc.stopWithSignal(t, syscall.SIGTERM)
}

func TestProcessMissingFileSucceedsWithFlagPlugins(t *testing.T) {
	bin := buildKlaxoff(t)
	proc := startKlaxoff(t, bin, httpListenArgs(t, []string{"--influent-plugins", "http", "--effluent-plugins", "slog"}), withoutKlaxoffEnv(os.Environ()))
	proc.assertStillRunning(t)
	proc.stopWithSignal(t, syscall.SIGTERM)
}

func TestStartupLogsUseSlogTextFormat(t *testing.T) {
	bin := buildKlaxoff(t)
	proc := startKlaxoff(t, bin, httpListenArgs(t, []string{
		"--influent-plugins", "http",
		"--effluent-plugins", "slog",
		"--log-level", "info",
	}), withoutKlaxoffEnv(os.Environ()))
	out := proc.waitForOutput(t, "klaxoff starting")
	if strings.Contains(out, `"msg"`) || strings.HasPrefix(strings.TrimSpace(out), "{") {
		t.Fatalf("startup log looks like JSON, want slog text format: %q", out)
	}
	if !strings.Contains(out, "level=INFO") || !strings.Contains(out, "msg=") {
		t.Fatalf("startup log = %q, want slog text keys", out)
	}
	if !strings.Contains(out, "version=") || !strings.Contains(out, "commit=") || !strings.Contains(out, "build_time=") {
		t.Fatalf("startup log = %q, want version identity fields", out)
	}
	proc.stopWithSignal(t, syscall.SIGTERM)
}

func TestDefaultLogLevelIsError(t *testing.T) {
	bin := buildKlaxoff(t)
	proc := startKlaxoff(t, bin, httpListenArgs(t, []string{
		"--influent-plugins", "http",
		"--effluent-plugins", "slog",
	}), withoutKlaxoffEnv(os.Environ()))
	proc.assertStillRunning(t)
	time.Sleep(150 * time.Millisecond)
	out := proc.output.String()
	if strings.Contains(out, "klaxoff starting") {
		t.Fatalf("default log_level error should hide info startup logs, got %q", out)
	}
	proc.stopWithSignal(t, syscall.SIGTERM)
}

func TestSIGINTCleanShutdown(t *testing.T) {
	bin := buildKlaxoff(t)
	proc := startKlaxoff(t, bin, httpListenArgs(t, []string{"--influent-plugins", "http", "--effluent-plugins", "slog"}), withoutKlaxoffEnv(os.Environ()))
	proc.assertStillRunning(t)
	proc.stopWithSignal(t, syscall.SIGINT)
}

func TestSIGTERMCleanShutdown(t *testing.T) {
	bin := buildKlaxoff(t)
	proc := startKlaxoff(t, bin, httpListenArgs(t, []string{"--influent-plugins", "http", "--effluent-plugins", "slog"}), withoutKlaxoffEnv(os.Environ()))
	proc.assertStillRunning(t)
	proc.stopWithSignal(t, syscall.SIGTERM)
}

func TestStartupCreatesAndMigratesDatabase(t *testing.T) {
	bin := buildKlaxoff(t)
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "klaxoff.db")
	proc := startKlaxoffInDir(t, bin, dir, httpListenArgs(t, []string{
		"--influent-plugins", "http",
		"--effluent-plugins", "slog",
		"--database-path", dbPath,
	}), withoutKlaxoffEnv(os.Environ()))
	proc.assertStillRunning(t)
	if _, err := os.Stat(dbPath); err != nil {
		t.Fatalf("startup did not create database: %v", err)
	}
	proc.stopWithSignal(t, syscall.SIGTERM)
}

func TestEmptyDatabaseSeededFromLaunchSetupValues(t *testing.T) {
	bin := buildKlaxoff(t)
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "klaxoff.db")
	cfgPath := filepath.Join(dir, "klaxoff.yaml")
	if err := os.WriteFile(cfgPath, []byte("setup_timezone: America/Chicago\nsetup_message_log_max_days: 12\nsetup_message_log_max_size: 4096\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	proc := startKlaxoffInDir(t, bin, dir, httpListenArgs(t, []string{
		"--config", cfgPath,
		"--influent-plugins", "http",
		"--effluent-plugins", "slog",
		"--database-path", dbPath,
		"--setup-timezone", "Europe/Paris",
		"--setup-message-log-max-days", "8",
		"--setup-message-log-max-size", "8192",
	}), append(withoutKlaxoffEnv(os.Environ()),
		"KLAXOFF_SETUP_TIMEZONE=Asia/Tokyo",
		"KLAXOFF_SETUP_MESSAGE_LOG_MAX_DAYS=9",
		"KLAXOFF_SETUP_MESSAGE_LOG_MAX_SIZE=2048",
	))
	proc.assertStillRunning(t)
	proc.stopWithSignal(t, syscall.SIGTERM)

	store, err := storage.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	tz, err := store.GetTimezone()
	if err != nil {
		t.Fatal(err)
	}
	if tz != "Europe/Paris" {
		t.Fatalf("seeded timezone = %q, want flag value Europe/Paris", tz)
	}
	got, err := store.GetRetentionSettings()
	if err != nil {
		t.Fatal(err)
	}
	if got.MessageLogMaxDays != 8 || got.MessageLogMaxSize != 8192 {
		t.Fatalf("seeded retention = %#v, want flag values", got)
	}
}

func TestLaterLaunchLeavesStoredSetupUnchanged(t *testing.T) {
	bin := buildKlaxoff(t)
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "klaxoff.db")
	cfgPath := filepath.Join(dir, "klaxoff.yaml")
	if err := os.WriteFile(cfgPath, []byte("setup_timezone: America/Chicago\nsetup_message_log_max_days: 12\nsetup_message_log_max_size: 4096\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	first := startKlaxoffInDir(t, bin, dir, httpListenArgs(t, []string{
		"--config", cfgPath,
		"--influent-plugins", "http",
		"--effluent-plugins", "slog",
		"--database-path", dbPath,
	}), withoutKlaxoffEnv(os.Environ()))
	first.assertStillRunning(t)
	first.stopWithSignal(t, syscall.SIGTERM)

	if err := os.WriteFile(cfgPath, []byte("setup_timezone: Asia/Tokyo\nsetup_message_log_max_days: 3\nsetup_message_log_max_size: 99\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	second := startKlaxoffInDir(t, bin, dir, httpListenArgs(t, []string{
		"--config", cfgPath,
		"--influent-plugins", "http",
		"--effluent-plugins", "slog",
		"--database-path", dbPath,
		"--setup-timezone", "Europe/Paris",
		"--setup-message-log-max-days", "1",
		"--setup-message-log-max-size", "50",
	}), append(withoutKlaxoffEnv(os.Environ()),
		"KLAXOFF_SETUP_TIMEZONE=UTC",
		"KLAXOFF_SETUP_MESSAGE_LOG_MAX_DAYS=2",
		"KLAXOFF_SETUP_MESSAGE_LOG_MAX_SIZE=75",
	))
	second.assertStillRunning(t)
	second.stopWithSignal(t, syscall.SIGTERM)

	store, err := storage.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	tz, err := store.GetTimezone()
	if err != nil {
		t.Fatal(err)
	}
	if tz != "America/Chicago" {
		t.Fatalf("later launch changed timezone to %q, want America/Chicago", tz)
	}
	got, err := store.GetRetentionSettings()
	if err != nil {
		t.Fatal(err)
	}
	if got.MessageLogMaxDays != 12 || got.MessageLogMaxSize != 4096 {
		t.Fatalf("later launch changed retention to %#v", got)
	}
}

func TestStartupFailsWhenSchemaValidationFails(t *testing.T) {
	bin := buildKlaxoff(t)
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "klaxoff.db")

	proc := startKlaxoffInDir(t, bin, dir, httpListenArgs(t, []string{
		"--influent-plugins", "http",
		"--effluent-plugins", "slog",
		"--database-path", dbPath,
	}), withoutKlaxoffEnv(os.Environ()))
	proc.assertStillRunning(t)
	proc.stopWithSignal(t, syscall.SIGTERM)

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE unexpected (id INTEGER)`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(bin, append(httpListenArgs(t, []string{"--influent-plugins", "http", "--effluent-plugins", "slog"}), "--database-path", dbPath)...)
	cmd.Dir = dir
	cmd.Env = withoutKlaxoffEnv(os.Environ())
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected startup to fail, output=%q", out)
	}
	if !strings.Contains(string(out), "schema validation failed") {
		t.Fatalf("output = %q, want schema validation failed", out)
	}
}

func TestFailedValidationDoesNotWaitForSignal(t *testing.T) {
	bin := buildKlaxoff(t)
	cmd := exec.Command(bin)
	cmd.Dir = t.TempDir()
	cmd.Env = withoutKlaxoffEnv(os.Environ())
	done := make(chan error, 1)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected nonzero exit")
		}
		if len(bytes.TrimSpace(out.Bytes())) == 0 {
			t.Fatal("expected an error message")
		}
	case <-time.After(2 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("failed validation waited for a signal instead of exiting")
	}
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

type runningProc struct {
	cmd    *exec.Cmd
	output *syncBuffer
	waited bool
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

func httpListenArgs(t *testing.T, args []string) []string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	apiLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	apiAddr := apiLn.Addr().String()
	if err := apiLn.Close(); err != nil {
		t.Fatal(err)
	}
	out := append([]string{}, args...)
	out = append(out, "--influent-config", `http={"listen":"`+addr+`"}`)
	return append(out, "--api-listen", apiAddr)
}

func startKlaxoff(t *testing.T, bin string, args []string, env []string) *runningProc {
	t.Helper()
	return startKlaxoffInDir(t, bin, t.TempDir(), args, env)
}

func startKlaxoffInDir(t *testing.T, bin, dir string, args []string, env []string) *runningProc {
	t.Helper()
	output := &syncBuffer{}
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.Stdout = output
	cmd.Stderr = output
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	proc := &runningProc{cmd: cmd, output: output}
	t.Cleanup(func() {
		if proc.waited || proc.cmd.Process == nil {
			return
		}
		_ = proc.cmd.Process.Kill()
		_ = proc.cmd.Wait()
		proc.waited = true
	})
	return proc
}

func (p *runningProc) waitForOutput(t *testing.T, needle string) string {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		out := p.output.String()
		if strings.Contains(out, needle) {
			return out
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("did not see %q in output %q", needle, p.output.String())
	return ""
}

func (p *runningProc) assertStillRunning(t *testing.T) {
	t.Helper()
	time.Sleep(200 * time.Millisecond)
	if err := p.cmd.Process.Signal(syscall.Signal(0)); err != nil {
		t.Fatalf("process exited before a shutdown signal: %v", err)
	}
}

func (p *runningProc) stopWithSignal(t *testing.T, sig syscall.Signal) {
	t.Helper()
	if err := p.cmd.Process.Signal(sig); err != nil {
		t.Fatalf("signal %v: %v", sig, err)
	}
	done := make(chan error, 1)
	go func() { done <- p.cmd.Wait() }()
	select {
	case err := <-done:
		p.waited = true
		if err != nil {
			t.Fatalf("shutdown after %v: %v output=%q", sig, err, p.output.String())
		}
	case <-time.After(8 * time.Second):
		_ = p.cmd.Process.Kill()
		t.Fatalf("process did not exit after %v", sig)
	}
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
