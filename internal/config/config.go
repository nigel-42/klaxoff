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
	"time"

	"go.yaml.in/yaml/v4"
)

const (
	// DefaultConfigPath is used when neither --config nor KLAXOFF_CONFIG is set.
	DefaultConfigPath = "./klaxoff.yaml"

	DefaultSetupTimezone                       = "UTC"
	DefaultSetupMessageLogMaxDays              = 30
	DefaultSetupMessageLogMaxSize              = 32 << 20
	DefaultSetupMessageLogPruneIntervalSeconds = 3600
	// MaxMessageLogMaxDays is the largest whole number of days for which
	// time.Duration(days)*24h does not overflow a signed 64-bit duration.
	MaxMessageLogMaxDays = 106751
	DefaultDatabasePath  = "./klaxoff.db"
	DefaultLogLevel      = "error"

	DefaultSupervisionHealthPollInterval     = time.Second
	DefaultSupervisionHealthFailureThreshold = 3
	DefaultSupervisionRestartBackoffInitial  = 200 * time.Millisecond
	DefaultSupervisionRestartBackoffMax      = 5 * time.Second
	DefaultSupervisionDeadAfterFailures      = 10
	DefaultSendConcurrencyCap                = 10
	DefaultAPIListen                         = "127.0.0.1:8082"
)

// Config holds the core Klaxoff settings. The config file path is not a field
// of this model; it is resolved separately.
//
// SetupTimezone, SetupMessageLogMaxDays, SetupMessageLogMaxSize, and
// SetupMessageLogPruneIntervalSeconds are database setup values. They seed an
// empty database on first launch and are not the ongoing configured state of
// those settings.
type Config struct {
	InfluentPlugins                     []string `yaml:"influent_plugins"`
	EffluentPlugins                     []string `yaml:"effluent_plugins"`
	SetupTimezone                       string   `yaml:"setup_timezone"`
	SetupMessageLogMaxDays              int      `yaml:"setup_message_log_max_days"`
	SetupMessageLogMaxSize              int64    `yaml:"setup_message_log_max_size"`
	SetupMessageLogPruneIntervalSeconds int      `yaml:"setup_message_log_prune_interval_seconds"`
	DatabasePath                        string   `yaml:"database_path"`
	LogLevel                            string   `yaml:"log_level"`

	SupervisionHealthPollInterval     time.Duration `yaml:"supervision_health_poll_interval"`
	SupervisionHealthFailureThreshold int           `yaml:"supervision_health_failure_threshold"`
	SupervisionRestartBackoffInitial  time.Duration `yaml:"supervision_restart_backoff_initial"`
	SupervisionRestartBackoffMax      time.Duration `yaml:"supervision_restart_backoff_max"`
	SupervisionDeadAfterFailures      int           `yaml:"supervision_dead_after_failures"`
	SendConcurrencyCap                int           `yaml:"send_concurrency_cap"`
	APIListen                         string        `yaml:"api_listen"`
	APIToken                          string        `yaml:"api_token"`

	// InfluentConfig holds opaque launch-only adapter config keyed by plugin
	// name. Core does not parse adapter schemas.
	InfluentConfig map[string]json.RawMessage `yaml:"-"`
	// InfluentSetup holds opaque runtime adapter setup keyed by plugin name.
	// Values seed an empty SQLite row on first launch.
	InfluentSetup map[string]json.RawMessage `yaml:"-"`

	// EffluentConfig holds opaque launch-only adapter config keyed by plugin
	// name. Core does not parse adapter schemas.
	EffluentConfig map[string]json.RawMessage `yaml:"-"`
	// EffluentSetup holds opaque runtime adapter setup keyed by plugin name.
	// Values seed effluent_adapter_config only when that adapter has no stored row.
	EffluentSetup map[string]json.RawMessage `yaml:"-"`

	// SetupTopics seeds topic configuration for topics that are not already stored.
	SetupTopics map[string]TopicSeed `yaml:"setup_topics"`

	Kinds      map[string]KindSeed `yaml:"kinds"`
	Targets    []RowSeed           `yaml:"targets"`
	Sources    []RowSeed           `yaml:"sources"`
	AckSources []RowSeed           `yaml:"ack_sources"`
}

