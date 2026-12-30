package storage

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"fmt"
	"strconv"
	"time"
)

const (
	actionTokenBytes     = 32
	actionTokenSaltBytes = 16
)

// MintActionToken stores a salted hash of a new random token and returns the plaintext.
func (s *Store) MintActionToken(token ActionToken) (string, error) {
	if token.CaseID == 0 || token.Adapter == "" || token.Target == "" {
		return "", fmt.Errorf("mint action token: case, adapter, and target are required")
	}
	if token.ActionKind != ActionKindAck && token.ActionKind != ActionKindResolve {
		return "", fmt.Errorf("mint action token: action kind must be %s or %s", ActionKindAck, ActionKindResolve)
	}
	if token.CreatedAt.IsZero() {
		token.CreatedAt = time.Now().UTC()
	}

	secret := make([]byte, actionTokenBytes)
	if _, err := rand.Read(secret); err != nil {
		return "", fmt.Errorf("mint action token: %w", err)
	}
	plaintext := hex.EncodeToString(secret)
	salt := make([]byte, actionTokenSaltBytes)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("mint action token: %w", err)
	}
	token.Salt = hex.EncodeToString(salt)
	token.TokenHash = hashActionToken(salt, plaintext)

	retention, err := s.GetActionTokenRetention()
	if err != nil {
		return "", fmt.Errorf("mint action token: %w", err)
	}

	tx, err := s.db.Begin()
	if err != nil {
		return "", fmt.Errorf("mint action token: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := pruneActionTokensTx(tx, token.CreatedAt, retention); err != nil {
		return "", fmt.Errorf("mint action token: %w", err)
	}
	if _, err := tx.Exec(`
		INSERT INTO action_tokens (token_hash, salt, case_id, adapter, target, action_kind, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`, token.TokenHash, token.Salt, token.CaseID, token.Adapter, token.Target, token.ActionKind, formatTime(token.CreatedAt)); err != nil {
		return "", fmt.Errorf("mint action token: %w", err)
	}
	if err := trimActionTokensTx(tx, token, retention); err != nil {
		return "", fmt.Errorf("mint action token: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return "", fmt.Errorf("mint action token: %w", err)
	}
	return plaintext, nil
}

// LookupActionToken finds a stored token by plaintext. Expired TTL tokens are rejected.
func (s *Store) LookupActionToken(plaintext string, now time.Time) (*ActionToken, error) {
	if plaintext == "" {
		return nil, nil
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	retention, err := s.GetActionTokenRetention()
	if err != nil {
		return nil, fmt.Errorf("lookup action token: %w", err)
	}

	rows, err := s.db.Query(`
		SELECT token_hash, salt, case_id, adapter, target, action_kind, created_at
		FROM action_tokens
	`)
	if err != nil {
		return nil, fmt.Errorf("lookup action token: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		token, err := scanActionToken(rows)
		if err != nil {
			return nil, fmt.Errorf("lookup action token: %w", err)
		}
		if !actionTokenMatches(*token, plaintext) {
			continue
		}
		if retention.TTL > 0 && !now.Before(token.CreatedAt.Add(retention.TTL)) {
			return nil, nil
		}
		return token, nil
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("lookup action token: %w", err)
	}
	return nil, nil
}

// ListActionTokens returns stored action tokens.
func (s *Store) ListActionTokens() ([]ActionToken, error) {
	rows, err := s.db.Query(`
		SELECT token_hash, salt, case_id, adapter, target, action_kind, created_at
		FROM action_tokens
		ORDER BY created_at, token_hash
	`)
	if err != nil {
		return nil, fmt.Errorf("list action tokens: %w", err)
	}
	defer rows.Close()

	var out []ActionToken
	for rows.Next() {
		token, err := scanActionToken(rows)
		if err != nil {
			return nil, fmt.Errorf("list action tokens: %w", err)
		}
		out = append(out, *token)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list action tokens: %w", err)
	}
	if out == nil {
		out = []ActionToken{}
	}
	return out, nil
}

// DeleteActionTokensForCase removes every token for a case.
func (s *Store) DeleteActionTokensForCase(caseID int64) error {
	if _, err := s.db.Exec(`DELETE FROM action_tokens WHERE case_id = ?`, caseID); err != nil {
		return fmt.Errorf("delete action tokens for case: %w", err)
	}
	return nil
}

// DeleteActionTokensForTarget removes every token for one effluent target.
// DeleteAllActionTokens removes every stored action token.
func (s *Store) DeleteAllActionTokens() error {
	if _, err := s.db.Exec(`DELETE FROM action_tokens`); err != nil {
		return fmt.Errorf("delete action tokens: %w", err)
	}
	return nil
}

func (s *Store) DeleteActionTokensForTarget(adapter, target string) error {
	if _, err := s.db.Exec(`DELETE FROM action_tokens WHERE adapter = ? AND target = ?`, adapter, target); err != nil {
		return fmt.Errorf("delete action tokens for target: %w", err)
	}
	return nil
}

// PruneExpiredActionTokens deletes tokens older than the configured TTL.
func (s *Store) PruneExpiredActionTokens(now time.Time) error {
	retention, err := s.GetActionTokenRetention()
	if err != nil {
		return fmt.Errorf("prune action tokens: %w", err)
	}
	if retention.TTL <= 0 {
		return nil
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	cutoff := now.Add(-retention.TTL)
	if _, err := s.db.Exec(`DELETE FROM action_tokens WHERE created_at <= ?`, formatTime(cutoff)); err != nil {
		return fmt.Errorf("prune action tokens: %w", err)
	}
	return nil
}

// GetActionTokenRetention reads mutually exclusive token retention settings.
func (s *Store) GetActionTokenRetention() (ActionTokenRetention, error) {
	ttl, ttlOK, err := s.setting(settingActionTokenTTL)
	if err != nil {
		return ActionTokenRetention{}, err
	}
	max, maxOK, err := s.setting(settingActionTokenMaxPerTarget)
	if err != nil {
		return ActionTokenRetention{}, err
	}
	if ttlOK && maxOK {
		return ActionTokenRetention{}, fmt.Errorf("get action token retention: count and TTL modes cannot both be set")
	}
	if ttlOK {
		d, err := time.ParseDuration(ttl)
		if err != nil {
			seconds, secErr := strconv.Atoi(ttl)
			if secErr != nil {
				return ActionTokenRetention{}, fmt.Errorf("get action token retention: %w", err)
			}
			d = time.Duration(seconds) * time.Second
		}
		if d <= 0 {
			return ActionTokenRetention{}, fmt.Errorf("get action token retention: ttl must be positive")
		}
		return ActionTokenRetention{TTL: d}, nil
	}
	settings := ActionTokenRetention{MaxPerTarget: DefaultActionTokenMaxPerTarget}
	if maxOK {
		n, err := strconv.Atoi(max)
		if err != nil {
			return ActionTokenRetention{}, fmt.Errorf("get action token retention: %w", err)
		}
		if n <= 0 {
			return ActionTokenRetention{}, fmt.Errorf("get action token retention: max per target must be positive")
		}
		settings.MaxPerTarget = n
	}
	return settings, nil
}

// SaveActionTokenRetention stores either count or TTL retention, never both.
func (s *Store) SaveActionTokenRetention(settings ActionTokenRetention) error {
	if settings.TTL > 0 && settings.MaxPerTarget > 0 {
		return fmt.Errorf("save action token retention: count and TTL modes are mutually exclusive")
	}
	if settings.TTL > 0 {
		if err := s.deleteSetting(settingActionTokenMaxPerTarget); err != nil {
			return err
		}
		return s.saveSetting(settingActionTokenTTL, settings.TTL.String())
	}
	max := settings.MaxPerTarget
	if max <= 0 {
		max = DefaultActionTokenMaxPerTarget
	}
	if err := s.deleteSetting(settingActionTokenTTL); err != nil {
		return err
	}
	return s.saveSetting(settingActionTokenMaxPerTarget, strconv.Itoa(max))
}

func pruneActionTokensTx(tx *sql.Tx, now time.Time, retention ActionTokenRetention) error {
	if retention.TTL <= 0 {
		return nil
	}
	cutoff := now.Add(-retention.TTL)
	_, err := tx.Exec(`DELETE FROM action_tokens WHERE created_at <= ?`, formatTime(cutoff))
	return err
}

func trimActionTokensTx(tx *sql.Tx, token ActionToken, retention ActionTokenRetention) error {
	if retention.TTL > 0 {
		return nil
	}
	max := retention.MaxPerTarget
	if max <= 0 {
		max = DefaultActionTokenMaxPerTarget
	}
	_, err := tx.Exec(`
		DELETE FROM action_tokens
		WHERE token_hash IN (
			SELECT token_hash FROM action_tokens
			WHERE case_id = ? AND adapter = ? AND target = ? AND action_kind = ?
			ORDER BY created_at DESC, token_hash DESC
			LIMIT -1 OFFSET ?
		)
	`, token.CaseID, token.Adapter, token.Target, token.ActionKind, max)
	return err
}

func scanActionToken(row caseScanner) (*ActionToken, error) {
	var token ActionToken
	var created string
	if err := row.Scan(&token.TokenHash, &token.Salt, &token.CaseID, &token.Adapter, &token.Target, &token.ActionKind, &created); err != nil {
		return nil, err
	}
	t, err := parseTime(created)
	if err != nil {
		return nil, err
	}
	token.CreatedAt = t
	return &token, nil
}

func hashActionToken(salt []byte, plaintext string) string {
	sum := sha256.Sum256(append(append([]byte{}, salt...), []byte(plaintext)...))
	return hex.EncodeToString(sum[:])
}

func actionTokenMatches(token ActionToken, plaintext string) bool {
	salt, err := hex.DecodeString(token.Salt)
	if err != nil {
		return false
	}
	want, err := hex.DecodeString(token.TokenHash)
	if err != nil {
		return false
	}
	got, err := hex.DecodeString(hashActionToken(salt, plaintext))
	if err != nil {
		return false
	}
	if len(want) != len(got) {
		return false
	}
	return subtle.ConstantTimeCompare(want, got) == 1
}
