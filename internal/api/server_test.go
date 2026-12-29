package api

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/nigel-42/klaxoff/internal/config"
	"github.com/nigel-42/klaxoff/internal/core"
	"github.com/nigel-42/klaxoff/internal/storage"
)

func TestTokenEqualConstantTime(t *testing.T) {
	if !tokenEqual("secret", "secret") {
		t.Fatal("matching tokens should compare equal")
	}
	if tokenEqual("secret", "other") {
		t.Fatal("different tokens should not compare equal")
	}
	if tokenEqual("short", "much-longer-token") {
		t.Fatal("unequal lengths should not compare equal")
	}
}

func TestHealthUnauthenticatedAndBadTokenRejected(t *testing.T) {
	store, handler := openAPIStore(t)
	cfg := config.Defaults()
	cfg.APIListen = freeAddr(t)
	cfg.APIToken = "secret-token"
	server := New(Options{Config: cfg, Handler: handler, Store: store})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- server.Start(ctx) }()
	waitListen(t, server)

	resp, err := http.Get("http://" + server.Addr() + "/core/health")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("health status = %d", resp.StatusCode)
	}
	var body healthResponse
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body.Status != "ok" {
		t.Fatalf("health = %#v", body)
	}

	req, _ := http.NewRequest(http.MethodGet, "http://"+server.Addr()+"/core/settings", nil)
	denied, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	denied.Body.Close()
	if denied.StatusCode != http.StatusUnauthorized {
		t.Fatalf("missing token status = %d, want 401", denied.StatusCode)
	}

	req.Header.Set("Authorization", "Bearer wrong")
	bad, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	bad.Body.Close()
	if bad.StatusCode != http.StatusUnauthorized {
		t.Fatalf("bad token status = %d, want 401", bad.StatusCode)
	}

	req.Header.Set("Authorization", "Bearer secret-token")
	okResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	okResp.Body.Close()
	if okResp.StatusCode == http.StatusUnauthorized {
		t.Fatal("valid token was rejected")
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("shutdown: %v", err)
		}
	case <-time.After(6 * time.Second):
		t.Fatal("API server did not shut down")
	}
}

func TestVersionRequiresTokenWhenConfigured(t *testing.T) {
	store, handler := openAPIStore(t)
	cfg := config.Defaults()
	cfg.APIListen = freeAddr(t)
	cfg.APIToken = "secret-token"
	server := New(Options{Config: cfg, Handler: handler, Store: store})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- server.Start(ctx) }()
	waitListen(t, server)
	defer func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("shutdown: %v", err)
			}
		case <-time.After(6 * time.Second):
			t.Error("API server did not shut down")
		}
	}()

	denied, err := http.Get("http://" + server.Addr() + "/core/version")
	if err != nil {
		t.Fatal(err)
	}
	denied.Body.Close()
	if denied.StatusCode != http.StatusUnauthorized {
		t.Fatalf("version without token = %d, want 401", denied.StatusCode)
	}

	req, _ := http.NewRequest(http.MethodGet, "http://"+server.Addr()+"/core/version", nil)
	req.Header.Set("Authorization", "Bearer secret-token")
	okResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer okResp.Body.Close()
	if okResp.StatusCode != http.StatusOK {
		t.Fatalf("version with token = %d", okResp.StatusCode)
	}
	var body map[string]string
	if err := json.NewDecoder(okResp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"version", "commit", "build_time"} {
		if body[key] == "" {
			t.Fatalf("version body missing %s: %#v", key, body)
		}
	}
}

func TestVersionWithoutTokenWhenAuthDisabled(t *testing.T) {
	store, handler := openAPIStore(t)
	cfg := config.Defaults()
	cfg.APIListen = freeAddr(t)
	server := New(Options{Config: cfg, Handler: handler, Store: store})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- server.Start(ctx) }()
	waitListen(t, server)
	defer func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("shutdown: %v", err)
			}
		case <-time.After(6 * time.Second):
			t.Error("API server did not shut down")
		}
	}()

	resp, err := http.Get("http://" + server.Addr() + "/core/version")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("version without auth = %d", resp.StatusCode)
	}
}

func TestEmptyListenDisablesAPI(t *testing.T) {
	cfg := config.Defaults()
	cfg.APIListen = ""
	server := New(Options{Config: cfg})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- server.Start(ctx) }()
	time.Sleep(50 * time.Millisecond)
	server.mu.Lock()
	bound := server.listener != nil
	server.mu.Unlock()
	if bound {
		t.Fatal("empty api_listen should not bind")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("disabled API did not return after cancel")
	}
}

func TestDefaultBindAddress(t *testing.T) {
	cfg := config.Defaults()
	if cfg.APIListen != "127.0.0.1:8082" {
		t.Fatalf("default listen = %q", cfg.APIListen)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	store, handler := openAPIStore(t)
	cfg.APIListen = addr
	server := New(Options{Config: cfg, Handler: handler, Store: store})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- server.Start(ctx) }()
	waitListen(t, server)
	resp, err := http.Get("http://" + addr + "/core/health")
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("health status = %d", resp.StatusCode)
	}
	cancel()
	<-done
}

func openAPIStore(t *testing.T) (*storage.Store, *core.Handler) {
	t.Helper()
	store, err := storage.Open(filepath.Join(t.TempDir(), "klaxoff.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store, &core.Handler{Store: store}
}

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

func waitListen(t *testing.T, server *Server) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		server.mu.Lock()
		bound := server.listener != nil
		server.mu.Unlock()
		if bound {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("API server did not bind")
}
