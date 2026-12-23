package influent

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nigel-42/klaxoff/internal/storage"
)

func TestGenerateAPIKeyProducesSaltedHash(t *testing.T) {
	plaintext, entry, err := GenerateAPIKey([]string{"https://status.example/hypervisor1"})
	if err != nil {
		t.Fatal(err)
	}
	if plaintext == "" || entry.Salt == "" || entry.Hash == "" {
		t.Fatalf("generated key = %q entry = %#v", plaintext, entry)
	}
	if strings.Contains(entry.Hash, plaintext) || entry.Hash == plaintext {
		t.Fatal("stored hash must not contain the plaintext key")
	}
	if !apiKeyMatches(entry, plaintext) {
		t.Fatal("generated key did not match its salted hash")
	}
	if apiKeyMatches(entry, plaintext+"x") {
		t.Fatal("wrong key matched salted hash")
	}

	_, other, err := GenerateAPIKey([]string{"https://status.example/hypervisor1"})
	if err != nil {
		t.Fatal(err)
	}
	if other.Salt == entry.Salt {
		t.Fatal("expected a random salt per key")
	}
}

func TestValidateHTTPRuntimeConfigRejectsPlaintext(t *testing.T) {
	err := ValidateHTTPRuntimeConfig([]byte(`{"keys":[{"key":"secret","sources":["src"]}]}`))
	if err == nil {
		t.Fatal("expected plaintext runtime config to fail validation")
	}
}

func TestSeedHTTPRuntimeConfigHashesPlaintextAndSkipsExistingRow(t *testing.T) {
	store, err := storage.Open(filepath.Join(t.TempDir(), "klaxoff.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	setup := json.RawMessage(`{"keys":[{"key":"plain-secret","sources":["src-a"]}]}`)
	if err := SeedHTTPRuntimeConfig(store, setup); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetInfluentAdapterConfig("http")
	if err != nil {
		t.Fatal(err)
	}
	if got == nil {
		t.Fatal("expected seeded http adapter config")
	}
	if strings.Contains(got.Settings, "plain-secret") {
		t.Fatalf("sqlite stored plaintext key: %s", got.Settings)
	}
	if err := ValidateHTTPRuntimeConfig([]byte(got.Settings)); err != nil {
		t.Fatal(err)
	}

	cfg, err := parseHTTPRuntimeConfig([]byte(got.Settings))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Keys) != 1 || !apiKeyMatches(cfg.Keys[0], "plain-secret") {
		t.Fatalf("seeded keys = %#v", cfg.Keys)
	}

	if err := SeedHTTPRuntimeConfig(store, json.RawMessage(`{"keys":[{"key":"other","sources":["src-b"]}]}`)); err != nil {
		t.Fatal(err)
	}
	again, err := store.GetInfluentAdapterConfig("http")
	if err != nil {
		t.Fatal(err)
	}
	if again.Settings != got.Settings {
		t.Fatalf("later seed changed stored config from %s to %s", got.Settings, again.Settings)
	}
}

func TestSeedHTTPRuntimeConfigAcceptsPrehashedEntries(t *testing.T) {
	store, err := storage.Open(filepath.Join(t.TempDir(), "klaxoff.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	_, entry, err := GenerateAPIKey([]string{"src"})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(map[string]any{"keys": []HTTPKeyEntry{entry}})
	if err != nil {
		t.Fatal(err)
	}
	if err := SeedHTTPRuntimeConfig(store, raw); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetInfluentAdapterConfig("http")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := parseHTTPRuntimeConfig([]byte(got.Settings))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Keys) != 1 || cfg.Keys[0].Hash != entry.Hash || cfg.Keys[0].Salt != entry.Salt {
		t.Fatalf("prehashed seed = %#v", cfg.Keys)
	}
}
