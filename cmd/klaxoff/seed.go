package main

import (
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/nigel-42/klaxoff/internal/config"
	"github.com/nigel-42/klaxoff/internal/configsvc"
	"github.com/nigel-42/klaxoff/internal/kind"
	"github.com/nigel-42/klaxoff/internal/storage"
)

var envRef = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)

func seedFromConfig(cfg config.Config, store storage.Storage, svc *configsvc.Service, lookupEnv func(string) (string, bool)) error {
	for name, seed := range cfg.Kinds {
		if _, ok := kind.Lookup(name); !ok {
			return fmt.Errorf("unknown kind %q", name)
		}
		existing, err := store.GetKindSettings(name)
		if err != nil {
			return err
		}
		if existing != nil {
			continue
		}
		secrets, err := expandSecrets(seed.Secrets, lookupEnv)
		if err != nil {
			return fmt.Errorf("kinds.%s: %w", name, err)
		}
		if err := svc.PutKindSettings(name, seed.Settings, secrets); err != nil {
			return fmt.Errorf("kinds.%s: %w", name, err)
		}
	}
	if err := seedRows(svc, store, storage.RowTableTargets, cfg.Targets, lookupEnv); err != nil {
		return err
	}
	if err := seedRows(svc, store, storage.RowTableSources, cfg.Sources, lookupEnv); err != nil {
		return err
	}
	return seedRows(svc, store, storage.RowTableAckSources, cfg.AckSources, lookupEnv)
}

func seedRows(svc *configsvc.Service, store storage.Storage, table string, rows []config.RowSeed, lookupEnv func(string) (string, bool)) error {
	for _, row := range rows {
		if _, ok := kind.Lookup(row.Kind); !ok {
			return fmt.Errorf("unknown kind %q", row.Kind)
		}
		existing, err := store.GetKindRowByName(table, row.Kind, row.Name)
		if err != nil {
			return err
		}
		if existing != nil {
			continue
		}
		secrets, err := expandSecrets(row.Secrets, lookupEnv)
		if err != nil {
			return fmt.Errorf("%s %s/%s: %w", table, row.Kind, row.Name, err)
		}
		if _, err := svc.CreateRow(table, configsvc.RowInput{
			Kind: row.Kind, Name: row.Name, Enabled: row.Enabled, Settings: row.Settings, Secrets: secrets,
		}); err != nil {
			return fmt.Errorf("%s %s/%s: %w", table, row.Kind, row.Name, err)
		}
	}
	return nil
}

func expandSecrets(secrets map[string]any, lookupEnv func(string) (string, bool)) (map[string]any, error) {
	if len(secrets) == 0 {
		return secrets, nil
	}
	out := map[string]any{}
	for key, value := range secrets {
		text, ok := value.(string)
		if !ok {
			out[key] = value
			continue
		}
		expanded, err := expandEnv(text, lookupEnv)
		if err != nil {
			return nil, err
		}
		out[key] = expanded
	}
	return out, nil
}

func expandEnv(value string, lookupEnv func(string) (string, bool)) (string, error) {
	var missing string
	out := envRef.ReplaceAllStringFunc(value, func(match string) string {
		name := envRef.FindStringSubmatch(match)[1]
		if lookupEnv != nil {
			if got, ok := lookupEnv(name); ok {
				return got
			}
		}
		if got, ok := os.LookupEnv(name); ok {
			return got
		}
		missing = name
		return match
	})
	if missing != "" {
		return "", fmt.Errorf("environment variable %s is not set", missing)
	}
	return out, nil
}

func splitKindName(value, fallbackKind, fallbackName string) (string, string) {
	if kindName, name, ok := strings.Cut(value, "/"); ok {
		return kindName, name
	}
	return fallbackKind, fallbackName
}
