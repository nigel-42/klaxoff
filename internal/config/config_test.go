package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDefaults(t *testing.T) {
	cfg := Defaults()

	if cfg.InfluentPlugins != nil {
		t.Fatalf("influent_plugins default = %#v, want no default", cfg.InfluentPlugins)
	}
	if cfg.EffluentPlugins != nil {
		t.Fatalf("effluent_plugins default = %#v, want no default", cfg.EffluentPlugins)
	}
	if cfg.SetupTimezone != "UTC" {
		t.Fatalf("setup_timezone default = %q, want UTC", cfg.SetupTimezone)
	}
	if cfg.SetupMessageLogMaxDays != 30 {
		t.Fatalf("setup_message_log_max_days default = %d, want 30", cfg.SetupMessageLogMaxDays)
	}
	if cfg.SetupMessageLogMaxSize != 32<<20 {
		t.Fatalf("setup_message_log_max_size default = %d, want 32 MiB", cfg.SetupMessageLogMaxSize)
	}
	if cfg.SetupMessageLogPruneIntervalSeconds != 3600 {
		t.Fatalf("setup_message_log_prune_interval_seconds default = %d, want 3600", cfg.SetupMessageLogPruneIntervalSeconds)
	}
	if cfg.DatabasePath != "./klaxoff.db" {
		t.Fatalf("database_path default = %q, want ./klaxoff.db", cfg.DatabasePath)
	}
	if cfg.LogLevel != "error" {
		t.Fatalf("log_level default = %q, want error", cfg.LogLevel)
	}
	if cfg.SupervisionHealthPollInterval != time.Second {
		t.Fatalf("supervision_health_poll_interval default = %s, want 1s", cfg.SupervisionHealthPollInterval)
	}
	if cfg.SupervisionHealthFailureThreshold != 3 {
		t.Fatalf("supervision_health_failure_threshold default = %d, want 3", cfg.SupervisionHealthFailureThreshold)
	}
	if cfg.SupervisionRestartBackoffInitial != 200*time.Millisecond {
		t.Fatalf("supervision_restart_backoff_initial default = %s, want 200ms", cfg.SupervisionRestartBackoffInitial)
	}
	if cfg.SupervisionRestartBackoffMax != 5*time.Second {
		t.Fatalf("supervision_restart_backoff_max default = %s, want 5s", cfg.SupervisionRestartBackoffMax)
	}
	if cfg.SupervisionDeadAfterFailures != 10 {
		t.Fatalf("supervision_dead_after_failures default = %d, want 10", cfg.SupervisionDeadAfterFailures)
	}
	if cfg.SendConcurrencyCap != 10 {
		t.Fatalf("send_concurrency_cap default = %d, want 10", cfg.SendConcurrencyCap)
	}
	if cfg.APIListen != "127.0.0.1:8082" {
		t.Fatalf("api_listen default = %q, want 127.0.0.1:8082", cfg.APIListen)
	}
	if cfg.APIToken != "" {
		t.Fatalf("api_token default = %q, want empty", cfg.APIToken)
	}
	if !cfg.APIEnabled() {
		t.Fatal("default api_listen should enable the API")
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
	if cfg.SetupTimezone != want.SetupTimezone || cfg.DatabasePath != want.DatabasePath || cfg.LogLevel != want.LogLevel {
		t.Fatalf("cfg = %#v, want defaults %#v", cfg, want)
	}
	if cfg.InfluentPlugins != nil || cfg.EffluentPlugins != nil {
		t.Fatalf("plugin lists = %#v %#v, want no default", cfg.InfluentPlugins, cfg.EffluentPlugins)
	}
}

func TestLoadYAMLOverridesSomeFieldsAndKeepsOmittedDefaults(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "klaxoff.yaml")
	contents := []byte("influent_plugins:\n  - http\nsetup_timezone: America/New_York\n")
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
	if cfg.SetupTimezone != "America/New_York" {
		t.Fatalf("setup_timezone = %q, want America/New_York", cfg.SetupTimezone)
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
	if cfg.SetupTimezone != want.SetupTimezone || cfg.DatabasePath != want.DatabasePath || cfg.LogLevel != want.LogLevel {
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
	path := writeConfigFile(t, "influent_plugins:\n  - file-in\neffluent_plugins:\n  - file-out\nsetup_timezone: America/New_York\nsetup_message_log_max_days: 14\nsetup_message_log_max_size: 2048\nsetup_message_log_prune_interval_seconds: 180\ndatabase_path: ./from-file.db\nlog_level: debug\n")

	cfg, _, err := Load([]string{"--config", path}, envMap(map[string]string{
		"KLAXOFF_INFLUENT_PLUGINS":                         "env-in",
		"KLAXOFF_EFFLUENT_PLUGINS":                         "env-out",
		"KLAXOFF_SETUP_TIMEZONE":                           "Europe/Paris",
		"KLAXOFF_SETUP_MESSAGE_LOG_MAX_DAYS":               "10",
		"KLAXOFF_SETUP_MESSAGE_LOG_MAX_SIZE":               "4096",
		"KLAXOFF_SETUP_MESSAGE_LOG_PRUNE_INTERVAL_SECONDS": "90",
		"KLAXOFF_DATABASE_PATH":                            "./from-env.db",
		"KLAXOFF_LOG_LEVEL":                                "info",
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
	if cfg.SetupTimezone != "Europe/Paris" {
		t.Fatalf("setup_timezone = %q, want Europe/Paris", cfg.SetupTimezone)
	}
	if cfg.SetupMessageLogMaxDays != 10 {
		t.Fatalf("setup_message_log_max_days = %d, want 10", cfg.SetupMessageLogMaxDays)
	}
	if cfg.SetupMessageLogMaxSize != 4096 {
		t.Fatalf("setup_message_log_max_size = %d, want 4096", cfg.SetupMessageLogMaxSize)
	}
	if cfg.SetupMessageLogPruneIntervalSeconds != 90 {
		t.Fatalf("setup_message_log_prune_interval_seconds = %d, want 90", cfg.SetupMessageLogPruneIntervalSeconds)
	}
	if cfg.DatabasePath != "./from-env.db" {
		t.Fatalf("database_path = %q, want ./from-env.db", cfg.DatabasePath)
	}
	if cfg.LogLevel != "info" {
		t.Fatalf("log_level = %q, want info", cfg.LogLevel)
	}
}

func TestFlagOverridesEnvFileAndDefaults(t *testing.T) {
	path := writeConfigFile(t, "influent_plugins:\n  - file-in\neffluent_plugins:\n  - file-out\nsetup_timezone: America/New_York\nsetup_message_log_max_days: 14\nsetup_message_log_max_size: 2048\nsetup_message_log_prune_interval_seconds: 180\ndatabase_path: ./from-file.db\nlog_level: debug\n")

	cfg, _, err := Load([]string{
		"--config", path,
		"--influent-plugins", "flag-in",
		"--effluent-plugins", "flag-out",
		"--setup-timezone", "Asia/Tokyo",
		"--setup-message-log-max-days", "7",
		"--setup-message-log-max-size", "8192",
		"--setup-message-log-prune-interval-seconds", "15",
		"--database-path", "./from-flag.db",
		"--log-level", "warn",
	}, envMap(map[string]string{
		"KLAXOFF_INFLUENT_PLUGINS":                         "env-in",
		"KLAXOFF_EFFLUENT_PLUGINS":                         "env-out",
		"KLAXOFF_SETUP_TIMEZONE":                           "Europe/Paris",
		"KLAXOFF_SETUP_MESSAGE_LOG_MAX_DAYS":               "10",
		"KLAXOFF_SETUP_MESSAGE_LOG_MAX_SIZE":               "4096",
		"KLAXOFF_SETUP_MESSAGE_LOG_PRUNE_INTERVAL_SECONDS": "90",
		"KLAXOFF_DATABASE_PATH":                            "./from-env.db",
		"KLAXOFF_LOG_LEVEL":                                "info",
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
	if cfg.SetupTimezone != "Asia/Tokyo" {
		t.Fatalf("setup_timezone = %q, want Asia/Tokyo", cfg.SetupTimezone)
	}
	if cfg.SetupMessageLogMaxDays != 7 {
		t.Fatalf("setup_message_log_max_days = %d, want 7", cfg.SetupMessageLogMaxDays)
	}
	if cfg.SetupMessageLogMaxSize != 8192 {
		t.Fatalf("setup_message_log_max_size = %d, want 8192", cfg.SetupMessageLogMaxSize)
	}
	if cfg.SetupMessageLogPruneIntervalSeconds != 15 {
		t.Fatalf("setup_message_log_prune_interval_seconds = %d, want 15", cfg.SetupMessageLogPruneIntervalSeconds)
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

func TestLoadYAMLOpaqueInfluentConfigAndSetup(t *testing.T) {
	path := writeConfigFile(t, "influent_plugins:\n  - http\neffluent_plugins:\n  - slog\ninfluent_config:\n  http:\n    listen: \":9090\"\ninfluent_setup:\n  http:\n    keys:\n      - key: secret\n        sources:\n          - src\n")

	cfg, _, err := Load([]string{"--config", path}, func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatal(err)
	}
	if string(cfg.InfluentConfig["http"]) != `{"listen":":9090"}` {
		t.Fatalf("influent_config.http = %s", cfg.InfluentConfig["http"])
	}
	if string(cfg.InfluentSetup["http"]) != `{"keys":[{"key":"secret","sources":["src"]}]}` {
		t.Fatalf("influent_setup.http = %s", cfg.InfluentSetup["http"])
	}
}

func TestOpaqueAdapterConfigEnvAndFlagPrecedence(t *testing.T) {
	path := writeConfigFile(t, "influent_plugins:\n  - http\neffluent_plugins:\n  - slog\ninfluent_config:\n  http:\n    listen: \":8081\"\ninfluent_setup:\n  http:\n    keys: []\n")
	setupFile := filepath.Join(t.TempDir(), "setup.json")
	if err := os.WriteFile(setupFile, []byte(`{"keys":[{"key":"from-file","sources":["src"]}]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, _, err := Load([]string{"--config", path}, envMap(map[string]string{
		"KLAXOFF_INFLUENT_CONFIG_HTTP": `{"listen":":8082"}`,
		"KLAXOFF_INFLUENT_SETUP_HTTP":  `{"keys":[{"key":"from-env","sources":["src"]}]}`,
	}))
	if err != nil {
		t.Fatal(err)
	}
	if string(cfg.InfluentConfig["http"]) != `{"listen":":8082"}` {
		t.Fatalf("env influent_config.http = %s", cfg.InfluentConfig["http"])
	}
	if string(cfg.InfluentSetup["http"]) != `{"keys":[{"key":"from-env","sources":["src"]}]}` {
		t.Fatalf("env influent_setup.http = %s", cfg.InfluentSetup["http"])
	}

	cfg, _, err = Load([]string{
		"--config", path,
		"--influent-config", `http={"listen":":8083"}`,
		"--influent-setup", "http=@" + setupFile,
	}, envMap(map[string]string{
		"KLAXOFF_INFLUENT_CONFIG_HTTP": `{"listen":":8082"}`,
		"KLAXOFF_INFLUENT_SETUP_HTTP":  `{"keys":[{"key":"from-env","sources":["src"]}]}`,
	}))
	if err != nil {
		t.Fatal(err)
	}
	if string(cfg.InfluentConfig["http"]) != `{"listen":":8083"}` {
		t.Fatalf("flag influent_config.http = %s", cfg.InfluentConfig["http"])
	}
	if string(cfg.InfluentSetup["http"]) != `{"keys":[{"key":"from-file","sources":["src"]}]}` {
		t.Fatalf("flag influent_setup.http = %s", cfg.InfluentSetup["http"])
	}
}

func TestOpaqueAdapterConfigFromEnvFileReference(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.yaml")
	configFile := filepath.Join(t.TempDir(), "http.json")
	if err := os.WriteFile(configFile, []byte(`{"listen":":9091"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, _, err := Load([]string{
		"--config", missing,
		"--influent-plugins", "http",
		"--effluent-plugins", "slog",
	}, envMap(map[string]string{
		"KLAXOFF_INFLUENT_CONFIG_HTTP": "@" + configFile,
	}))
	if err != nil {
		t.Fatal(err)
	}
	if string(cfg.InfluentConfig["http"]) != `{"listen":":9091"}` {
		t.Fatalf("influent_config.http = %s", cfg.InfluentConfig["http"])
	}
}

func TestLoadEnvironDiscoversAdapterConfigNames(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.yaml")
	cfg, _, err := LoadEnviron([]string{
		"--config", missing,
		"--influent-plugins", "http",
		"--effluent-plugins", "slog",
	}, envMap(map[string]string{
		"KLAXOFF_INFLUENT_CONFIG_HTTP": `{"listen":":7070"}`,
	}), []string{"KLAXOFF_INFLUENT_CONFIG_HTTP={\"listen\":\":7070\"}"})
	if err != nil {
		t.Fatal(err)
	}
	if string(cfg.InfluentConfig["http"]) != `{"listen":":7070"}` {
		t.Fatalf("influent_config.http = %s", cfg.InfluentConfig["http"])
	}
}

func TestLoadYAMLOpaqueEffluentConfigAndSetup(t *testing.T) {
	path := writeConfigFile(t, "influent_plugins:\n  - http\neffluent_plugins:\n  - slog\neffluent_config:\n  slog:\n    backoff: 1s\neffluent_setup:\n  slog:\n    targets:\n      stderr:\n        output: stderr\n        format: text\n")

	cfg, _, err := Load([]string{"--config", path}, func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatal(err)
	}
	if string(cfg.EffluentConfig["slog"]) != `{"backoff":"1s"}` {
		t.Fatalf("effluent_config.slog = %s", cfg.EffluentConfig["slog"])
	}
	if string(cfg.EffluentSetup["slog"]) != `{"targets":{"stderr":{"format":"text","output":"stderr"}}}` {
		t.Fatalf("effluent_setup.slog = %s", cfg.EffluentSetup["slog"])
	}
}

func TestOpaqueEffluentConfigEnvAndFlagPrecedence(t *testing.T) {
	path := writeConfigFile(t, "influent_plugins:\n  - http\neffluent_plugins:\n  - slog\neffluent_config:\n  slog:\n    backoff: 1s\neffluent_setup:\n  slog:\n    targets: {}\n")
	setupFile := filepath.Join(t.TempDir(), "setup.json")
	if err := os.WriteFile(setupFile, []byte(`{"targets":{"file":{"output":"/tmp/klaxoff.log","format":"json"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, _, err := Load([]string{"--config", path}, envMap(map[string]string{
		"KLAXOFF_EFFLUENT_CONFIG_SLOG": `{"backoff":"2s"}`,
		"KLAXOFF_EFFLUENT_SETUP_SLOG":  `{"targets":{"stdout":{"output":"stdout","format":"text"}}}`,
	}))
	if err != nil {
		t.Fatal(err)
	}
	if string(cfg.EffluentConfig["slog"]) != `{"backoff":"2s"}` {
		t.Fatalf("env effluent_config.slog = %s", cfg.EffluentConfig["slog"])
	}
	if string(cfg.EffluentSetup["slog"]) != `{"targets":{"stdout":{"output":"stdout","format":"text"}}}` {
		t.Fatalf("env effluent_setup.slog = %s", cfg.EffluentSetup["slog"])
	}

	cfg, _, err = Load([]string{
		"--config", path,
		"--effluent-config", `slog={"backoff":"3s"}`,
		"--effluent-setup", "slog=@" + setupFile,
	}, envMap(map[string]string{
		"KLAXOFF_EFFLUENT_CONFIG_SLOG": `{"backoff":"2s"}`,
		"KLAXOFF_EFFLUENT_SETUP_SLOG":  `{"targets":{"stdout":{"output":"stdout","format":"text"}}}`,
	}))
	if err != nil {
		t.Fatal(err)
	}
	if string(cfg.EffluentConfig["slog"]) != `{"backoff":"3s"}` {
		t.Fatalf("flag effluent_config.slog = %s", cfg.EffluentConfig["slog"])
	}
	if string(cfg.EffluentSetup["slog"]) != `{"targets":{"file":{"output":"/tmp/klaxoff.log","format":"json"}}}` {
		t.Fatalf("flag effluent_setup.slog = %s", cfg.EffluentSetup["slog"])
	}
}

func TestScopedEnvLookupUsesPluginPrefix(t *testing.T) {
	lookup := ScopedInfluentLookup("http", envMap(map[string]string{
		"KLAXOFF_INFLUENT_HTTP_LISTEN": ":9191",
		"KLAXOFF_INFLUENT_CONFIG_HTTP": `{"listen":":8080"}`,
	}))
	got, ok := lookup("LISTEN")
	if !ok || got != ":9191" {
		t.Fatalf("scoped LISTEN = %q ok=%v", got, ok)
	}
	if _, ok := lookup("CONFIG_HTTP"); ok {
		t.Fatal("scoped lookup should not see unscoped config keys")
	}

	effluent := ScopedEffluentLookup("slog", envMap(map[string]string{
		"KLAXOFF_EFFLUENT_SLOG_LEVEL": "debug",
	}))
	got, ok = effluent("level")
	if !ok || got != "debug" {
		t.Fatalf("scoped effluent level = %q ok=%v", got, ok)
	}
}

func TestInvalidOpaqueAdapterJSONFails(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.yaml")
	_, _, err := Load([]string{
		"--config", missing,
		"--influent-plugins", "http",
		"--effluent-plugins", "slog",
	}, envMap(map[string]string{
		"KLAXOFF_INFLUENT_CONFIG_HTTP": "not-json",
	}))
	if err == nil {
		t.Fatal("expected invalid JSON to fail")
	}
}

func TestSupervisionConfigPrecedenceAndValidation(t *testing.T) {
	path := writeConfigFile(t, "influent_plugins:\n  - http\neffluent_plugins:\n  - slog\nsupervision_health_poll_interval: 2s\nsupervision_health_failure_threshold: 4\nsupervision_restart_backoff_initial: 300ms\nsupervision_restart_backoff_max: 6s\nsupervision_dead_after_failures: 11\n")

	cfg, _, err := Load([]string{"--config", path}, envMap(map[string]string{
		"KLAXOFF_SUPERVISION_HEALTH_POLL_INTERVAL":     "3s",
		"KLAXOFF_SUPERVISION_HEALTH_FAILURE_THRESHOLD": "5",
		"KLAXOFF_SUPERVISION_RESTART_BACKOFF_INITIAL":  "400ms",
		"KLAXOFF_SUPERVISION_RESTART_BACKOFF_MAX":      "7s",
		"KLAXOFF_SUPERVISION_DEAD_AFTER_FAILURES":      "12",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SupervisionHealthPollInterval != 3*time.Second || cfg.SupervisionHealthFailureThreshold != 5 {
		t.Fatalf("env supervision = %#v", cfg)
	}

	cfg, _, err = Load([]string{
		"--config", path,
		"--supervision-health-poll-interval", "4s",
		"--supervision-health-failure-threshold", "6",
		"--supervision-restart-backoff-initial", "500ms",
		"--supervision-restart-backoff-max", "8s",
		"--supervision-dead-after-failures", "13",
	}, envMap(map[string]string{
		"KLAXOFF_SUPERVISION_HEALTH_POLL_INTERVAL":     "3s",
		"KLAXOFF_SUPERVISION_HEALTH_FAILURE_THRESHOLD": "5",
		"KLAXOFF_SUPERVISION_RESTART_BACKOFF_INITIAL":  "400ms",
		"KLAXOFF_SUPERVISION_RESTART_BACKOFF_MAX":      "7s",
		"KLAXOFF_SUPERVISION_DEAD_AFTER_FAILURES":      "12",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SupervisionHealthPollInterval != 4*time.Second {
		t.Fatalf("flag poll interval = %s", cfg.SupervisionHealthPollInterval)
	}
	if cfg.SupervisionHealthFailureThreshold != 6 {
		t.Fatalf("flag health threshold = %d", cfg.SupervisionHealthFailureThreshold)
	}
	if cfg.SupervisionRestartBackoffInitial != 500*time.Millisecond {
		t.Fatalf("flag backoff initial = %s", cfg.SupervisionRestartBackoffInitial)
	}
	if cfg.SupervisionRestartBackoffMax != 8*time.Second {
		t.Fatalf("flag backoff max = %s", cfg.SupervisionRestartBackoffMax)
	}
	if cfg.SupervisionDeadAfterFailures != 13 {
		t.Fatalf("flag dead after = %d", cfg.SupervisionDeadAfterFailures)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}

	cfg.InfluentPlugins = []string{"http"}
	cfg.EffluentPlugins = []string{"slog"}
	cfg.SupervisionDeadAfterFailures = 0
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected zero dead-after-failures to fail validation")
	}
	cfg.SupervisionDeadAfterFailures = 10
	cfg.SupervisionHealthPollInterval = -time.Second
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected negative poll interval to fail validation")
	}
}

func TestValidateLogRetentionAndPruneInterval(t *testing.T) {
	cfg := Defaults()
	cfg.InfluentPlugins = []string{"http"}
	cfg.EffluentPlugins = []string{"slog"}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("defaults should validate: %v", err)
	}

	cfg.SetupMessageLogMaxDays = 0
	cfg.SetupMessageLogMaxSize = 0
	cfg.SetupMessageLogPruneIntervalSeconds = 1
	if err := cfg.Validate(); err != nil {
		t.Fatalf("zero day and size limits should be accepted: %v", err)
	}

	cfg.SetupMessageLogMaxDays = MaxMessageLogMaxDays
	if err := cfg.Validate(); err != nil {
		t.Fatalf("max days %d should be accepted: %v", MaxMessageLogMaxDays, err)
	}

	cfg.SetupMessageLogMaxDays = -1
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected negative setup_message_log_max_days to fail validation")
	}
	cfg.SetupMessageLogMaxDays = 30
	cfg.SetupMessageLogMaxSize = -1
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected negative setup_message_log_max_size to fail validation")
	}
	cfg.SetupMessageLogMaxSize = 32 << 20
	cfg.SetupMessageLogMaxDays = MaxMessageLogMaxDays + 1
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected setup_message_log_max_days above 106751 to fail validation")
	}
	cfg.SetupMessageLogMaxDays = 30
	cfg.SetupMessageLogPruneIntervalSeconds = 0
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected prune interval 0 to fail validation")
	}
	cfg.SetupMessageLogPruneIntervalSeconds = -5
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected negative prune interval to fail validation")
	}
}

func TestLoadYAMLPruneIntervalAndZeroRetention(t *testing.T) {
	path := writeConfigFile(t, "influent_plugins:\n  - http\neffluent_plugins:\n  - slog\nsetup_message_log_max_days: 0\nsetup_message_log_max_size: 0\nsetup_message_log_prune_interval_seconds: 12\n")
	cfg, _, err := Load([]string{"--config", path}, func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SetupMessageLogMaxDays != 0 || cfg.SetupMessageLogMaxSize != 0 {
		t.Fatalf("zero retention = days %d size %d", cfg.SetupMessageLogMaxDays, cfg.SetupMessageLogMaxSize)
	}
	if cfg.SetupMessageLogPruneIntervalSeconds != 12 {
		t.Fatalf("prune interval = %d, want 12", cfg.SetupMessageLogPruneIntervalSeconds)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("zero retention YAML should validate: %v", err)
	}
}

func TestLoadAPIListenAndTokenPrecedence(t *testing.T) {
	path := writeConfigFile(t, "influent_plugins:\n  - http\neffluent_plugins:\n  - slog\napi_listen: 127.0.0.1:9000\napi_token: from-file\n")

	cfg, _, err := Load([]string{"--config", path}, func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.APIListen != "127.0.0.1:9000" {
		t.Fatalf("yaml api_listen = %q, want 127.0.0.1:9000", cfg.APIListen)
	}
	if cfg.APIToken != "from-file" {
		t.Fatalf("yaml api_token = %q, want from-file", cfg.APIToken)
	}

	cfg, _, err = Load([]string{"--config", path}, envMap(map[string]string{
		"KLAXOFF_API_LISTEN": "127.0.0.1:9001",
		"KLAXOFF_API_TOKEN":  "from-env",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.APIListen != "127.0.0.1:9001" {
		t.Fatalf("env api_listen = %q, want 127.0.0.1:9001", cfg.APIListen)
	}
	if cfg.APIToken != "from-env" {
		t.Fatalf("env api_token = %q, want from-env", cfg.APIToken)
	}

	cfg, _, err = Load([]string{"--config", path, "--api-listen", "127.0.0.1:9002", "--api-token", "from-flag"}, envMap(map[string]string{
		"KLAXOFF_API_LISTEN": "127.0.0.1:9001",
		"KLAXOFF_API_TOKEN":  "from-env",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.APIListen != "127.0.0.1:9002" {
		t.Fatalf("flag api_listen = %q, want 127.0.0.1:9002", cfg.APIListen)
	}
	if cfg.APIToken != "from-flag" {
		t.Fatalf("flag api_token = %q, want from-flag", cfg.APIToken)
	}
}

func TestLoadEmptyAPIListenDisablesAPI(t *testing.T) {
	path := writeConfigFile(t, "influent_plugins:\n  - http\neffluent_plugins:\n  - slog\napi_listen: \"\"\n")
	cfg, _, err := Load([]string{"--config", path}, func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.APIListen != "" {
		t.Fatalf("yaml empty api_listen = %q, want empty", cfg.APIListen)
	}
	if cfg.APIEnabled() {
		t.Fatal("explicit empty yaml api_listen should disable the API")
	}

	missing := filepath.Join(t.TempDir(), "missing.yaml")
	cfg, _, err = Load([]string{"--config", missing}, envMap(map[string]string{
		"KLAXOFF_API_LISTEN": "",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.APIListen != "" || cfg.APIEnabled() {
		t.Fatalf("empty env api_listen = %q enabled=%v, want disabled", cfg.APIListen, cfg.APIEnabled())
	}

	cfg, _, err = Load([]string{"--config", missing, "--api-listen="}, func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.APIListen != "" || cfg.APIEnabled() {
		t.Fatalf("empty flag api_listen = %q enabled=%v, want disabled", cfg.APIListen, cfg.APIEnabled())
	}

	cfg, _, err = Load([]string{"--config", missing}, func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.APIListen != DefaultAPIListen || !cfg.APIEnabled() {
		t.Fatalf("unset api_listen = %q enabled=%v, want default bind", cfg.APIListen, cfg.APIEnabled())
	}
}

func TestValidateAllowsEmptyAPITokenAndNonLoopbackListen(t *testing.T) {
	cfg := Defaults()
	cfg.InfluentPlugins = []string{"http"}
	cfg.EffluentPlugins = []string{"slog"}
	cfg.APIListen = "0.0.0.0:8082"
	cfg.APIToken = ""
	if err := cfg.Validate(); err != nil {
		t.Fatalf("non-loopback listen with empty token should validate: %v", err)
	}
	cfg.APIListen = ""
	if err := cfg.Validate(); err != nil {
		t.Fatalf("disabled API should validate: %v", err)
	}
}
