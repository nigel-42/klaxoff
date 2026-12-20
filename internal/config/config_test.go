package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefaults(t *testing.T) {
	cfg := Defaults()

	if cfg.InfluentPlugins != nil {
		t.Fatalf("influent_plugins default = %#v, want no default", cfg.InfluentPlugins)
	}
	if cfg.EffluentPlugins != nil {
		t.Fatalf("effluent_plugins default = %#v, want no default", cfg.EffluentPlugins)
	}
	if cfg.Timezone != "UTC" {
		t.Fatalf("timezone default = %q, want UTC", cfg.Timezone)
	}
	if cfg.DatabasePath != "./klaxoff.db" {
		t.Fatalf("database_path default = %q, want ./klaxoff.db", cfg.DatabasePath)
	}
	if cfg.LogLevel != "error" {
		t.Fatalf("log_level default = %q, want error", cfg.LogLevel)
	}
}

func TestResolvePathDefault(t *testing.T) {
	path, err := ResolvePath(nil, func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatal(err)
	}
	if path != "./klaxoff.yaml" {
		t.Fatalf("path = %q, want ./klaxoff.yaml", path)
	}
}

func TestResolvePathFromEnv(t *testing.T) {
	path, err := ResolvePath(nil, func(key string) (string, bool) {
		if key == "KLAXOFF_CONFIG" {
			return "/tmp/from-env.yaml", true
		}
		return "", false
	})
	if err != nil {
		t.Fatal(err)
	}
	if path != "/tmp/from-env.yaml" {
		t.Fatalf("path = %q, want /tmp/from-env.yaml", path)
	}
}

func TestResolvePathFromFlag(t *testing.T) {
	path, err := ResolvePath([]string{"--config", "/tmp/from-flag.yaml"}, func(string) (string, bool) {
		return "", false
	})
	if err != nil {
		t.Fatal(err)
	}
	if path != "/tmp/from-flag.yaml" {
		t.Fatalf("path = %q, want /tmp/from-flag.yaml", path)
	}
}

func TestResolvePathFlagWinsOverEnv(t *testing.T) {
	path, err := ResolvePath([]string{"--config", "/tmp/from-flag.yaml"}, func(key string) (string, bool) {
		if key == "KLAXOFF_CONFIG" {
			return "/tmp/from-env.yaml", true
		}
		return "", false
	})
	if err != nil {
		t.Fatal(err)
	}
	if path != "/tmp/from-flag.yaml" {
		t.Fatalf("path = %q, want flag to win over env", path)
	}
}

func TestLoadMissingFileIsNotAnError(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "does-not-exist.yaml")

	cfg, path, err := Load([]string{"--config", missing}, func(string) (string, bool) {
		return "", false
	})
	if err != nil {
		t.Fatalf("missing config file returned error: %v", err)
	}
	if path != missing {
		t.Fatalf("path = %q, want %q", path, missing)
	}

	want := Defaults()
	if cfg.Timezone != want.Timezone || cfg.DatabasePath != want.DatabasePath || cfg.LogLevel != want.LogLevel {
		t.Fatalf("cfg = %#v, want defaults %#v", cfg, want)
	}
	if cfg.InfluentPlugins != nil || cfg.EffluentPlugins != nil {
		t.Fatalf("plugin lists = %#v %#v, want no default", cfg.InfluentPlugins, cfg.EffluentPlugins)
	}
}

func TestLoadYAMLOverridesSomeFieldsAndKeepsOmittedDefaults(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "klaxoff.yaml")
	contents := []byte("influent_plugins:\n  - http\ntimezone: America/New_York\n")
	if err := os.WriteFile(path, contents, 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, gotPath, err := Load([]string{"--config", path}, func(string) (string, bool) {
		return "", false
	})
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != path {
		t.Fatalf("path = %q, want %q", gotPath, path)
	}
	if len(cfg.InfluentPlugins) != 1 || cfg.InfluentPlugins[0] != "http" {
		t.Fatalf("influent_plugins = %#v, want [http]", cfg.InfluentPlugins)
	}
	if cfg.Timezone != "America/New_York" {
		t.Fatalf("timezone = %q, want America/New_York", cfg.Timezone)
	}
	if cfg.EffluentPlugins != nil {
		t.Fatalf("effluent_plugins = %#v, want omitted field to stay unset", cfg.EffluentPlugins)
	}
	if cfg.DatabasePath != "./klaxoff.db" {
		t.Fatalf("database_path = %q, want default ./klaxoff.db", cfg.DatabasePath)
	}
	if cfg.LogLevel != "error" {
		t.Fatalf("log_level = %q, want default error", cfg.LogLevel)
	}
}

func TestLoadMissingFileLeavesDefaults(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing.yaml")

	cfg, _, err := Load([]string{"--config", missing}, func(string) (string, bool) {
		return "", false
	})
	if err != nil {
		t.Fatalf("missing config file returned error: %v", err)
	}

	want := Defaults()
	if cfg.Timezone != want.Timezone || cfg.DatabasePath != want.DatabasePath || cfg.LogLevel != want.LogLevel {
		t.Fatalf("cfg = %#v, want defaults %#v", cfg, want)
	}
	if cfg.InfluentPlugins != nil || cfg.EffluentPlugins != nil {
		t.Fatalf("plugin lists = %#v %#v, want no default", cfg.InfluentPlugins, cfg.EffluentPlugins)
	}
}

