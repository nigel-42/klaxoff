package influent

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/nigel-42/klaxoff/internal/storage"
)

const (
	httpAdapterName     = "http"
	httpConfigVersion   = 1
	apiKeyBytes         = 32
	apiKeySaltBytes     = 16
	httpAdapterEmptyRow = `{"keys":[]}`
)

// HTTPRuntimeConfig is the versioned HTTP adapter blob stored in
// influent_adapter_config. Keys are individually salted SHA-256 hashes.
type HTTPRuntimeConfig struct {
	Keys []HTTPKeyEntry `json:"keys"`
}

// HTTPKeyEntry is one source-bound API key stored as a salted hash.
type HTTPKeyEntry struct {
	ID      string   `json:"id"`
	Salt    string   `json:"salt"`
	Hash    string   `json:"hash"`
	Sources []string `json:"sources"`
}

type httpSetupConfig struct {
	Keys []httpSetupKey `json:"keys"`
}

type httpSetupKey struct {
	ID      string   `json:"id"`
	Key     string   `json:"key"`
	Salt    string   `json:"salt"`
	Hash    string   `json:"hash"`
	Sources []string `json:"sources"`
}

// ValidateHTTPRuntimeConfig checks a stored HTTP adapter blob.
func ValidateHTTPRuntimeConfig(raw json.RawMessage) error {
	_, err := parseHTTPRuntimeConfig(raw)
	return err
}

func parseHTTPRuntimeConfig(raw json.RawMessage) (HTTPRuntimeConfig, error) {
	if len(raw) == 0 {
		return HTTPRuntimeConfig{Keys: []HTTPKeyEntry{}}, nil
	}
	var cfg HTTPRuntimeConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return HTTPRuntimeConfig{}, fmt.Errorf("http runtime config: %w", err)
	}
	if cfg.Keys == nil {
		cfg.Keys = []HTTPKeyEntry{}
	}
	if err := ensureKeyIDs(cfg.Keys); err != nil {
		return HTTPRuntimeConfig{}, err
	}
	for i, key := range cfg.Keys {
		if err := validateHashedKey(key); err != nil {
			return HTTPRuntimeConfig{}, fmt.Errorf("http runtime config key %d: %w", i, err)
		}
	}
	return cfg, nil
}

func generateKeyID() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate key id: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

func ensureKeyIDs(keys []HTTPKeyEntry) error {
	seen := map[string]struct{}{}
	for i := range keys {
		id := strings.TrimSpace(keys[i].ID)
		if id == "" {
			generated, err := generateKeyID()
			if err != nil {
				return err
			}
			id = generated
			keys[i].ID = id
		}
		if _, dup := seen[id]; dup {
			return fmt.Errorf("http runtime config: duplicate key id %q", id)
		}
		seen[id] = struct{}{}
		keys[i].ID = id
	}
	return nil
}

func validateHashedKey(key HTTPKeyEntry) error {
	if strings.TrimSpace(key.ID) == "" {
		return fmt.Errorf("id is required")
	}
	if strings.TrimSpace(key.Salt) == "" || strings.TrimSpace(key.Hash) == "" {
		return fmt.Errorf("salt and hash are required")
	}
	if _, err := hex.DecodeString(key.Salt); err != nil {
		return fmt.Errorf("salt must be hex")
	}
	if _, err := hex.DecodeString(key.Hash); err != nil {
		return fmt.Errorf("hash must be hex")
	}
	if len(key.Sources) == 0 {
		return fmt.Errorf("at least one source is required")
	}
	for _, source := range key.Sources {
		if strings.TrimSpace(source) == "" {
			return fmt.Errorf("source is required")
		}
	}
	return nil
}

// GenerateAPIKey returns a high-entropy API key and its salted hash entry.
func GenerateAPIKey(sources []string) (string, HTTPKeyEntry, error) {
	if len(sources) == 0 {
		return "", HTTPKeyEntry{}, fmt.Errorf("at least one source is required")
	}
	for _, source := range sources {
		if strings.TrimSpace(source) == "" {
			return "", HTTPKeyEntry{}, fmt.Errorf("source is required")
		}
	}

	secret := make([]byte, apiKeyBytes)
	if _, err := rand.Read(secret); err != nil {
		return "", HTTPKeyEntry{}, fmt.Errorf("generate api key: %w", err)
	}
	plaintext := hex.EncodeToString(secret)
	entry, err := hashAPIKey(plaintext, sources)
	if err != nil {
		return "", HTTPKeyEntry{}, err
	}
	return plaintext, entry, nil
}

func hashAPIKey(plaintext string, sources []string) (HTTPKeyEntry, error) {
	salt := make([]byte, apiKeySaltBytes)
	if _, err := rand.Read(salt); err != nil {
		return HTTPKeyEntry{}, fmt.Errorf("generate api key salt: %w", err)
	}
	id, err := generateKeyID()
	if err != nil {
		return HTTPKeyEntry{}, err
	}
	return HTTPKeyEntry{
		ID:      id,
		Salt:    hex.EncodeToString(salt),
		Hash:    hashWithSalt(salt, plaintext),
		Sources: append([]string(nil), sources...),
	}, nil
}