// KindSeed is launch seed data for one kind's settings.
type KindSeed struct {
	Settings map[string]any `yaml:"settings"`
	Secrets  map[string]any `yaml:"secrets"`
}

// RowSeed is launch seed data for one target, source, or ack source.
type RowSeed struct {
	Kind     string         `yaml:"kind"`
	Name     string         `yaml:"name"`
	Enabled  *bool          `yaml:"enabled"`
	Settings map[string]any `yaml:"settings"`
	Secrets  map[string]any `yaml:"secrets"`
}

// TopicSeed is launch-config topic configuration used only to fill a topic
// that is not already stored.
type TopicSeed struct {
	Routes []RouteSeed `yaml:"routes"`
}

// RouteSeed is one topic and severity routing definition in launch config.
type RouteSeed struct {
	Severity string      `yaml:"severity"`
	OneTime  bool        `yaml:"one_time"`
	Levels   []LevelSeed `yaml:"levels"`
}

// LevelSeed is one escalation level in launch config.
type LevelSeed struct {
	Level             int          `yaml:"level"`
	DurationSeconds   *int         `yaml:"duration_seconds"`
	SkipCrossTopic    bool         `yaml:"skip_cross_topic"`
	AckTimeoutSeconds int          `yaml:"ack_timeout_seconds"`
	AckSources        []string     `yaml:"ack_sources"`
	Targets           []TargetSeed `yaml:"targets"`
}

// TargetSeed is one level target in launch config.
type TargetSeed struct {
	Adapter                    string     `yaml:"adapter"`
	Target                     string     `yaml:"target"`
	RepeatSeconds              *int       `yaml:"repeat_seconds"`
	ResolutionNotice           bool       `yaml:"resolution_notice"`
	ConsolidationQuantity      *int       `yaml:"consolidation_quantity"`
	ConsolidationPeriodSeconds *int       `yaml:"consolidation_period_seconds"`
	Mutes                      []MuteSeed `yaml:"mutes"`
}

// MuteSeed is one mute range rule in launch config.
type MuteSeed struct {
	Days      []string `yaml:"days"`
	StartTime string   `yaml:"start"`
	EndTime   string   `yaml:"end"`
	Date      string   `yaml:"date"`
	FromAt    string   `yaml:"from"`
	UntilAt   string   `yaml:"until"`
}

type parsedFlags struct {
	configPath                             string
	configPathSet                          bool
	influentPlugins                        string
	influentSet                            bool
	effluentPlugins                        string
	effluentSet                            bool
	setupTimezone                          string
	setupTimezoneSet                       bool
	setupMessageLogMaxDays                 string
	setupMessageLogMaxDaysSet              bool
	setupMessageLogMaxSize                 string
	setupMessageLogMaxSizeSet              bool
	setupMessageLogPruneIntervalSeconds    string
	setupMessageLogPruneIntervalSecondsSet bool
	databasePath                           string
	databasePathSet                        bool
	logLevel                               string
	logLevelSet                            bool
	influentConfig                         namedJSONFlags
	influentSetup                          namedJSONFlags
	effluentConfig                         namedJSONFlags
	effluentSetup                          namedJSONFlags

	supervisionHealthPollInterval        string
	supervisionHealthPollIntervalSet     bool
	supervisionHealthFailureThreshold    string
	supervisionHealthFailureThresholdSet bool
	supervisionRestartBackoffInitial     string
	supervisionRestartBackoffInitialSet  bool
	supervisionRestartBackoffMax         string
	supervisionRestartBackoffMaxSet      bool
	supervisionDeadAfterFailures         string
	supervisionDeadAfterFailuresSet      bool
	sendConcurrencyCap                   string
	sendConcurrencyCapSet                bool
	apiListen                            string
	apiListenSet                         bool
	apiToken                             string
	apiTokenSet                          bool
}

