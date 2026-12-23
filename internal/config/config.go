// Package config loads and validates Klaxoff core settings.
package config

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v4"
)

const (
	// DefaultConfigPath is used when neither --config nor KLAXOFF_CONFIG is set.
	DefaultConfigPath = "./klaxoff.yaml"

	DefaultSetupTimezone          = "UTC"
	DefaultSetupMessageLogMaxDays = 30
	DefaultSetupMessageLogMaxSize = 32 << 20
	DefaultDatabasePath           = "./klaxoff.db"
	DefaultLogLevel               = "error"
)

// Config holds the core Klaxoff settings. The config file path is not a field
// of this model; it is resolved separately.
//
// SetupTimezone, SetupMessageLogMaxDays, and SetupMessageLogMaxSize are
// database setup values. They seed an empty database on first launch and are
// not the ongoing configured state of those settings.
type Config struct {
	InfluentPlugins        []string `yaml:"influent_plugins"`
	EffluentPlugins        []string `yaml:"effluent_plugins"`
	SetupTimezone          string   `yaml:"setup_timezone"`
	SetupMessageLogMaxDays int      `yaml:"setup_message_log_max_days"`
	SetupMessageLogMaxSize int64    `yaml:"setup_message_log_max_size"`
	DatabasePath           string   `yaml:"database_path"`
	LogLevel               string   `yaml:"log_level"`

	// InfluentConfig holds opaque launch-only adapter config keyed by plugin
	// name. Core does not parse adapter schemas.
	InfluentConfig map[string]json.RawMessage `yaml:"-"`
	// InfluentSetup holds opaque runtime adapter setup keyed by plugin name.
	// Values seed an empty SQLite row on first launch.
	InfluentSetup map[string]json.RawMessage `yaml:"-"`
}

type parsedFlags struct {
	configPath                string
	configPathSet             bool
	influentPlugins           string
	influentSet               bool
	effluentPlugins           string
	effluentSet               bool
	setupTimezone             string
	setupTimezoneSet          bool
	setupMessageLogMaxDays    string
	setupMessageLogMaxDaysSet bool
	setupMessageLogMaxSize    string
	setupMessageLogMaxSizeSet bool
	databasePath              string
	databasePathSet           bool
	logLevel                  string
	logLevelSet               bool
	influentConfig            namedJSONFlags
	influentSetup             namedJSONFlags
}

// Defaults returns the built-in core settings. Plugin lists have no default.
func Defaults() Config {
	return Config{
		SetupTimezone:          DefaultSetupTimezone,
		SetupMessageLogMaxDays: DefaultSetupMessageLogMaxDays,
		SetupMessageLogMaxSize: DefaultSetupMessageLogMaxSize,
		DatabasePath:           DefaultDatabasePath,
		LogLevel:               DefaultLogLevel,
	}
}

func parseFlags(args []string) (parsedFlags, error) {
	fs := flag.NewFlagSet("klaxoff", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	configPath := fs.String("config", "", "path to the config file")
	influentPlugins := fs.String("influent-plugins", "", "enabled influent adapters")
	effluentPlugins := fs.String("effluent-plugins", "", "enabled effluent channels")
	setupTimezone := fs.String("setup-timezone", "", "database setup time zone used only to seed an empty database")
	setupMessageLogMaxDays := fs.String("setup-message-log-max-days", "", "database setup log retention days used only to seed an empty database")
	setupMessageLogMaxSize := fs.String("setup-message-log-max-size", "", "database setup log retention size used only to seed an empty database")
	databasePath := fs.String("database-path", "", "SQLite file path")
	logLevel := fs.String("log-level", "", "operational log level")
	var influentConfig namedJSONFlags
	var influentSetup namedJSONFlags
	fs.Var(&influentConfig, "influent-config", "opaque influent launch config as <name>=<json|@file>")
	fs.Var(&influentSetup, "influent-setup", "opaque influent setup as <name>=<json|@file>")

	if err := fs.Parse(args); err != nil {
		return parsedFlags{}, err
	}

	parsed := parsedFlags{
		configPath:             *configPath,
		influentPlugins:        *influentPlugins,
		effluentPlugins:        *effluentPlugins,
		setupTimezone:          *setupTimezone,
		setupMessageLogMaxDays: *setupMessageLogMaxDays,
		setupMessageLogMaxSize: *setupMessageLogMaxSize,
		databasePath:           *databasePath,
		logLevel:               *logLevel,
		influentConfig:         influentConfig,
		influentSetup:          influentSetup,
	}
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "config":
			parsed.configPathSet = true
		case "influent-plugins":
			parsed.influentSet = true
		case "effluent-plugins":
			parsed.effluentSet = true
		case "setup-timezone":
			parsed.setupTimezoneSet = true
		case "setup-message-log-max-days":
			parsed.setupMessageLogMaxDaysSet = true
		case "setup-message-log-max-size":
			parsed.setupMessageLogMaxSizeSet = true
		case "database-path":
			parsed.databasePathSet = true
		case "log-level":
			parsed.logLevelSet = true
		}
	})
	return parsed, nil
}

