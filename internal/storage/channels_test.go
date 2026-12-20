package storage

import "testing"

func TestChannelSettingsBlobAndVersion(t *testing.T) {
	store := openTestStore(t)

	if err := store.SetInfluentChannel(ChannelConfig{
		Name:        "http",
		Settings:    `{"port":8080}`,
		BlobVersion: 2,
	}); err != nil {
		t.Fatalf("SetInfluentChannel: %v", err)
	}
	got, err := store.GetInfluentChannel("http")
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.Settings != `{"port":8080}` || got.BlobVersion != 2 {
		t.Fatalf("GetInfluentChannel = %#v", got)
	}

	if err := store.SaveEffluentChannel(ChannelConfig{
		Name:        "slog",
		Settings:    `{"level":"info"}`,
		BlobVersion: 1,
	}); err != nil {
		t.Fatalf("SaveEffluentChannel: %v", err)
	}
	got, err = store.GetEffluentChannel("slog")
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.Settings != `{"level":"info"}` || got.BlobVersion != 1 {
		t.Fatalf("GetEffluentChannel = %#v", got)
	}

	if err := store.SaveEffluentChannel(ChannelConfig{
		Name:        "slog",
		Settings:    `{"level":"debug"}`,
		BlobVersion: 3,
	}); err != nil {
		t.Fatal(err)
	}
	got, err = store.GetEffluentChannel("slog")
	if err != nil {
		t.Fatal(err)
	}
	if got.Settings != `{"level":"debug"}` || got.BlobVersion != 3 {
		t.Fatalf("updated effluent channel = %#v", got)
	}

	listed, err := store.ListEffluentChannels()
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 || listed[0].Name != "slog" {
		t.Fatalf("ListEffluentChannels = %#v", listed)
	}
}

func TestRetentionSettingsReadAndSave(t *testing.T) {
	store := openTestStore(t)
	got, err := store.GetRetentionSettings()
	if err != nil {
		t.Fatal(err)
	}
	if got.MessageLogMaxDays != DefaultMessageLogMaxDays || got.MessageLogMaxSize != DefaultMessageLogMaxSize {
		t.Fatalf("default retention = %#v", got)
	}

	want := RetentionSettings{MessageLogMaxDays: 7, MessageLogMaxSize: 2048}
	if err := store.SaveRetentionSettings(want); err != nil {
		t.Fatalf("SaveRetentionSettings: %v", err)
	}
	got, err = store.GetRetentionSettings()
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("GetRetentionSettings = %#v, want %#v", got, want)
	}
}
