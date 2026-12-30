package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/nigel-42/klaxoff/internal/config"
	"github.com/nigel-42/klaxoff/internal/configsvc"
	"github.com/nigel-42/klaxoff/internal/storage"
)

func TestDiscordExampleLoadsAndValidates(t *testing.T) {
	t.Setenv("KLAXOFF_HTTP_ACK_KEY", "example-api-key")
	t.Setenv("KLAXOFF_DISCORD_WEBHOOK", "https://discord.com/api/webhooks/000/example")
	path := filepath.Join("..", "..", "docs", "examples", "discord.yaml")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("discord example: %v", err)
	}
	cfg, _, err := config.Load([]string{"--config", path}, os.LookupEnv)
	if err != nil {
		t.Fatal(err)
	}
	store, err := storage.Open(filepath.Join(t.TempDir(), "klaxoff.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	svc, err := configsvc.New(store, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := seedFromConfig(cfg, store, svc, os.LookupEnv); err != nil {
		t.Fatal(err)
	}
	row, err := store.GetKindRowByName(storage.RowTableTargets, "discord", "ops")
	if err != nil {
		t.Fatalf("discord target: %v", err)
	}
	if row == nil {
		t.Fatal("discord target ops was not seeded")
	}
}

func TestDiscordReferenceLinksResolve(t *testing.T) {
	assertDocLinks(t, filepath.Join("..", "..", "docs", "reference", "discord.md"))
}

func TestSMTPExampleLoadsAndValidates(t *testing.T) {
	t.Setenv("KLAXOFF_HTTP_ACK_KEY", "example-api-key")
	t.Setenv("KLAXOFF_SMTP_PASSWORD", "example-smtp-password")
	path := filepath.Join("..", "..", "docs", "examples", "smtp.yaml")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("smtp example: %v", err)
	}
	cfg, _, err := config.Load([]string{"--config", path}, os.LookupEnv)
	if err != nil {
		t.Fatal(err)
	}
	store, err := storage.Open(filepath.Join(t.TempDir(), "klaxoff.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	svc, err := configsvc.New(store, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := seedFromConfig(cfg, store, svc, os.LookupEnv); err != nil {
		t.Fatal(err)
	}
	row, err := store.GetKindRowByName(storage.RowTableTargets, "smtp", "ops")
	if err != nil {
		t.Fatalf("smtp target: %v", err)
	}
	if row == nil {
		t.Fatal("smtp target ops was not seeded")
	}
}

func TestSMTPReferenceLinksResolve(t *testing.T) {
	assertDocLinks(t, filepath.Join("..", "..", "docs", "reference", "smtp.md"))
}

func assertDocLinks(t *testing.T, path string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`\[[^\]]+\]\(([^)]+)\)`)
	for _, match := range re.FindAllStringSubmatch(string(data), -1) {
		link := match[1]
		if strings.HasPrefix(link, "http://") || strings.HasPrefix(link, "https://") || strings.HasPrefix(link, "#") {
			continue
		}
		target := filepath.Join(filepath.Dir(path), link)
		if _, err := os.Stat(target); err != nil {
			t.Errorf("missing link %s from %s", link, path)
		}
	}
}
