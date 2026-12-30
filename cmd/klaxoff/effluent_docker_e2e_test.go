package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nigel-42/klaxoff/internal/storage"
)

func TestDockerDiscordAndSMTPDelivery(t *testing.T) {
	if os.Getenv("KLAXOFF_DOCKER_E2E") == "" {
		t.Skip("set KLAXOFF_DOCKER_E2E=1 to run the Docker e2e")
	}
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("docker is not installed")
	}

	discord := newFakeDiscord()
	defer discord.Close()

	mailpit := "klaxoff-mailpit-e2e"
	_ = dockerCmd("rm", "-f", mailpit).Run()
	cmd := dockerCmd("run", "-d", "--name", mailpit, "-p", "18025:1025", "-p", "18026:8025", "axllent/mailpit")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("mailpit: %v %s", err, out)
	}
	t.Cleanup(func() { _ = dockerCmd("rm", "-f", mailpit).Run() })
	waitHTTP(t, "http://127.0.0.1:18026/api/v1/messages")

	dir := t.TempDir()
	dbPath := filepath.Join(dir, "klaxoff.db")
	store, err := storage.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	listen := freeTCPAddr(t)
	apiListen := freeTCPAddr(t)
	seedListen(t, store, "http-ack", listen)
	seedSource(t, store, "http-ack", "src", "source-key")
	seedAckSource(t, store, "http-ack", "web", "http://"+listen)
	seedSMTP(t, store)
	seedDiscordTarget(t, store, "ops", discord.URL+"/api/webhooks/1/token", "42", "role", "critical")
	seedSMTPTarget(t, store, "ops", []string{"will@example.com", "sam@example.com"})
	repeat := 60
	qty, period := 1, 2
	if err := store.AddTopic(storage.TopicConfig{
		Topic: "infra.storage",
		Routes: []storage.RoutingRule{{
			Severity: "critical",
			Levels: []storage.EscalationLevel{{
				Level: 0, AckTimeoutSeconds: 3600, AckSources: []string{"http-ack/web"},
				Targets: []storage.LevelTarget{
					{Adapter: "discord", Target: "ops", RepeatSeconds: &repeat, ResolutionNotice: true, ConsolidationQuantity: &qty, ConsolidationPeriodSeconds: &period},
					{Adapter: "smtp", Target: "ops", RepeatSeconds: &repeat, ResolutionNotice: true, ConsolidationQuantity: &qty, ConsolidationPeriodSeconds: &period},
				},
			}},
		}, {
			Severity: "warning",
			Levels: []storage.EscalationLevel{{
				Level: 0, AckTimeoutSeconds: 3600, AckSources: []string{"http-ack/web"},
				Targets: []storage.LevelTarget{{Adapter: "discord", Target: "ops", RepeatSeconds: &repeat}},
			}},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	_ = store.Close()

	bin := buildKlaxoff(t)
	proc := startKlaxoffInDir(t, bin, dir, []string{"--database-path", dbPath, "--api-listen", apiListen, "--api-token", "admin-token", "--log-level", "error"}, withoutKlaxoffEnv(os.Environ()))
	waitHTTP(t, "http://"+listen+"/healthz")

	auth := func(req *http.Request) { req.Header.Set("Authorization", "Bearer admin-token") }
	targetID := kindTargetID(t, apiListen, "discord", "ops")
	smtpID := kindTargetID(t, apiListen, "smtp", "ops")

	postAction(t, apiListen, fmt.Sprintf("/core/targets/%d/actions/verify_connection", targetID), auth)
	postAction(t, apiListen, "/core/kinds/smtp/actions/verify_connection", auth)
	postAction(t, apiListen, fmt.Sprintf("/core/targets/%d/actions/send_test", targetID), auth)
	postAction(t, apiListen, fmt.Sprintf("/core/targets/%d/actions/send_test", smtpID), auth)
	discord.waitFor(t, "Klaxoff test")
	waitMailpit(t, "Klaxoff test")

	postNotice(t, listen, "e2e-warn", "warn", "warning", "Warn title")
	warn := discord.waitFor(t, "Warn title")
	if strings.Contains(warn, `"roles"`) {
		t.Fatalf("warning mentioned role: %s", warn)
	}

	postNotice(t, listen, "e2e-1", "disk-a", "critical", "First title")
	postNotice(t, listen, "e2e-2", "disk-b", "critical", "Second title")
	postNotice(t, listen, "e2e-3", "disk-c", "critical", "Third title")
	critical := discord.waitFor(t, "First title")
	if !strings.Contains(critical, "42") || !strings.Contains(critical, "/v1/ack/") || !strings.Contains(critical, `"roles":["42"]`) {
		t.Fatalf("critical payload = %s", critical)
	}
	mail := waitMailpit(t, "[CRITICAL] First title")
	if !strings.Contains(mail, "/v1/ack/") {
		t.Fatalf("mail missing ack link: %s", mail)
	}
	time.Sleep(3 * time.Second)
	postNotice(t, listen, "e2e-wake", "disk-wake", "critical", "Wake title")
	discord.waitFor(t, "alerts on")
	waitMailpit(t, "alerts on")

	ack := ackURL(mail)
	resp, err := http.Get(ack)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(body), "Acknowledge") {
		t.Fatalf("ack confirm = %d %s", resp.StatusCode, body)
	}
	post, err := http.Post(ack, "application/x-www-form-urlencoded", strings.NewReader("actor=ops"))
	if err != nil {
		t.Fatal(err)
	}
	post.Body.Close()
	if post.StatusCode != 200 {
		t.Fatalf("ack post = %d", post.StatusCode)
	}

	resolve := map[string]any{"id": "e2e-r", "source": "src", "type": "klaxoff.resolve", "subject": "disk-a", "time": time.Now().UTC().Format(time.RFC3339)}
	if status := postJSON(t, "http://"+listen+"/v1/notices", "source-key", resolve); status != 202 {
		t.Fatalf("resolve status %d", status)
	}
	resolved := discord.waitFor(t, "Resolved: First title")
	if strings.Contains(resolved, "/v1/ack/") || strings.Contains(resolved, `"roles"`) {
		t.Fatalf("resolution payload = %s", resolved)
	}
	waitMailpit(t, "Resolved: First title")
	_ = proc
}

func seedSMTP(t *testing.T, store storage.Storage) {
	t.Helper()
	settings, _ := json.Marshal(map[string]any{"host": "127.0.0.1", "port": 18025, "security": "none", "from_address": "klaxoff@example.com"})
	if err := store.SaveKindSettings(storage.KindSettings{Kind: "smtp", SettingsVersion: 1, Settings: string(settings), Secrets: "{}"}); err != nil {
		t.Fatal(err)
	}
}

func seedDiscordTarget(t *testing.T, store storage.Storage, name, webhook, mention, mentionType, min string) {
	t.Helper()
	if _, err := store.EnsureKindRow(storage.RowTableTargets, "discord", name); err != nil {
		t.Fatal(err)
	}
	row, err := store.GetKindRowByName(storage.RowTableTargets, "discord", name)
	if err != nil || row == nil {
		t.Fatal(err)
	}
	settings, _ := json.Marshal(map[string]any{"mention": mention, "mention_type": mentionType, "mention_min_severity": min, "actor": "ops"})
	secrets, _ := json.Marshal(map[string]any{"webhook_url": webhook})
	row.Settings = string(settings)
	row.Secrets = string(secrets)
	row.Enabled = true
	if err := store.SaveKindRow(storage.RowTableTargets, *row); err != nil {
		t.Fatal(err)
	}
}

func seedSMTPTarget(t *testing.T, store storage.Storage, name string, to []string) {
	t.Helper()
	if _, err := store.EnsureKindRow(storage.RowTableTargets, "smtp", name); err != nil {
		t.Fatal(err)
	}
	row, err := store.GetKindRowByName(storage.RowTableTargets, "smtp", name)
	if err != nil || row == nil {
		t.Fatal(err)
	}
	settings, _ := json.Marshal(map[string]any{"to": to, "actor": "ops"})
	row.Settings = string(settings)
	row.Enabled = true
	if err := store.SaveKindRow(storage.RowTableTargets, *row); err != nil {
		t.Fatal(err)
	}
}

func kindTargetID(t *testing.T, apiListen, kindName, name string) int64 {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, "http://"+apiListen+"/core/targets?kind="+kindName, nil)
	req.Header.Set("Authorization", "Bearer admin-token")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var rows []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rows); err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.Name == name {
			return row.ID
		}
	}
	t.Fatalf("target %s/%s not found", kindName, name)
	return 0
}

