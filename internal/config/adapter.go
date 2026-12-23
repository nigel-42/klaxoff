package config

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

const (
	influentConfigEnvPrefix = "KLAXOFF_INFLUENT_CONFIG_"
	influentSetupEnvPrefix  = "KLAXOFF_INFLUENT_SETUP_"
	effluentConfigEnvPrefix = "KLAXOFF_EFFLUENT_CONFIG_"
	effluentSetupEnvPrefix  = "KLAXOFF_EFFLUENT_SETUP_"
)

// namedJSONFlags collects repeatable --influent-config and --influent-setup values.
type namedJSONFlags []string

func (n *namedJSONFlags) String() string {
	if n == nil {
		return ""
	}
	return strings.Join(*n, ",")
}

func (n *namedJSONFlags) Set(value string) error {
	*n = append(*n, value)
	return nil
}

func yamlSubtreeToJSONMap(value any) (map[string]json.RawMessage, error) {
	if value == nil {
		return nil, nil
	}
	entries, ok := asStringMap(value)
	if !ok {
		return nil, fmt.Errorf("must be a map of adapter names")
	}
	out := make(map[string]json.RawMessage, len(entries))
	for name, subtree := range entries {
		converted, err := yamlValueToJSON(subtree)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		raw, err := json.Marshal(converted)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		out[name] = raw
	}
	return out, nil
}

func asStringMap(value any) (map[string]any, bool) {
	switch m := value.(type) {
	case map[string]any:
		return m, true
	case map[any]any:
		out := make(map[string]any, len(m))
		for key, item := range m {
			name, ok := key.(string)
			if !ok {
				return nil, false
			}
			out[name] = item
		}
		return out, true
	default:
		return nil, false
	}
}

func yamlValueToJSON(value any) (any, error) {
	switch v := value.(type) {
	case map[string]any, map[any]any:
		m, ok := asStringMap(v)
		if !ok {
			return nil, fmt.Errorf("map keys must be strings")
		}
		out := make(map[string]any, len(m))
		for key, item := range m {
			converted, err := yamlValueToJSON(item)
			if err != nil {
				return nil, err
			}
			out[key] = converted
		}
		return out, nil
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			converted, err := yamlValueToJSON(item)
			if err != nil {
				return nil, err
			}
			out[i] = converted
		}
		return out, nil
	default:
		return v, nil
	}
}

func applyAdapterEnv(cfg *Config, lookupEnv func(string) (string, bool), environ []string) error {
	if lookupEnv == nil {
		return nil
	}
	for _, name := range influentConfigNames(cfg, environ) {
		if err := applyNamedAdapterEnv(cfg, lookupEnv, influentConfigEnvPrefix, name, true, true); err != nil {
			return err
		}
		if err := applyNamedAdapterEnv(cfg, lookupEnv, influentSetupEnvPrefix, name, false, true); err != nil {
			return err
		}
	}
	for _, name := range effluentConfigNames(cfg, environ) {
		if err := applyNamedAdapterEnv(cfg, lookupEnv, effluentConfigEnvPrefix, name, true, false); err != nil {
			return err
		}
		if err := applyNamedAdapterEnv(cfg, lookupEnv, effluentSetupEnvPrefix, name, false, false); err != nil {
			return err
		}
	}
	return nil
}

func influentConfigNames(cfg *Config, environ []string) []string {
	return adapterConfigNames(cfg.InfluentPlugins, cfg.InfluentConfig, cfg.InfluentSetup, environ, influentConfigEnvPrefix, influentSetupEnvPrefix)
}

func effluentConfigNames(cfg *Config, environ []string) []string {
	return adapterConfigNames(cfg.EffluentPlugins, cfg.EffluentConfig, cfg.EffluentSetup, environ, effluentConfigEnvPrefix, effluentSetupEnvPrefix)
}

func adapterConfigNames(plugins []string, configMap, setupMap map[string]json.RawMessage, environ []string, configPrefix, setupPrefix string) []string {
	seen := map[string]struct{}{}
	var names []string
	add := func(name string) {
		name = strings.TrimSpace(name)
		if name == "" {
			return
		}
		if _, ok := seen[name]; ok {
			return
		}
		seen[name] = struct{}{}
		names = append(names, name)
	}
	for _, name := range plugins {
		add(name)
	}
	for name := range configMap {
		add(name)
	}
	for name := range setupMap {
		add(name)
	}
	for _, item := range environ {
		key, _, ok := strings.Cut(item, "=")
		if !ok {
			continue
		}
		if suffix, found := strings.CutPrefix(key, configPrefix); found {
			add(envNameToPlugin(suffix))
			continue
		}
		if suffix, found := strings.CutPrefix(key, setupPrefix); found {
			add(envNameToPlugin(suffix))
		}
	}
	return names
}

func envNameToPlugin(upper string) string {
	return strings.ToLower(upper)
}

