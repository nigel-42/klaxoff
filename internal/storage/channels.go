package storage

import (
	"database/sql"
	"fmt"
	"strconv"
)

// GetInfluentChannel returns an influent channel's settings blob and version.
func (s *Store) GetInfluentChannel(name string) (*ChannelConfig, error) {
	return getChannel(s.db, "influent_channels", name)
}

// SetInfluentChannel saves an influent channel settings blob and version.
// The caller is responsible for plugin validation before this save.
func (s *Store) SetInfluentChannel(cfg ChannelConfig) error {
	return saveChannel(s.db, "influent_channels", cfg)
}

// GetEffluentChannel returns an effluent channel's settings blob and version.
func (s *Store) GetEffluentChannel(name string) (*ChannelConfig, error) {
	return getChannel(s.db, "effluent_channels", name)
}

// SaveEffluentChannel saves an effluent channel settings blob and version.
// The caller is responsible for plugin validation before this save.
func (s *Store) SaveEffluentChannel(cfg ChannelConfig) error {
	return saveChannel(s.db, "effluent_channels", cfg)
}

// ListEffluentChannels returns configured effluent channels.
func (s *Store) ListEffluentChannels() ([]ChannelConfig, error) {
	rows, err := s.db.Query(`SELECT name, settings, blob_version FROM effluent_channels ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("list effluent channels: %w", err)
	}
	defer rows.Close()

	var out []ChannelConfig
	for rows.Next() {
		var cfg ChannelConfig
		if err := rows.Scan(&cfg.Name, &cfg.Settings, &cfg.BlobVersion); err != nil {
			return nil, fmt.Errorf("list effluent channels: %w", err)
		}
		out = append(out, cfg)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list effluent channels: %w", err)
	}
	if out == nil {
		out = []ChannelConfig{}
	}
	return out, nil
}

func getChannel(db *sql.DB, table, name string) (*ChannelConfig, error) {
	var cfg ChannelConfig
	err := db.QueryRow(`SELECT name, settings, blob_version FROM `+table+` WHERE name = ?`, name).
		Scan(&cfg.Name, &cfg.Settings, &cfg.BlobVersion)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get channel %s: %w", name, err)
	}
	return &cfg, nil
}

func saveChannel(db *sql.DB, table string, cfg ChannelConfig) error {
	if cfg.Name == "" {
		return fmt.Errorf("save channel: name is required")
	}
	_, err := db.Exec(`
		INSERT INTO `+table+` (name, settings, blob_version) VALUES (?, ?, ?)
		ON CONFLICT(name) DO UPDATE SET settings = excluded.settings, blob_version = excluded.blob_version
	`, cfg.Name, cfg.Settings, cfg.BlobVersion)
	if err != nil {
		return fmt.Errorf("save channel %s: %w", cfg.Name, err)
	}
	return nil
}

// GetTimezone reads the stored server time zone. An unset value returns UTC.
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
	return s.saveSetting(settingMessageLogMaxDays, strconv.Itoa(days))
}

// SetMessageLogMaxSize stores the per-log retention size limit.
func (s *Store) SetMessageLogMaxSize(size int64) error {
	return s.saveSetting(settingMessageLogMaxSize, strconv.FormatInt(size, 10))
}

// SeedSetupIfEmpty writes timezone and log retention setup values only when
// this handle opened an empty database. Later launches leave stored settings
// unchanged.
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
	return nil
}

func (s *Store) hasStoredSetup() (bool, error) {
	for _, key := range []string{settingTimezone, settingMessageLogMaxDays, settingMessageLogMaxSize} {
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