// ResolvePath chooses the config file path: --config, then KLAXOFF_CONFIG,
// then ./klaxoff.yaml.
func ResolvePath(args []string, lookupEnv func(string) (string, bool)) (string, error) {
	parsed, err := parseFlags(args)
	if err != nil {
		return "", err
	}
	return resolvePath(parsed, lookupEnv), nil
}

func resolvePath(parsed parsedFlags, lookupEnv func(string) (string, bool)) string {
	if parsed.configPathSet {
		return parsed.configPath
	}
	if lookupEnv != nil {
		if value, ok := lookupEnv("KLAXOFF_CONFIG"); ok && value != "" {
			return value
		}
	}
	return DefaultConfigPath
}

// parseList splits a comma-separated plugin list. Planning notes do not
// constrain the encoding; comma-separated values are used for environment
// variables and flags.
func parseList(value string) []string {
	if strings.TrimSpace(value) == "" {
		return []string{}
	}
	parts := strings.Split(value, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		item := strings.TrimSpace(part)
		if item == "" {
			continue
		}
		out = append(out, item)
	}
	return out
}

func applyEnv(cfg *Config, lookupEnv func(string) (string, bool)) error {
	if lookupEnv == nil {
		return nil
	}
	if value, ok := lookupEnv("KLAXOFF_INFLUENT_PLUGINS"); ok {
		cfg.InfluentPlugins = parseList(value)
	}
	if value, ok := lookupEnv("KLAXOFF_EFFLUENT_PLUGINS"); ok {
		cfg.EffluentPlugins = parseList(value)
	}
	if value, ok := lookupEnv("KLAXOFF_SETUP_TIMEZONE"); ok {
		cfg.SetupTimezone = value
	}
	if value, ok := lookupEnv("KLAXOFF_SETUP_MESSAGE_LOG_MAX_DAYS"); ok {
		n, err := parseInt(value)
		if err != nil {
			return fmt.Errorf("invalid KLAXOFF_SETUP_MESSAGE_LOG_MAX_DAYS %q", value)
		}
		cfg.SetupMessageLogMaxDays = n
	}
	if value, ok := lookupEnv("KLAXOFF_SETUP_MESSAGE_LOG_MAX_SIZE"); ok {
		n, err := parseInt64(value)
		if err != nil {
			return fmt.Errorf("invalid KLAXOFF_SETUP_MESSAGE_LOG_MAX_SIZE %q", value)
		}
		cfg.SetupMessageLogMaxSize = n
	}
	if value, ok := lookupEnv("KLAXOFF_DATABASE_PATH"); ok {
		cfg.DatabasePath = value
	}
	if value, ok := lookupEnv("KLAXOFF_LOG_LEVEL"); ok {
		cfg.LogLevel = value
	}
	return nil
}

