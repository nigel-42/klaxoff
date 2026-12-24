package storage

import "testing"

func TestAdapterConfigBlobAndVersion(t *testing.T) {
	store := openTestStore(t)

	if err := store.SaveInfluentAdapterConfig(AdapterConfig{
		Name:        "http",
		Settings:    `{"port":8080}`,
		BlobVersion: 2,
	}); err != nil {
		t.Fatalf("SaveInfluentAdapterConfig: %v", err)
	}
	got, err := store.GetInfluentAdapterConfig("http")
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.Settings != `{"port":8080}` || got.BlobVersion != 2 {
		t.Fatalf("GetInfluentAdapterConfig = %#v", got)
	}

	if err := store.SaveEffluentAdapterConfig(AdapterConfig{
		Name:        "slog",
		Settings:    `{"level":"info"}`,
		BlobVersion: 1,
	}); err != nil {
		t.Fatalf("SaveEffluentAdapterConfig: %v", err)
	}
	got, err = store.GetEffluentAdapterConfig("slog")
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.Settings != `{"level":"info"}` || got.BlobVersion != 1 {
		t.Fatalf("GetEffluentAdapterConfig = %#v", got)
	}

	if err := store.SaveEffluentAdapterConfig(AdapterConfig{
		Name:        "slog",
		Settings:    `{"level":"debug"}`,
		BlobVersion: 3,
	}); err != nil {
		t.Fatal(err)
	}
	got, err = store.GetEffluentAdapterConfig("slog")
	if err != nil {
		t.Fatal(err)
	}
	if got.Settings != `{"level":"debug"}` || got.BlobVersion != 3 {
		t.Fatalf("updated effluent adapter config = %#v", got)
	}

	listed, err := store.ListEffluentAdapterConfig()
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 || listed[0].Name != "slog" {
		t.Fatalf("ListEffluentAdapterConfig = %#v", listed)
	}

	influent, err := store.ListInfluentAdapterConfig()
	if err != nil {
		t.Fatal(err)
	}
	if len(influent) != 1 || influent[0].Name != "http" {
		t.Fatalf("ListInfluentAdapterConfig = %#v", influent)
	}
}