func hashWithSalt(salt []byte, plaintext string) string {
	sum := sha256.Sum256(append(append([]byte{}, salt...), []byte(plaintext)...))
	return hex.EncodeToString(sum[:])
}

func apiKeyMatches(entry HTTPKeyEntry, plaintext string) bool {
	salt, err := hex.DecodeString(entry.Salt)
	if err != nil {
		return false
	}
	want, err := hex.DecodeString(entry.Hash)
	if err != nil {
		return false
	}
	got, err := hex.DecodeString(hashWithSalt(salt, plaintext))
	if err != nil {
		return false
	}
	if len(want) != len(got) {
		return false
	}
	return subtle.ConstantTimeCompare(want, got) == 1
}

func sourceAllowed(entry HTTPKeyEntry, source string) bool {
	for _, allowed := range entry.Sources {
		if allowed == source {
			return true
		}
	}
	return false
}

// SeedHTTPRuntimeConfig writes hashed HTTP keys only when the SQLite row is
// empty. Plaintext setup keys are salted and hashed before they are stored.
func SeedHTTPRuntimeConfig(store storage.Storage, setup json.RawMessage) error {
	if store == nil {
		return fmt.Errorf("seed http runtime config: store is required")
	}
	existing, err := store.GetInfluentAdapterConfig(httpAdapterName)
	if err != nil {
		return fmt.Errorf("seed http runtime config: %w", err)
	}
	if existing != nil {
		return nil
	}

	cfg, err := runtimeConfigFromSetup(setup)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("seed http runtime config: %w", err)
	}
	if err := ValidateHTTPRuntimeConfig(raw); err != nil {
		return err
	}
	if err := store.SaveInfluentAdapterConfig(storage.AdapterConfig{
		Name:        httpAdapterName,
		Settings:    string(raw),
		BlobVersion: httpConfigVersion,
	}); err != nil {
		return fmt.Errorf("seed http runtime config: %w", err)
	}
	return nil
}

func runtimeConfigFromSetup(setup json.RawMessage) (HTTPRuntimeConfig, error) {
	if len(setup) == 0 {
		return HTTPRuntimeConfig{Keys: []HTTPKeyEntry{}}, nil
	}
	var parsed httpSetupConfig
	if err := json.Unmarshal(setup, &parsed); err != nil {
		return HTTPRuntimeConfig{}, fmt.Errorf("http setup: %w", err)
	}
	out := HTTPRuntimeConfig{Keys: make([]HTTPKeyEntry, 0, len(parsed.Keys))}
	for i, key := range parsed.Keys {
		entry, err := setupKeyToEntry(key)
		if err != nil {
			return HTTPRuntimeConfig{}, fmt.Errorf("http setup key %d: %w", i, err)
		}
		out.Keys = append(out.Keys, entry)
	}
	return out, nil
}

func setupKeyToEntry(key httpSetupKey) (HTTPKeyEntry, error) {
	if len(key.Sources) == 0 {
		return HTTPKeyEntry{}, fmt.Errorf("at least one source is required")
	}
	plaintext := strings.TrimSpace(key.Key)
	hasHash := strings.TrimSpace(key.Salt) != "" || strings.TrimSpace(key.Hash) != ""
	if plaintext != "" && hasHash {
		return HTTPKeyEntry{}, fmt.Errorf("provide either a plaintext key or a salted hash, not both")
	}
	if plaintext != "" {
		return hashAPIKey(plaintext, key.Sources)
	}
	id := strings.TrimSpace(key.ID)
	if id == "" {
		generated, err := generateKeyID()
		if err != nil {
			return HTTPKeyEntry{}, err
		}
		id = generated
	}
	entry := HTTPKeyEntry{ID: id, Salt: key.Salt, Hash: key.Hash, Sources: append([]string(nil), key.Sources...)}
	if err := validateHashedKey(entry); err != nil {
		return HTTPKeyEntry{}, err
	}
	return entry, nil
}

func loadHTTPRuntimeConfig(store storage.Storage) (HTTPRuntimeConfig, error) {
	if store == nil {
		return HTTPRuntimeConfig{}, fmt.Errorf("http runtime config: store is required")
	}
	existing, err := store.GetInfluentAdapterConfig(httpAdapterName)
	if err != nil {
		return HTTPRuntimeConfig{}, err
	}
	if existing == nil {
		return parseHTTPRuntimeConfig(json.RawMessage(httpAdapterEmptyRow))
	}
	cfg, err := parseHTTPRuntimeConfig(json.RawMessage(existing.Settings))
	if err != nil {
		return HTTPRuntimeConfig{}, err
	}
	if err := persistHTTPRuntimeConfig(store, httpAdapterName, existing.Settings, cfg); err != nil {
		return HTTPRuntimeConfig{}, err
	}
	return cfg, nil
}

func persistHTTPRuntimeConfig(store storage.Storage, name, previous string, cfg any) error {
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	if string(raw) == previous {
		return nil
	}
	version := httpConfigVersion
	if name == httpAckAdapterName {
		version = httpAckConfigVersion
	}
	return store.SaveInfluentAdapterConfig(storage.AdapterConfig{
		Name:        name,
		Settings:    string(raw),
		BlobVersion: version,
	})
}