func applyFlags(cfg *Config, parsed parsedFlags) error {
	if parsed.influentSet {
		cfg.InfluentPlugins = parseList(parsed.influentPlugins)
	}
	if parsed.effluentSet {
		cfg.EffluentPlugins = parseList(parsed.effluentPlugins)
	}
	if parsed.setupTimezoneSet {
		cfg.SetupTimezone = parsed.setupTimezone
	}
	if parsed.setupMessageLogMaxDaysSet {
		n, err := parseInt(parsed.setupMessageLogMaxDays)
		if err != nil {
			return fmt.Errorf("invalid --setup-message-log-max-days %q", parsed.setupMessageLogMaxDays)
		}
		cfg.SetupMessageLogMaxDays = n
	}
	if parsed.setupMessageLogMaxSizeSet {
		n, err := parseInt64(parsed.setupMessageLogMaxSize)
		if err != nil {
			return fmt.Errorf("invalid --setup-message-log-max-size %q", parsed.setupMessageLogMaxSize)
		}
		cfg.SetupMessageLogMaxSize = n
	}
	if parsed.databasePathSet {
		cfg.DatabasePath = parsed.databasePath
	}
	if parsed.logLevelSet {
		cfg.LogLevel = parsed.logLevel
	}
	return nil
}

func parseInt(value string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(value))
	return n, err
}

func parseInt64(value string) (int64, error) {
	n, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	return n, err
}

// Load resolves config in order: built-in defaults, config file, environment
// variables, then runtime flags. A missing config file is not an error.
func Load(args []string, lookupEnv func(string) (string, bool)) (Config, string, error) {
	return LoadEnviron(args, lookupEnv, nil)
}

// LoadEnviron is Load with an optional environment listing used to discover
// opaque adapter config names from KLAXOFF_INFLUENT_CONFIG_* and
// KLAXOFF_INFLUENT_SETUP_*.
func LoadEnviron(args []string, lookupEnv func(string) (string, bool), environ []string) (Config, string, error) {
	parsed, err := parseFlags(args)
	if err != nil {
		return Config{}, "", err
	}

	path := resolvePath(parsed, lookupEnv)
	cfg := Defaults()

	data, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return Config{}, path, fmt.Errorf("read config file %s: %w", path, err)
		}
	} else if err := loadConfigFile(data, &cfg); err != nil {
		return Config{}, path, fmt.Errorf("parse config file %s: %w", path, err)
	}

	if err := applyEnv(&cfg, lookupEnv); err != nil {
		return Config{}, path, err
	}
	if err := applyFlags(&cfg, parsed); err != nil {
		return Config{}, path, err
	}
	if err := applyAdapterEnv(&cfg, lookupEnv, environ); err != nil {
		return Config{}, path, err
	}
	if err := applyAdapterFlags(&cfg, parsed); err != nil {
		return Config{}, path, err
	}
	return cfg, path, nil
}

func loadConfigFile(data []byte, cfg *Config) error {
	if err := yaml.Load(data, cfg); err != nil {
		return err
	}
	var raw map[string]any
	if err := yaml.Load(data, &raw); err != nil {
		return err
	}
	configMap, err := yamlSubtreeToJSONMap(raw["influent_config"])
	if err != nil {
		return fmt.Errorf("influent_config: %w", err)
	}
	setupMap, err := yamlSubtreeToJSONMap(raw["influent_setup"])
	if err != nil {
		return fmt.Errorf("influent_setup: %w", err)
	}
	cfg.InfluentConfig = configMap
	cfg.InfluentSetup = setupMap
	return nil
}

// Validate checks that required settings are present after all layers resolve.
func (c Config) Validate() error {
	var missing []string
	if len(c.InfluentPlugins) == 0 {
		missing = append(missing, "influent_plugins")
	}
	if len(c.EffluentPlugins) == 0 {
		missing = append(missing, "effluent_plugins")
	}
	if len(missing) == 0 {
		return nil
	}
	return fmt.Errorf("missing required settings: %s", strings.Join(missing, ", "))
}

// SlogLevel maps the resolved log_level to a slog level. The default is error.
func SlogLevel(level string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "debug":
		return slog.LevelDebug, nil
	case "info":
		return slog.LevelInfo, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error", "":
		return slog.LevelError, nil
	default:
		return 0, fmt.Errorf("invalid log_level %q", level)
	}
}
