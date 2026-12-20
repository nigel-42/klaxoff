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
