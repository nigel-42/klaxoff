package configsvc

import (
	"path/filepath"
	"testing"

	"github.com/nigel-42/klaxoff/internal/kind"
	"github.com/nigel-42/klaxoff/internal/storage"
)

type testKind struct{}

func (testKind) Name() string          { return "test" }
func (testKind) Label() string         { return "Test" }
func (testKind) Description() string   { return "test kind" }
func (testKind) Directions() []string  { return []string{kind.DirectionEffluent} }
func (testKind) RowTypes() []string    { return []string{kind.RowTarget} }
func (testKind) Settings() any         { return &testSettings{} }
func (testKind) Row(string) any        { return &testTarget{} }
func (testKind) DescribeSettings() map[string]kind.FieldDesc {
	return testSettings{}.Describe()
}
func (testKind) DescribeRow(string) map[string]kind.FieldDesc { return testTarget{}.Describe() }
func (testKind) ValidateSettings(any) []kind.FieldError       { return nil }
func (testKind) ValidateRow(string, any) []kind.FieldError    { return nil }
func (testKind) Actions() []kind.Action                       { return nil }

type testSettings struct {
	Listen string `json:"listen" format:"hostport" default:":9"`
}

func (testSettings) Describe() map[string]kind.FieldDesc {
	return map[string]kind.FieldDesc{"listen": {Label: "Listen"}}
}

type testTarget struct {
	Topic string `json:"topic" required:"true"`
	Token string `json:"token" secret:"true"`
}

func (testTarget) Describe() map[string]kind.FieldDesc {
	return map[string]kind.FieldDesc{"topic": {Label: "Topic"}, "token": {Label: "Token"}}
}

func TestCreateRowRedactsAndKeepsSecrets(t *testing.T) {
	kind.ResetForTest()
	kind.Register(testKind{})
	store, err := storage.Open(filepath.Join(t.TempDir(), "klaxoff.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	svc, err := New(store, "127.0.0.1:8082")
	if err != nil {
		t.Fatal(err)
	}
	created, err := svc.CreateRow(storage.RowTableTargets, RowInput{
		Kind: "test", Name: "ops", Settings: map[string]any{"topic": "alerts"}, Secrets: map[string]any{"token": "abc"},
	})
	if err != nil {
		t.Fatal(err)
	}
	pub, err := PublicRow(storage.RowTableTargets, *created)
	if err != nil {
		t.Fatal(err)
	}
	secrets := pub["secrets"].(map[string]any)
	status := secrets["token"].(map[string]any)
	if status["set"] != true {
		t.Fatalf("secrets = %#v", secrets)
	}
	enabled := true
	if _, err := svc.ReplaceRow(storage.RowTableTargets, created.ID, RowInput{
		Kind: "test", Name: "ops", Enabled: &enabled, Settings: map[string]any{"topic": "alerts"},
	}); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetKindRow(storage.RowTableTargets, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	stored, _ := storage.DecodeJSONMap(got.Secrets)
	if stored["token"] != "abc" {
		t.Fatalf("omitted secret = %#v", stored)
	}
}