func TestAdapterConfigTablesUseRenamedSchemaNames(t *testing.T) {
	store := openTestStore(t)

	for _, name := range []string{"influent_adapter_config", "effluent_adapter_config"} {
		exists, err := tableExists(store.db, name)
		if err != nil {
			t.Fatal(err)
		}
		if !exists {
			t.Fatalf("missing table %s", name)
		}
	}
	for _, name := range []string{"influent_channels", "effluent_channels"} {
		exists, err := tableExists(store.db, name)
		if err != nil {
			t.Fatal(err)
		}
		if exists {
			t.Fatalf("legacy table %s is still present", name)
		}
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

	if err := store.SetMessageLogPruneIntervalSeconds(45); err != nil {
		t.Fatalf("SetMessageLogPruneIntervalSeconds: %v", err)
	}
	interval, err := store.GetMessageLogPruneIntervalSeconds()
	if err != nil {
		t.Fatal(err)
	}
	if interval != 45 {
		t.Fatalf("stored prune interval = %d, want 45", interval)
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
		Timezone:                       "Europe/Paris",
		MessageLogMaxDays:              11,
		MessageLogMaxSize:              2222,
		MessageLogPruneIntervalSeconds: 120,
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
		Timezone:                       "Asia/Tokyo",
		MessageLogMaxDays:              3,
		MessageLogMaxSize:              99,
		MessageLogPruneIntervalSeconds: 30,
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
	interval, err := store.GetMessageLogPruneIntervalSeconds()
	if err != nil {
		t.Fatal(err)
	}
	if interval != 120 {
		t.Fatalf("prune interval = %d, want seeded 120", interval)
	}
}

func TestPruneIntervalDefaultsWhenUnset(t *testing.T) {
	store := openTestStore(t)
	got, err := store.GetMessageLogPruneIntervalSeconds()
	if err != nil {
		t.Fatal(err)
	}
	if got != DefaultMessageLogPruneIntervalSeconds {
		t.Fatalf("unset prune interval = %d, want %d", got, DefaultMessageLogPruneIntervalSeconds)
	}
}

func TestExistingDatabaseDoesNotSeedMissingPruneInterval(t *testing.T) {
	path := t.TempDir() + "/klaxoff.db"
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SeedSetupIfEmpty(SetupValues{
		Timezone:                       "UTC",
		MessageLogMaxDays:              30,
		MessageLogMaxSize:              DefaultMessageLogMaxSize,
		MessageLogPruneIntervalSeconds: 3600,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.deleteSetting(settingMessageLogPruneInterval); err != nil {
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
	if err := store.SeedSetupIfEmpty(SetupValues{
		Timezone:                       "UTC",
		MessageLogMaxDays:              7,
		MessageLogMaxSize:              99,
		MessageLogPruneIntervalSeconds: 15,
	}); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetMessageLogPruneIntervalSeconds()
	if err != nil {
		t.Fatal(err)
	}
	if got != DefaultMessageLogPruneIntervalSeconds {
		t.Fatalf("existing database prune interval = %d, want default %d", got, DefaultMessageLogPruneIntervalSeconds)
	}
	if err := store.SetMessageLogPruneIntervalSeconds(20); err != nil {
		t.Fatal(err)
	}
	got, err = store.GetMessageLogPruneIntervalSeconds()
	if err != nil {
		t.Fatal(err)
	}
	if got != 20 {
		t.Fatalf("re-read prune interval = %d, want 20", got)
	}
}

func TestRetentionAndPruneIntervalSaveValidation(t *testing.T) {
	store := openTestStore(t)

	if err := store.SaveRetentionSettings(RetentionSettings{MessageLogMaxDays: 0, MessageLogMaxSize: 0}); err != nil {
		t.Fatalf("zero day and size limits should be accepted: %v", err)
	}
	if err := store.SetMessageLogMaxDays(0); err != nil {
		t.Fatalf("SetMessageLogMaxDays(0): %v", err)
	}
	if err := store.SetMessageLogMaxSize(0); err != nil {
		t.Fatalf("SetMessageLogMaxSize(0): %v", err)
	}
	if err := store.SetMessageLogMaxDays(MaxMessageLogMaxDays); err != nil {
		t.Fatalf("SetMessageLogMaxDays(%d): %v", MaxMessageLogMaxDays, err)
	}

	if err := store.SaveRetentionSettings(RetentionSettings{MessageLogMaxDays: -1, MessageLogMaxSize: 1}); err == nil {
		t.Fatal("expected negative max days to fail SaveRetentionSettings")
	}
	if err := store.SaveRetentionSettings(RetentionSettings{MessageLogMaxDays: 1, MessageLogMaxSize: -1}); err == nil {
		t.Fatal("expected negative max size to fail SaveRetentionSettings")
	}
	if err := store.SaveRetentionSettings(RetentionSettings{MessageLogMaxDays: MaxMessageLogMaxDays + 1, MessageLogMaxSize: 1}); err == nil {
		t.Fatal("expected max days above 106751 to fail SaveRetentionSettings")
	}
	if err := store.SetMessageLogMaxDays(-1); err == nil {
		t.Fatal("expected negative max days to fail SetMessageLogMaxDays")
	}
	if err := store.SetMessageLogMaxDays(MaxMessageLogMaxDays + 1); err == nil {
		t.Fatal("expected max days above 106751 to fail SetMessageLogMaxDays")
	}
	if err := store.SetMessageLogMaxSize(-1); err == nil {
		t.Fatal("expected negative max size to fail SetMessageLogMaxSize")
	}
	if err := store.SetMessageLogPruneIntervalSeconds(0); err == nil {
		t.Fatal("expected prune interval 0 to fail")
	}
	if err := store.SetMessageLogPruneIntervalSeconds(-1); err == nil {
		t.Fatal("expected negative prune interval to fail")
	}
	if err := store.SetMessageLogPruneIntervalSeconds(1); err != nil {
		t.Fatalf("prune interval 1 should be accepted: %v", err)
	}

	got, err := store.GetRetentionSettings()
	if err != nil {
		t.Fatal(err)
	}
	if got.MessageLogMaxDays != MaxMessageLogMaxDays || got.MessageLogMaxSize != 0 {
		t.Fatalf("rejected saves changed stored retention to %#v", got)
	}
}