func applyNamedAdapterEnv(cfg *Config, lookupEnv func(string) (string, bool), prefix, name string, launchConfig, influent bool) error {
	key := prefix + EnvName(name)
	value, ok := lookupEnv(key)
	if !ok {
		return nil
	}
	raw, err := parseOpaqueJSON(value)
	if err != nil {
		return fmt.Errorf("invalid %s: %w", key, err)
	}
	storeAdapterBlob(cfg, name, raw, launchConfig, influent)
	return nil
}

func applyAdapterFlags(cfg *Config, parsed parsedFlags) error {
	if err := applyNamedAdapterFlags(cfg, parsed.influentConfig, "--influent-config", true, true); err != nil {
		return err
	}
	if err := applyNamedAdapterFlags(cfg, parsed.influentSetup, "--influent-setup", false, true); err != nil {
		return err
	}
	if err := applyNamedAdapterFlags(cfg, parsed.effluentConfig, "--effluent-config", true, false); err != nil {
		return err
	}
	return applyNamedAdapterFlags(cfg, parsed.effluentSetup, "--effluent-setup", false, false)
}

func applyNamedAdapterFlags(cfg *Config, values namedJSONFlags, flagName string, launchConfig, influent bool) error {
	for _, item := range values {
		name, value, ok := strings.Cut(item, "=")
		name = strings.TrimSpace(name)
		if !ok || name == "" {
			return fmt.Errorf("invalid %s %q, want <name>=<json|@file>", flagName, item)
		}
		raw, err := parseOpaqueJSON(value)
		if err != nil {
			return fmt.Errorf("invalid %s %s: %w", flagName, name, err)
		}
		storeAdapterBlob(cfg, name, raw, launchConfig, influent)
	}
	return nil
}

func storeAdapterBlob(cfg *Config, name string, raw json.RawMessage, launchConfig, influent bool) {
	if influent {
		if launchConfig {
			if cfg.InfluentConfig == nil {
				cfg.InfluentConfig = map[string]json.RawMessage{}
			}
			cfg.InfluentConfig[name] = raw
			return
		}
		if cfg.InfluentSetup == nil {
			cfg.InfluentSetup = map[string]json.RawMessage{}
		}
		cfg.InfluentSetup[name] = raw
		return
	}
	if launchConfig {
		if cfg.EffluentConfig == nil {
			cfg.EffluentConfig = map[string]json.RawMessage{}
		}
		cfg.EffluentConfig[name] = raw
		return
	}
	if cfg.EffluentSetup == nil {
		cfg.EffluentSetup = map[string]json.RawMessage{}
	}
	cfg.EffluentSetup[name] = raw
}

func parseOpaqueJSON(value string) (json.RawMessage, error) {
	value = strings.TrimSpace(value)
	if strings.HasPrefix(value, "@") {
		path := strings.TrimSpace(strings.TrimPrefix(value, "@"))
		if path == "" {
			return nil, fmt.Errorf("file path is empty")
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		value = string(data)
	}
	if !json.Valid([]byte(value)) {
		return nil, fmt.Errorf("value is not valid JSON")
	}
	return json.RawMessage(value), nil
}

// EnvName converts a plugin name to the uppercase token used in environment
// variables. Hyphens become underscores.
func EnvName(name string) string {
	return strings.ToUpper(strings.ReplaceAll(name, "-", "_"))
}

// InfluentConfigEnvKey is KLAXOFF_INFLUENT_CONFIG_<UPPER_NAME>.
func InfluentConfigEnvKey(name string) string {
	return influentConfigEnvPrefix + EnvName(name)
}

// InfluentSetupEnvKey is KLAXOFF_INFLUENT_SETUP_<UPPER_NAME>.
func InfluentSetupEnvKey(name string) string {
	return influentSetupEnvPrefix + EnvName(name)
}

// EffluentConfigEnvKey is KLAXOFF_EFFLUENT_CONFIG_<UPPER_NAME>.
func EffluentConfigEnvKey(name string) string {
	return effluentConfigEnvPrefix + EnvName(name)
}

// EffluentSetupEnvKey is KLAXOFF_EFFLUENT_SETUP_<UPPER_NAME>.
func EffluentSetupEnvKey(name string) string {
	return effluentSetupEnvPrefix + EnvName(name)
}

// ScopedInfluentLookup returns a lookup for KLAXOFF_INFLUENT_<UPPER_NAME>_.
// The adapter asks for a suffix such as LISTEN; core never names adapter
// variables.
func ScopedInfluentLookup(name string, lookupEnv func(string) (string, bool)) func(string) (string, bool) {
	return scopedLookup("KLAXOFF_INFLUENT_"+EnvName(name)+"_", lookupEnv)
}

// ScopedEffluentLookup returns a lookup for KLAXOFF_EFFLUENT_<UPPER_NAME>_.
func ScopedEffluentLookup(name string, lookupEnv func(string) (string, bool)) func(string) (string, bool) {
	return scopedLookup("KLAXOFF_EFFLUENT_"+EnvName(name)+"_", lookupEnv)
}

func scopedLookup(prefix string, lookupEnv func(string) (string, bool)) func(string) (string, bool) {
	return func(key string) (string, bool) {
		if lookupEnv == nil {
			return "", false
		}
		return lookupEnv(prefix + EnvName(key))
	}
}