func TestLoadMissingDefaultFileIsNotAnError(t *testing.T) {
	dir := t.TempDir()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chdir(wd)
	})

	_, path, err := Load(nil, func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatalf("missing default config file returned error: %v", err)
	}
	if path != "./klaxoff.yaml" {
		t.Fatalf("path = %q, want ./klaxoff.yaml", path)
	}
}

func writeConfigFile(t *testing.T, contents string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "klaxoff.yaml")
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func envMap(values map[string]string) func(string) (string, bool) {
	return func(key string) (string, bool) {
		value, ok := values[key]
		return value, ok
	}
}

func TestEnvOverridesFileAndDefaults(t *testing.T) {
	path := writeConfigFile(t, "influent_plugins:\n  - file-in\neffluent_plugins:\n  - file-out\ntimezone: America/New_York\ndatabase_path: ./from-file.db\nlog_level: debug\n")

	cfg, _, err := Load([]string{"--config", path}, envMap(map[string]string{
		"KLAXOFF_INFLUENT_PLUGINS": "env-in",
		"KLAXOFF_EFFLUENT_PLUGINS": "env-out",
		"KLAXOFF_TIMEZONE":         "Europe/Paris",
		"KLAXOFF_DATABASE_PATH":    "./from-env.db",
		"KLAXOFF_LOG_LEVEL":        "info",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.InfluentPlugins) != 1 || cfg.InfluentPlugins[0] != "env-in" {
		t.Fatalf("influent_plugins = %#v, want [env-in]", cfg.InfluentPlugins)
	}
	if len(cfg.EffluentPlugins) != 1 || cfg.EffluentPlugins[0] != "env-out" {
		t.Fatalf("effluent_plugins = %#v, want [env-out]", cfg.EffluentPlugins)
	}
	if cfg.Timezone != "Europe/Paris" {
		t.Fatalf("timezone = %q, want Europe/Paris", cfg.Timezone)
	}
	if cfg.DatabasePath != "./from-env.db" {
		t.Fatalf("database_path = %q, want ./from-env.db", cfg.DatabasePath)
	}
	if cfg.LogLevel != "info" {
		t.Fatalf("log_level = %q, want info", cfg.LogLevel)
	}
}

func TestFlagOverridesEnvFileAndDefaults(t *testing.T) {
	path := writeConfigFile(t, "influent_plugins:\n  - file-in\neffluent_plugins:\n  - file-out\ntimezone: America/New_York\ndatabase_path: ./from-file.db\nlog_level: debug\n")

	cfg, _, err := Load([]string{
		"--config", path,
		"--influent-plugins", "flag-in",
		"--effluent-plugins", "flag-out",
		"--timezone", "Asia/Tokyo",
		"--database-path", "./from-flag.db",
		"--log-level", "warn",
	}, envMap(map[string]string{
		"KLAXOFF_INFLUENT_PLUGINS": "env-in",
		"KLAXOFF_EFFLUENT_PLUGINS": "env-out",
		"KLAXOFF_TIMEZONE":         "Europe/Paris",
		"KLAXOFF_DATABASE_PATH":    "./from-env.db",
		"KLAXOFF_LOG_LEVEL":        "info",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.InfluentPlugins) != 1 || cfg.InfluentPlugins[0] != "flag-in" {
		t.Fatalf("influent_plugins = %#v, want [flag-in]", cfg.InfluentPlugins)
	}
	if len(cfg.EffluentPlugins) != 1 || cfg.EffluentPlugins[0] != "flag-out" {
		t.Fatalf("effluent_plugins = %#v, want [flag-out]", cfg.EffluentPlugins)
	}
	if cfg.Timezone != "Asia/Tokyo" {
		t.Fatalf("timezone = %q, want Asia/Tokyo", cfg.Timezone)
	}
	if cfg.DatabasePath != "./from-flag.db" {
		t.Fatalf("database_path = %q, want ./from-flag.db", cfg.DatabasePath)
	}
	if cfg.LogLevel != "warn" {
		t.Fatalf("log_level = %q, want warn", cfg.LogLevel)
	}
}

func TestMissingFileSucceedsWhenPluginsComeFromEnv(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.yaml")
	cfg, _, err := Load([]string{"--config", missing}, envMap(map[string]string{
		"KLAXOFF_INFLUENT_PLUGINS": "http",
		"KLAXOFF_EFFLUENT_PLUGINS": "slog",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
}

func TestMissingFileSucceedsWhenPluginsComeFromFlags(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.yaml")
	cfg, _, err := Load([]string{
		"--config", missing,
		"--influent-plugins", "http",
		"--effluent-plugins", "slog",
	}, envMap(nil))
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
}

func TestValidateMissingPluginLists(t *testing.T) {
	cfg := Defaults()
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected missing plugin lists to fail validation")
	}
}

func TestSlogLevelDefaultIsError(t *testing.T) {
	level, err := SlogLevel(Defaults().LogLevel)
	if err != nil {
		t.Fatal(err)
	}
	if level.String() != "ERROR" {
		t.Fatalf("default slog level = %s, want ERROR", level)
	}
}
