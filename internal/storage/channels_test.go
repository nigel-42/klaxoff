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

func TestTimezoneAndRetentionSettersUpdateStoredValues(t *testing.T) {
	store := openTestStore(t)

	if err := store.SetTimezone("America/New_York"); err != nil {
		t.Fatalf("SetTimezone: %v", err)
	}
	tz, err := store.GetTimezone()
	if err != nil {
		t.Fatal(err)
	}
	if tz != "America/New_York" {
		t.Fatalf("GetTimezone = %q, want America/New_York", tz)
	}

	if err := store.SetMessageLogMaxDays(9); err != nil {
		t.Fatalf("SetMessageLogMaxDays: %v", err)
	}
	if err := store.SetMessageLogMaxSize(1234); err != nil {
		t.Fatalf("SetMessageLogMaxSize: %v", err)
	}
	got, err := store.GetRetentionSettings()
	if err != nil {
		t.Fatal(err)
	}
	if got.MessageLogMaxDays != 9 || got.MessageLogMaxSize != 1234 {
		t.Fatalf("stored retention = %#v, want days 9 size 1234", got)
	}
}

func TestSeedSetupIfEmptyWritesOnlyOnEmptyDatabase(t *testing.T) {
	path := t.TempDir() + "/klaxoff.db"
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	empty, err := store.Empty()
	if err != nil {
		t.Fatal(err)
	}
	if !empty {
		t.Fatal("newly created database should be empty")
	}
	if err := store.SeedSetupIfEmpty(SetupValues{
		Timezone:          "Europe/Paris",
		MessageLogMaxDays: 11,
		MessageLogMaxSize: 2222,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	store, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	empty, err = store.Empty()
	if err != nil {
		t.Fatal(err)
	}
	if empty {
		t.Fatal("existing database should not be empty")
	}
	if err := store.SeedSetupIfEmpty(SetupValues{
		Timezone:          "Asia/Tokyo",
		MessageLogMaxDays: 3,
		MessageLogMaxSize: 99,
	}); err != nil {
		t.Fatal(err)
	}
	tz, err := store.GetTimezone()
	if err != nil {
		t.Fatal(err)
	}
	if tz != "Europe/Paris" {
		t.Fatalf("timezone = %q, want seeded Europe/Paris", tz)
	}
	got, err := store.GetRetentionSettings()
	if err != nil {
		t.Fatal(err)
	}
	if got.MessageLogMaxDays != 11 || got.MessageLogMaxSize != 2222 {
		t.Fatalf("retention = %#v, want seeded values", got)
	}
}
