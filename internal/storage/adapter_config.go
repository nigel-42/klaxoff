package storage

import (
	"database/sql"
	"fmt"
	"strconv"
)

func (s *Store) GetInfluentAdapterConfig(name string) (*AdapterConfig, error) {
	return s.legacyKindBlob(name)
}
func (s *Store) SaveInfluentAdapterConfig(cfg AdapterConfig) error { return s.saveLegacyKindBlob(cfg) }
func (s *Store) ListInfluentAdapterConfig() ([]AdapterConfig, error) {
	return s.listLegacyKindBlobs()
}
func (s *Store) GetEffluentAdapterConfig(name string) (*AdapterConfig, error) {
	return s.legacyKindBlob(name)
}
func (s *Store) SaveEffluentAdapterConfig(cfg AdapterConfig) error { return s.saveLegacyKindBlob(cfg) }
func (s *Store) ListEffluentAdapterConfig() ([]AdapterConfig, error) {
	return s.listLegacyKindBlobs()
}

func (s *Store) legacyKindBlob(name string) (*AdapterConfig, error) {
	got, err := s.GetKindSettings(name)
	if err != nil || got == nil {
		return nil, err
	}
	return &AdapterConfig{Name: name, Settings: got.Settings, BlobVersion: got.SettingsVersion}, nil
}

func (s *Store) saveLegacyKindBlob(cfg AdapterConfig) error {
	return s.SaveKindSettings(KindSettings{Kind: cfg.Name, SettingsVersion: cfg.BlobVersion, Settings: cfg.Settings, Secrets: "{}"})
}

func (s *Store) listLegacyKindBlobs() ([]AdapterConfig, error) {
	items, err := s.ListKindSettings()
	if err != nil {
		return nil, err
	}
	out := make([]AdapterConfig, 0, len(items))
	for _, item := range items {
		out = append(out, AdapterConfig{Name: item.Kind, Settings: item.Settings, BlobVersion: item.SettingsVersion})
	}
	return out, nil
}

func (s *Store) GetTimezone() (string, error) {
	value, ok, err := s.setting(settingTimezone)
	if err != nil {
		return "", err
	}
	if !ok || value == "" {
		return DefaultTimezone, nil
	}
	return value, nil
}

// SetTimezone stores the server time zone.
func (s *Store) SetTimezone(timezone string) error {
	if timezone == "" {
		return fmt.Errorf("set timezone: timezone is required")
	}
	return s.saveSetting(settingTimezone, timezone)
}

// GetRetentionSettings reads log retention settings, using defaults when unset.
func (s *Store) GetRetentionSettings() (RetentionSettings, error) {
	settings := RetentionSettings{
		MessageLogMaxDays: DefaultMessageLogMaxDays,
		MessageLogMaxSize: DefaultMessageLogMaxSize,
	}
	days, ok, err := s.setting(settingMessageLogMaxDays)
	if err != nil {
		return RetentionSettings{}, err
	}
	if ok {
		n, err := strconv.Atoi(days)
		if err != nil {
			return RetentionSettings{}, fmt.Errorf("get retention settings: %w", err)
		}
		settings.MessageLogMaxDays = n
	}
	size, ok, err := s.setting(settingMessageLogMaxSize)
	if err != nil {
		return RetentionSettings{}, err
	}
	if ok {
		n, err := strconv.ParseInt(size, 10, 64)
		if err != nil {
			return RetentionSettings{}, fmt.Errorf("get retention settings: %w", err)
		}
		settings.MessageLogMaxSize = n
	}
	return settings, nil
}

// SaveRetentionSettings stores log retention settings.
func (s *Store) SaveRetentionSettings(settings RetentionSettings) error {
	if err := validateMessageLogMaxDays(settings.MessageLogMaxDays); err != nil {
		return fmt.Errorf("save retention settings: %w", err)
	}
	if err := validateMessageLogMaxSize(settings.MessageLogMaxSize); err != nil {
		return fmt.Errorf("save retention settings: %w", err)
	}
	if err := s.saveSetting(settingMessageLogMaxDays, strconv.Itoa(settings.MessageLogMaxDays)); err != nil {
		return err
	}
	if err := s.saveSetting(settingMessageLogMaxSize, strconv.FormatInt(settings.MessageLogMaxSize, 10)); err != nil {
		return err
	}
	return nil
}

