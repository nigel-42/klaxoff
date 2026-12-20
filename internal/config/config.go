// Package config loads and validates Klaxoff core settings.
package config

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"

	"go.yaml.in/yaml/v4"
)

const (
	// DefaultConfigPath is used when neither --config nor KLAXOFF_CONFIG is set.
	DefaultConfigPath = "./klaxoff.yaml"

	DefaultTimezone     = "UTC"
	DefaultDatabasePath = "./klaxoff.db"
	DefaultLogLevel     = "error"
)

// Config holds the core Klaxoff settings. The config file path is not a field
// of this model; it is resolved separately.
type Config struct {
	InfluentPlugins []string `yaml:"influent_plugins"`
	EffluentPlugins []string `yaml:"effluent_plugins"`
	Timezone        string   `yaml:"timezone"`
	DatabasePath    string   `yaml:"database_path"`
	LogLevel        string   `yaml:"log_level"`
}

type parsedFlags struct {
	configPath      string
	configPathSet   bool
	influentPlugins string
	influentSet     bool
	effluentPlugins string
	effluentSet     bool
	timezone        string
	timezoneSet     bool
	databasePath    string
	databasePathSet bool
	logLevel        string
	logLevelSet     bool
}

// Defaults returns the built-in core settings. Plugin lists have no default.
func Defaults() Config {
	return Config{
		Timezone:     DefaultTimezone,
		DatabasePath: DefaultDatabasePath,
		LogLevel:     DefaultLogLevel,
	}
}

func parseFlags(args []string) (parsedFlags, error) {
	fs := flag.NewFlagSet("klaxoff", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	configPath := fs.String("config", "", "path to the config file")
	influentPlugins := fs.String("influent-plugins", "", "enabled influent adapters")
	effluentPlugins := fs.String("effluent-plugins", "", "enabled effluent channels")
	timezone := fs.String("timezone", "", "server time zone")
	databasePath := fs.String("database-path", "", "SQLite file path")
	logLevel := fs.String("log-level", "", "operational log level")

	if err := fs.Parse(args); err != nil {
		return parsedFlags{}, err
	}

	parsed := parsedFlags{
		configPath:      *configPath,
		influentPlugins: *influentPlugins,
		effluentPlugins: *effluentPlugins,
		timezone:        *timezone,
		databasePath:    *databasePath,
		logLevel:        *logLevel,
	}
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "config":
			parsed.configPathSet = true
		case "influent-plugins":
			parsed.influentSet = true
		case "effluent-plugins":
			parsed.effluentSet = true
		case "timezone":
			parsed.timezoneSet = true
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

func applyEnv(cfg *Config, lookupEnv func(string) (string, bool)) {
	if lookupEnv == nil {
		return
	}
	if value, ok := lookupEnv("KLAXOFF_INFLUENT_PLUGINS"); ok {
		cfg.InfluentPlugins = parseList(value)
	}
	if value, ok := lookupEnv("KLAXOFF_EFFLUENT_PLUGINS"); ok {
		cfg.EffluentPlugins = parseList(value)
	}
	if value, ok := lookupEnv("KLAXOFF_TIMEZONE"); ok {
		cfg.Timezone = value
	}
	if value, ok := lookupEnv("KLAXOFF_DATABASE_PATH"); ok {
		cfg.DatabasePath = value
	}
	if value, ok := lookupEnv("KLAXOFF_LOG_LEVEL"); ok {
		cfg.LogLevel = value
	}
}

func applyFlags(cfg *Config, parsed parsedFlags) {
	if parsed.influentSet {
		cfg.InfluentPlugins = parseList(parsed.influentPlugins)
	}
	if parsed.effluentSet {
		cfg.EffluentPlugins = parseList(parsed.effluentPlugins)
	}
	if parsed.timezoneSet {
		cfg.Timezone = parsed.timezone
	}
	if parsed.databasePathSet {
		cfg.DatabasePath = parsed.databasePath
	}
	if parsed.logLevelSet {
		cfg.LogLevel = parsed.logLevel
	}
}

// Load resolves config in order: built-in defaults, config file, environment
// variables, then runtime flags. A missing config file is not an error.
func Load(args []string, lookupEnv func(string) (string, bool)) (Config, string, error) {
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
	} else if err := yaml.Load(data, &cfg); err != nil {
		return Config{}, path, fmt.Errorf("parse config file %s: %w", path, err)
	}

	applyEnv(&cfg, lookupEnv)
	applyFlags(&cfg, parsed)
	return cfg, path, nil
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
