package httpio

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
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

// HashAPIKey salts and hashes a plaintext source key.
func HashAPIKey(plaintext string, sources []string) (HTTPKeyEntry, error) {
	return hashAPIKey(plaintext, sources)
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
