package config

import (
	"fmt"
	"strings"
)

const legacyLaunchHint = "use kinds, targets, sources, and ack_sources instead"

var legacyConfigKeys = []string{
	"influent_config",
	"influent_setup",
	"effluent_config",
	"effluent_setup",
	"influent_plugins",
	"effluent_plugins",
}

var legacyFlags = []string{
	"influent-config",
	"influent-setup",
	"effluent-config",
	"effluent-setup",
	"influent-plugins",
	"effluent-plugins",
}

func legacyLaunchError(key string) error {
	return fmt.Errorf("%s is no longer supported; %s", key, legacyLaunchHint)
}

func rejectLegacyConfigKeys(raw map[string]any) error {
	for _, key := range legacyConfigKeys {
		if _, ok := raw[key]; ok {
			return legacyLaunchError(key)
		}
	}
	return nil
}

func rejectLegacyLaunch(args []string, lookupEnv func(string) (string, bool), environ []string) error {
	for _, arg := range args {
		name := strings.TrimLeft(arg, "-")
		if i := strings.IndexByte(name, '='); i >= 0 {
			name = name[:i]
		}
		for _, flagName := range legacyFlags {
			if name == flagName {
				return legacyLaunchError("--" + flagName)
			}
		}
	}
	if lookupEnv != nil {
		for _, key := range []string{"KLAXOFF_INFLUENT_PLUGINS", "KLAXOFF_EFFLUENT_PLUGINS"} {
			if _, ok := lookupEnv(key); ok {
				return legacyLaunchError(key)
			}
		}
	}
	for _, item := range environ {
		key, _, _ := strings.Cut(item, "=")
		if legacyEnvKey(key) {
			return legacyLaunchError(key)
		}
	}
	return nil
}

func legacyEnvKey(key string) bool {
	switch {
	case key == "KLAXOFF_INFLUENT_PLUGINS", key == "KLAXOFF_EFFLUENT_PLUGINS":
		return true
	case strings.HasPrefix(key, "KLAXOFF_INFLUENT_"), strings.HasPrefix(key, "KLAXOFF_EFFLUENT_"):
		return true
	default:
		return false
	}
}
