package config

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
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
	InfluentPlugins []string
	EffluentPlugins []string
	Timezone        string
	DatabasePath    string
	LogLevel        string
}

// Defaults returns the built-in core settings. Plugin lists have no default.
func Defaults() Config {
	return Config{
		Timezone:     DefaultTimezone,
		DatabasePath: DefaultDatabasePath,
		LogLevel:     DefaultLogLevel,
	}
}

// ResolvePath chooses the config file path: --config, then KLAXOFF_CONFIG,
// then ./klaxoff.yaml.
func ResolvePath(args []string, lookupEnv func(string) (string, bool)) (string, error) {
	fs := flag.NewFlagSet("klaxoff", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	configPath := fs.String("config", "", "path to the config file")
	if err := fs.Parse(args); err != nil {
		return "", err
	}

	flagSet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "config" {
			flagSet = true
		}
	})
	if flagSet {
		return *configPath, nil
	}

	if lookupEnv != nil {
		if value, ok := lookupEnv("KLAXOFF_CONFIG"); ok && value != "" {
			return value, nil
		}
	}

	return DefaultConfigPath, nil
}

// Load resolves the config file path and returns the built-in defaults.
// A missing config file is not an error. YAML values are applied in a later step.
func Load(args []string, lookupEnv func(string) (string, bool)) (Config, string, error) {
	path, err := ResolvePath(args, lookupEnv)
	if err != nil {
		return Config{}, "", err
	}

	cfg := Defaults()
	_, err = os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cfg, path, nil
		}
		return Config{}, path, fmt.Errorf("stat config file %s: %w", path, err)
	}

	return cfg, path, nil
}