// SetMessageLogMaxDays stores the log retention age limit.
func (s *Store) SetMessageLogMaxDays(days int) error {
	if err := validateMessageLogMaxDays(days); err != nil {
		return fmt.Errorf("set message log max days: %w", err)
	}
	return s.saveSetting(settingMessageLogMaxDays, strconv.Itoa(days))
}

// SetMessageLogMaxSize stores the per-log retention size limit.
func (s *Store) SetMessageLogMaxSize(size int64) error {
	if err := validateMessageLogMaxSize(size); err != nil {
		return fmt.Errorf("set message log max size: %w", err)
	}
	return s.saveSetting(settingMessageLogMaxSize, strconv.FormatInt(size, 10))
}

// GetMessageLogPruneIntervalSeconds reads the stored prune interval. An unset
// value returns the default 3600.
func (s *Store) GetMessageLogPruneIntervalSeconds() (int, error) {
	value, ok, err := s.setting(settingMessageLogPruneInterval)
	if err != nil {
		return 0, err
	}
	if !ok {
		return DefaultMessageLogPruneIntervalSeconds, nil
	}
	n, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("get message log prune interval: %w", err)
	}
	return n, nil
}

// SetMessageLogPruneIntervalSeconds stores the log prune interval.
func (s *Store) SetMessageLogPruneIntervalSeconds(seconds int) error {
	if err := validateMessageLogPruneInterval(seconds); err != nil {
		return fmt.Errorf("set message log prune interval: %w", err)
	}
	return s.saveSetting(settingMessageLogPruneInterval, strconv.Itoa(seconds))
}

func validateMessageLogMaxDays(days int) error {
	if days < 0 {
		return fmt.Errorf("invalid message_log_max_days %d", days)
	}
	if days > MaxMessageLogMaxDays {
		return fmt.Errorf("invalid message_log_max_days %d", days)
	}
	return nil
}

func validateMessageLogMaxSize(size int64) error {
	if size < 0 {
		return fmt.Errorf("invalid message_log_max_size %d", size)
	}
	return nil
}

func validateMessageLogPruneInterval(seconds int) error {
	if seconds < 1 {
		return fmt.Errorf("invalid message_log_prune_interval_seconds %d", seconds)
	}
	return nil
}

// SeedSetupIfEmpty writes timezone, log retention, and prune interval setup
// values only when this handle opened an empty database. Later launches leave
// stored settings unchanged.
func (s *Store) SeedSetupIfEmpty(setup SetupValues) error {
	empty, err := s.Empty()
	if err != nil {
		return fmt.Errorf("seed setup: %w", err)
	}
	if !empty {
		return nil
	}
	if setup.Timezone == "" {
		setup.Timezone = DefaultTimezone
	}
	if err := s.SetTimezone(setup.Timezone); err != nil {
		return fmt.Errorf("seed setup: %w", err)
	}
	if err := s.SaveRetentionSettings(RetentionSettings{
		MessageLogMaxDays: setup.MessageLogMaxDays,
		MessageLogMaxSize: setup.MessageLogMaxSize,
	}); err != nil {
		return fmt.Errorf("seed setup: %w", err)
	}
	if err := s.SetMessageLogPruneIntervalSeconds(setup.MessageLogPruneIntervalSeconds); err != nil {
		return fmt.Errorf("seed setup: %w", err)
	}
	return nil
}

func (s *Store) hasStoredSetup() (bool, error) {
	for _, key := range []string{settingTimezone, settingMessageLogMaxDays, settingMessageLogMaxSize, settingMessageLogPruneInterval} {
		_, ok, err := s.setting(key)
		if err != nil {
			return false, err
		}
		if ok {
			return true, nil
		}
	}
	return false, nil
}

func (s *Store) setting(key string) (string, bool, error) {
	var value string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&value)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("read setting %s: %w", key, err)
	}
	return value, true, nil
}

func (s *Store) saveSetting(key, value string) error {
	_, err := s.db.Exec(`
		INSERT INTO settings (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value
	`, key, value)
	if err != nil {
		return fmt.Errorf("save setting %s: %w", key, err)
	}
	return nil
}

func (s *Store) deleteSetting(key string) error {
	if _, err := s.db.Exec(`DELETE FROM settings WHERE key = ?`, key); err != nil {
		return fmt.Errorf("delete setting %s: %w", key, err)
	}
	return nil
}
