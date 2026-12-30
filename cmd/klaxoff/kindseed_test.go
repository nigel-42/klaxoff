package main

import (
	"encoding/json"
	"testing"

	"github.com/nigel-42/klaxoff/internal/storage"
)

func seedListen(t *testing.T, store storage.Storage, kindName, listen string) {
	t.Helper()
	settings, err := json.Marshal(map[string]any{"listen": listen})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveKindSettings(storage.KindSettings{Kind: kindName, SettingsVersion: 1, Settings: string(settings), Secrets: "{}"}); err != nil {
		t.Fatal(err)
	}
}

func seedSource(t *testing.T, store storage.Storage, kindName, name, key string) {
	t.Helper()
	secrets, err := json.Marshal(map[string]any{"key": key})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.EnsureKindRow(storage.RowTableSources, kindName, name); err != nil {
		t.Fatal(err)
	}
	row, err := store.GetKindRowByName(storage.RowTableSources, kindName, name)
	if err != nil || row == nil {
		t.Fatalf("source %s/%s: %v", kindName, name, err)
	}
	row.Secrets = string(secrets)
	row.Enabled = true
	if err := store.SaveKindRow(storage.RowTableSources, *row); err != nil {
		t.Fatal(err)
	}
}

func seedAckSource(t *testing.T, store storage.Storage, kindName, name, baseURL string) {
	t.Helper()
	settings, err := json.Marshal(map[string]any{"base_url": baseURL})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.EnsureKindRow(storage.RowTableAckSources, kindName, name); err != nil {
		t.Fatal(err)
	}
	row, err := store.GetKindRowByName(storage.RowTableAckSources, kindName, name)
	if err != nil || row == nil {
		t.Fatalf("ack source %s/%s: %v", kindName, name, err)
	}
	row.Settings = string(settings)
	row.Enabled = true
	if err := store.SaveKindRow(storage.RowTableAckSources, *row); err != nil {
		t.Fatal(err)
	}
}

func seedSlogTarget(t *testing.T, store storage.Storage, name, output, format string, limit int) {
	t.Helper()
	settings := map[string]any{"output": output, "format": format}
	if limit > 0 {
		settings["limit"] = limit
	}
	raw, err := json.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.EnsureKindRow(storage.RowTableTargets, "slog", name); err != nil {
		t.Fatal(err)
	}
	row, err := store.GetKindRowByName(storage.RowTableTargets, "slog", name)
	if err != nil || row == nil {
		t.Fatalf("target slog/%s: %v", name, err)
	}
	row.Settings = string(raw)
	row.Enabled = true
	if err := store.SaveKindRow(storage.RowTableTargets, *row); err != nil {
		t.Fatal(err)
	}
}
