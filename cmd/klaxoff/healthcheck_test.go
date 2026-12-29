package main

import (
	"bytes"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
)

func TestHealthDialAddrRewritesWildcardHosts(t *testing.T) {
	cases := []struct {
		listen string
		want   string
	}{
		{listen: "127.0.0.1:8082", want: "127.0.0.1:8082"},
		{listen: "0.0.0.0:8082", want: "127.0.0.1:8082"},
		{listen: ":8082", want: "127.0.0.1:8082"},
		{listen: "[::]:8082", want: "[::1]:8082"},
		{listen: "[::1]:8082", want: "[::1]:8082"},
	}
	for _, tc := range cases {
		got, err := healthDialAddr(tc.listen)
		if err != nil {
			t.Fatalf("healthDialAddr(%q): %v", tc.listen, err)
		}
		if got != tc.want {
			t.Fatalf("healthDialAddr(%q) = %q, want %q", tc.listen, got, tc.want)
		}
	}
}

func TestHealthDialAddrRejectsInvalidListen(t *testing.T) {
	if _, err := healthDialAddr("not-a-listen-address"); err == nil {
		t.Fatal("expected invalid api_listen to fail")
	}
}

func TestHealthcheckSucceedsAgainstCoreHealth(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/core/health" {
			t.Errorf("path = %q, want /core/health", r.URL.Path)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	t.Cleanup(srv.Close)

	var stderr bytes.Buffer
	code := run([]string{"healthcheck", "--api-listen", listenAddr(t, srv)}, func(string) (string, bool) { return "", false }, nil, &stderr)
	if code != 0 {
		t.Fatalf("healthcheck exit %d stderr=%q", code, stderr.String())
	}
}

func TestHealthcheckFailsOnNonOKStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusServiceUnavailable)
	}))
	t.Cleanup(srv.Close)

	var stderr bytes.Buffer
	code := run([]string{"healthcheck", "--api-listen", listenAddr(t, srv)}, func(string) (string, bool) { return "", false }, nil, &stderr)
	if code == 0 {
		t.Fatal("expected non-zero exit on non-OK health status")
	}
	if !strings.Contains(stderr.String(), "status 503") {
		t.Fatalf("stderr = %q, want status 503", stderr.String())
	}
}

func TestHealthcheckFailsWhenAPIUnreachable(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}

	var stderr bytes.Buffer
	code := run([]string{"healthcheck", "--api-listen", addr}, func(string) (string, bool) { return "", false }, nil, &stderr)
	if code == 0 {
		t.Fatal("expected non-zero exit when the admin API is unreachable")
	}
	if !strings.Contains(stderr.String(), "healthcheck GET") {
		t.Fatalf("stderr = %q, want healthcheck GET error", stderr.String())
	}
}

func TestHealthcheckFailsWhenAPIDisabled(t *testing.T) {
	var stderr bytes.Buffer
	code := run([]string{"healthcheck", "--api-listen="}, func(string) (string, bool) { return "", false }, nil, &stderr)
	if code == 0 {
		t.Fatal("expected non-zero exit when the admin API is disabled")
	}
	if !strings.Contains(stderr.String(), "admin API is disabled") {
		t.Fatalf("stderr = %q, want disabled API error", stderr.String())
	}
}

func TestHealthcheckDoesNotRequirePluginLists(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	var stderr bytes.Buffer
	code := run([]string{"healthcheck", "--api-listen", listenAddr(t, srv)}, func(string) (string, bool) { return "", false }, nil, &stderr)
	if code != 0 {
		t.Fatalf("healthcheck without plugin lists exit %d stderr=%q", code, stderr.String())
	}
}

func TestHealthcheckDialsLoopbackForWildcardListen(t *testing.T) {
	ln, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	srv.Listener = ln
	srv.Start()
	t.Cleanup(srv.Close)

	_, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}

	var stderr bytes.Buffer
	code := run([]string{"healthcheck", "--api-listen", "0.0.0.0:" + port}, func(string) (string, bool) { return "", false }, nil, &stderr)
	if code != 0 {
		t.Fatalf("wildcard healthcheck exit %d stderr=%q", code, stderr.String())
	}
}

func TestProcessHealthcheckAgainstRunningServer(t *testing.T) {
	bin := buildKlaxoff(t)
	args := httpListenArgs(t, []string{"--influent-plugins", "http", "--effluent-plugins", "slog"})
	proc := startKlaxoff(t, bin, args, withoutKlaxoffEnv(os.Environ()))
	proc.assertStillRunning(t)

	apiListen := apiListenFromArgs(t, args)
	deadlineReady := false
	for i := 0; i < 50; i++ {
		cmd := exec.Command(bin, "healthcheck", "--api-listen", apiListen)
		cmd.Env = withoutKlaxoffEnv(os.Environ())
		if err := cmd.Run(); err == nil {
			deadlineReady = true
			break
		}
	}
	if !deadlineReady {
		t.Fatal("healthcheck did not succeed against the running server")
	}
	proc.stopWithSignal(t, syscall.SIGTERM)
}

func listenAddr(t *testing.T, srv *httptest.Server) string {
	t.Helper()
	return strings.TrimPrefix(srv.URL, "http://")
}

func apiListenFromArgs(t *testing.T, args []string) string {
	t.Helper()
	for i := 0; i < len(args)-1; i++ {
		if args[i] == "--api-listen" {
			return args[i+1]
		}
	}
	t.Fatal("missing --api-listen in args")
	return ""
}