// Defaults returns the built-in core settings. Plugin lists have no default.
func Defaults() Config {
	return Config{
		SetupTimezone:                       DefaultSetupTimezone,
		SetupMessageLogMaxDays:              DefaultSetupMessageLogMaxDays,
		SetupMessageLogMaxSize:              DefaultSetupMessageLogMaxSize,
		SetupMessageLogPruneIntervalSeconds: DefaultSetupMessageLogPruneIntervalSeconds,
		DatabasePath:                        DefaultDatabasePath,
		LogLevel:                            DefaultLogLevel,

		SupervisionHealthPollInterval:     DefaultSupervisionHealthPollInterval,
		SupervisionHealthFailureThreshold: DefaultSupervisionHealthFailureThreshold,
		SupervisionRestartBackoffInitial:  DefaultSupervisionRestartBackoffInitial,
		SupervisionRestartBackoffMax:      DefaultSupervisionRestartBackoffMax,
		SupervisionDeadAfterFailures:      DefaultSupervisionDeadAfterFailures,
		SendConcurrencyCap:                DefaultSendConcurrencyCap,
		APIListen:                         DefaultAPIListen,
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
	setupMessageLogPruneIntervalSeconds := fs.String("setup-message-log-prune-interval-seconds", "", "database setup log prune interval used only to seed an empty database")
	databasePath := fs.String("database-path", "", "SQLite file path")
	logLevel := fs.String("log-level", "", "operational log level")
	var influentConfig namedJSONFlags
	var influentSetup namedJSONFlags
	fs.Var(&influentConfig, "influent-config", "opaque influent launch config as <name>=<json|@file>")
	fs.Var(&influentSetup, "influent-setup", "opaque influent setup as <name>=<json|@file>")
	var effluentConfig namedJSONFlags
	var effluentSetup namedJSONFlags
	fs.Var(&effluentConfig, "effluent-config", "opaque effluent launch config as <name>=<json|@file>")
	fs.Var(&effluentSetup, "effluent-setup", "opaque effluent setup as <name>=<json|@file>")
	supervisionHealthPollInterval := fs.String("supervision-health-poll-interval", "", "adapter health poll interval")
	supervisionHealthFailureThreshold := fs.String("supervision-health-failure-threshold", "", "consecutive healthcheck failures before restart")
	supervisionRestartBackoffInitial := fs.String("supervision-restart-backoff-initial", "", "initial adapter restart backoff")
	supervisionRestartBackoffMax := fs.String("supervision-restart-backoff-max", "", "maximum adapter restart backoff")
	supervisionDeadAfterFailures := fs.String("supervision-dead-after-failures", "", "consecutive adapter failures before declaring the adapter dead")
	sendConcurrencyCap := fs.String("send-concurrency-cap", "", "maximum concurrent effluent sends")
	apiListen := fs.String("api-listen", "", "config API listen address; empty disables the API")
	apiToken := fs.String("api-token", "", "optional config API bearer token")

	if err := fs.Parse(args); err != nil {
		return parsedFlags{}, err
	}

	parsed := parsedFlags{
		configPath:                          *configPath,
		influentPlugins:                     *influentPlugins,
		effluentPlugins:                     *effluentPlugins,
		setupTimezone:                       *setupTimezone,
		setupMessageLogMaxDays:              *setupMessageLogMaxDays,
		setupMessageLogMaxSize:              *setupMessageLogMaxSize,
		setupMessageLogPruneIntervalSeconds: *setupMessageLogPruneIntervalSeconds,
		databasePath:                        *databasePath,
		logLevel:                            *logLevel,
		influentConfig:                      influentConfig,
		influentSetup:                       influentSetup,
		effluentConfig:                      effluentConfig,
		effluentSetup:                       effluentSetup,

		supervisionHealthPollInterval:     *supervisionHealthPollInterval,
		supervisionHealthFailureThreshold: *supervisionHealthFailureThreshold,
		supervisionRestartBackoffInitial:  *supervisionRestartBackoffInitial,
		supervisionRestartBackoffMax:      *supervisionRestartBackoffMax,
		supervisionDeadAfterFailures:      *supervisionDeadAfterFailures,
		sendConcurrencyCap:                *sendConcurrencyCap,
		apiListen:                         *apiListen,
		apiToken:                          *apiToken,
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
		case "setup-message-log-prune-interval-seconds":
			parsed.setupMessageLogPruneIntervalSecondsSet = true
		case "database-path":
			parsed.databasePathSet = true
		case "log-level":
			parsed.logLevelSet = true
		case "supervision-health-poll-interval":
			parsed.supervisionHealthPollIntervalSet = true
		case "supervision-health-failure-threshold":
			parsed.supervisionHealthFailureThresholdSet = true
		case "supervision-restart-backoff-initial":
			parsed.supervisionRestartBackoffInitialSet = true
		case "supervision-restart-backoff-max":
			parsed.supervisionRestartBackoffMaxSet = true
		case "supervision-dead-after-failures":
			parsed.supervisionDeadAfterFailuresSet = true
		case "send-concurrency-cap":
			parsed.sendConcurrencyCapSet = true
		case "api-listen":
			parsed.apiListenSet = true
		case "api-token":
			parsed.apiTokenSet = true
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
	if value, ok := lookupEnv("KLAXOFF_SETUP_MESSAGE_LOG_PRUNE_INTERVAL_SECONDS"); ok {
		n, err := parseInt(value)
		if err != nil {
			return fmt.Errorf("invalid KLAXOFF_SETUP_MESSAGE_LOG_PRUNE_INTERVAL_SECONDS %q", value)
		}
		cfg.SetupMessageLogPruneIntervalSeconds = n
	}
	if value, ok := lookupEnv("KLAXOFF_DATABASE_PATH"); ok {
		cfg.DatabasePath = value
	}
	if value, ok := lookupEnv("KLAXOFF_LOG_LEVEL"); ok {
		cfg.LogLevel = value
	}
	if err := applySupervisionEnv(cfg, lookupEnv); err != nil {
		return err
	}
	if value, ok := lookupEnv("KLAXOFF_SEND_CONCURRENCY_CAP"); ok {
		n, err := parseInt(value)
		if err != nil {
			return fmt.Errorf("invalid KLAXOFF_SEND_CONCURRENCY_CAP %q", value)
		}
		cfg.SendConcurrencyCap = n
	}
	if value, ok := lookupEnv("KLAXOFF_API_LISTEN"); ok {
		cfg.APIListen = value
	}
	if value, ok := lookupEnv("KLAXOFF_API_TOKEN"); ok {
		cfg.APIToken = value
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
	if parsed.setupMessageLogPruneIntervalSecondsSet {
		n, err := parseInt(parsed.setupMessageLogPruneIntervalSeconds)
		if err != nil {
			return fmt.Errorf("invalid --setup-message-log-prune-interval-seconds %q", parsed.setupMessageLogPruneIntervalSeconds)
		}
		cfg.SetupMessageLogPruneIntervalSeconds = n
	}
	if parsed.databasePathSet {
		cfg.DatabasePath = parsed.databasePath
	}
	if parsed.logLevelSet {
		cfg.LogLevel = parsed.logLevel
	}
	if err := applySupervisionFlags(cfg, parsed); err != nil {
		return err
	}
	if parsed.sendConcurrencyCapSet {
		n, err := parseInt(parsed.sendConcurrencyCap)
		if err != nil {
			return fmt.Errorf("invalid --send-concurrency-cap %q", parsed.sendConcurrencyCap)
		}
		cfg.SendConcurrencyCap = n
	}
	if parsed.apiListenSet {
		cfg.APIListen = parsed.apiListen
	}
	if parsed.apiTokenSet {
		cfg.APIToken = parsed.apiToken
	}
	return nil
}

// APIEnabled reports whether the config API server should start. An explicit
// empty api_listen after all layers resolve disables the server.
func (c Config) APIEnabled() bool {
	return c.APIListen != ""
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
	effluentConfigMap, err := yamlSubtreeToJSONMap(raw["effluent_config"])
	if err != nil {
		return fmt.Errorf("effluent_config: %w", err)
	}
	effluentSetupMap, err := yamlSubtreeToJSONMap(raw["effluent_setup"])
	if err != nil {
		return fmt.Errorf("effluent_setup: %w", err)
	}
	cfg.EffluentConfig = effluentConfigMap
	cfg.EffluentSetup = effluentSetupMap
	return nil
}

// Validate checks that required settings are present after all layers resolve.
func (c Config) Validate() error {
	if err := c.validateSupervision(); err != nil {
		return err
	}
	if c.SendConcurrencyCap <= 0 {
		return fmt.Errorf("invalid send_concurrency_cap %d", c.SendConcurrencyCap)
	}
	if err := validateMessageLogMaxDays("setup_message_log_max_days", c.SetupMessageLogMaxDays); err != nil {
		return err
	}
	if c.SetupMessageLogMaxSize < 0 {
		return fmt.Errorf("invalid setup_message_log_max_size %d", c.SetupMessageLogMaxSize)
	}
	if c.SetupMessageLogPruneIntervalSeconds < 1 {
		return fmt.Errorf("invalid setup_message_log_prune_interval_seconds %d", c.SetupMessageLogPruneIntervalSeconds)
	}
	return nil
}

func validateMessageLogMaxDays(name string, days int) error {
	if days < 0 {
		return fmt.Errorf("invalid %s %d", name, days)
	}
	if days > MaxMessageLogMaxDays {
		return fmt.Errorf("invalid %s %d", name, days)
	}
	return nil
}

// WithSupervisionDefaults fills unset supervision values with the built-in
// defaults. Launch validation still rejects explicit zero or negative values.
func (c Config) WithSupervisionDefaults() Config {
	if c.SupervisionHealthPollInterval == 0 {
		c.SupervisionHealthPollInterval = DefaultSupervisionHealthPollInterval
	}
	if c.SupervisionHealthFailureThreshold == 0 {
		c.SupervisionHealthFailureThreshold = DefaultSupervisionHealthFailureThreshold
	}
	if c.SupervisionRestartBackoffInitial == 0 {
		c.SupervisionRestartBackoffInitial = DefaultSupervisionRestartBackoffInitial
	}
	if c.SupervisionRestartBackoffMax == 0 {
		c.SupervisionRestartBackoffMax = DefaultSupervisionRestartBackoffMax
	}
	if c.SupervisionDeadAfterFailures == 0 {
		c.SupervisionDeadAfterFailures = DefaultSupervisionDeadAfterFailures
	}
	return c
}

func (c Config) validateSupervision() error {
	if c.SupervisionHealthPollInterval <= 0 {
		return fmt.Errorf("invalid supervision_health_poll_interval %s", c.SupervisionHealthPollInterval)
	}
	if c.SupervisionHealthFailureThreshold <= 0 {
		return fmt.Errorf("invalid supervision_health_failure_threshold %d", c.SupervisionHealthFailureThreshold)
	}
	if c.SupervisionRestartBackoffInitial <= 0 {
		return fmt.Errorf("invalid supervision_restart_backoff_initial %s", c.SupervisionRestartBackoffInitial)
	}
	if c.SupervisionRestartBackoffMax <= 0 {
		return fmt.Errorf("invalid supervision_restart_backoff_max %s", c.SupervisionRestartBackoffMax)
	}
	if c.SupervisionDeadAfterFailures <= 0 {
		return fmt.Errorf("invalid supervision_dead_after_failures %d", c.SupervisionDeadAfterFailures)
	}
	return nil
}

func applySupervisionEnv(cfg *Config, lookupEnv func(string) (string, bool)) error {
	if value, ok := lookupEnv("KLAXOFF_SUPERVISION_HEALTH_POLL_INTERVAL"); ok {
		d, err := parseDuration(value)
		if err != nil {
			return fmt.Errorf("invalid KLAXOFF_SUPERVISION_HEALTH_POLL_INTERVAL %q", value)
		}
		cfg.SupervisionHealthPollInterval = d
	}
	if value, ok := lookupEnv("KLAXOFF_SUPERVISION_HEALTH_FAILURE_THRESHOLD"); ok {
		n, err := parseInt(value)
		if err != nil {
			return fmt.Errorf("invalid KLAXOFF_SUPERVISION_HEALTH_FAILURE_THRESHOLD %q", value)
		}
		cfg.SupervisionHealthFailureThreshold = n
	}
	if value, ok := lookupEnv("KLAXOFF_SUPERVISION_RESTART_BACKOFF_INITIAL"); ok {
		d, err := parseDuration(value)
		if err != nil {
			return fmt.Errorf("invalid KLAXOFF_SUPERVISION_RESTART_BACKOFF_INITIAL %q", value)
		}
		cfg.SupervisionRestartBackoffInitial = d
	}
	if value, ok := lookupEnv("KLAXOFF_SUPERVISION_RESTART_BACKOFF_MAX"); ok {
		d, err := parseDuration(value)
		if err != nil {
			return fmt.Errorf("invalid KLAXOFF_SUPERVISION_RESTART_BACKOFF_MAX %q", value)
		}
		cfg.SupervisionRestartBackoffMax = d
	}
	if value, ok := lookupEnv("KLAXOFF_SUPERVISION_DEAD_AFTER_FAILURES"); ok {
		n, err := parseInt(value)
		if err != nil {
			return fmt.Errorf("invalid KLAXOFF_SUPERVISION_DEAD_AFTER_FAILURES %q", value)
		}
		cfg.SupervisionDeadAfterFailures = n
	}
	return nil
}

func applySupervisionFlags(cfg *Config, parsed parsedFlags) error {
	if parsed.supervisionHealthPollIntervalSet {
		d, err := parseDuration(parsed.supervisionHealthPollInterval)
		if err != nil {
			return fmt.Errorf("invalid --supervision-health-poll-interval %q", parsed.supervisionHealthPollInterval)
		}
		cfg.SupervisionHealthPollInterval = d
	}
	if parsed.supervisionHealthFailureThresholdSet {
		n, err := parseInt(parsed.supervisionHealthFailureThreshold)
		if err != nil {
			return fmt.Errorf("invalid --supervision-health-failure-threshold %q", parsed.supervisionHealthFailureThreshold)
		}
		cfg.SupervisionHealthFailureThreshold = n
	}
	if parsed.supervisionRestartBackoffInitialSet {
		d, err := parseDuration(parsed.supervisionRestartBackoffInitial)
		if err != nil {
			return fmt.Errorf("invalid --supervision-restart-backoff-initial %q", parsed.supervisionRestartBackoffInitial)
		}
		cfg.SupervisionRestartBackoffInitial = d
	}
	if parsed.supervisionRestartBackoffMaxSet {
		d, err := parseDuration(parsed.supervisionRestartBackoffMax)
		if err != nil {
			return fmt.Errorf("invalid --supervision-restart-backoff-max %q", parsed.supervisionRestartBackoffMax)
		}
		cfg.SupervisionRestartBackoffMax = d
	}
	if parsed.supervisionDeadAfterFailuresSet {
		n, err := parseInt(parsed.supervisionDeadAfterFailures)
		if err != nil {
			return fmt.Errorf("invalid --supervision-dead-after-failures %q", parsed.supervisionDeadAfterFailures)
		}
		cfg.SupervisionDeadAfterFailures = n
	}
	return nil
}

func parseDuration(value string) (time.Duration, error) {
	return time.ParseDuration(strings.TrimSpace(value))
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