func postAction(t *testing.T, apiListen, path string, auth func(*http.Request)) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, "http://"+apiListen+path, strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	auth(req)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"ok":true`) {
		t.Fatalf("%s = %d %s", path, resp.StatusCode, body)
	}
}

func postNotice(t *testing.T, listen, id, subject, severity, title string) {
	t.Helper()
	notice := e2eNotice(id, "src", subject, "infra.storage", severity, title, "body")
	if status := postJSON(t, "http://"+listen+"/v1/notices", "source-key", notice); status != 202 {
		t.Fatalf("notify %s status %d", id, status)
	}
}

func dockerCmd(args ...string) *exec.Cmd {
	if err := exec.Command("docker", "info").Run(); err == nil {
		return exec.Command("docker", args...)
	}
	return exec.Command("sudo", append([]string{"docker"}, args...)...)
}

func waitHTTP(t *testing.T, url string) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := http.Get(url)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode < 500 {
				return
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", url)
}

func waitMailpit(t *testing.T, needle string) string {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := http.Get("http://127.0.0.1:18026/api/v1/messages")
		if err == nil {
			var payload struct {
				Messages []struct {
					ID string `json:"ID"`
				} `json:"messages"`
			}
			_ = json.NewDecoder(resp.Body).Decode(&payload)
			resp.Body.Close()
			for _, msg := range payload.Messages {
				detail, err := http.Get("http://127.0.0.1:18026/api/v1/message/" + msg.ID)
				if err != nil {
					continue
				}
				body, _ := io.ReadAll(detail.Body)
				detail.Body.Close()
				if strings.Contains(string(body), needle) {
					return string(body)
				}
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("mailpit missing %q", needle)
	return ""
}

func ackURL(mail string) string {
	start := strings.Index(mail, "http://")
	if start < 0 {
		return ""
	}
	rest := mail[start:]
	end := strings.IndexAny(rest, "\" <")
	if end < 0 {
		return rest
	}
	return rest[:end]
}

type fakeDiscord struct {
	*httptest.Server
	mu   sync.Mutex
	body []string
}

func newFakeDiscord() *fakeDiscord {
	f := &fakeDiscord{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			w.WriteHeader(http.StatusOK)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.body = append(f.body, string(raw))
		f.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	return f
}

func (f *fakeDiscord) waitFor(t *testing.T, needle string) string {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		f.mu.Lock()
		for _, body := range f.body {
			if strings.Contains(body, needle) {
				f.mu.Unlock()
				return body
			}
		}
		f.mu.Unlock()
		time.Sleep(100 * time.Millisecond)
	}
	f.mu.Lock()
	bodies := append([]string{}, f.body...)
	f.mu.Unlock()
	t.Fatalf("discord missing %q in %v", needle, bodies)
	return ""
}
