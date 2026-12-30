package reconcile

import (
	"path/filepath"
	"testing"

	"github.com/nigel-42/klaxoff/internal/configsvc"
	"github.com/nigel-42/klaxoff/internal/kind"
	"github.com/nigel-42/klaxoff/internal/storage"
)

type idleKind struct{}

func (idleKind) Name() string                                 { return "idle-kind" }
func (idleKind) Label() string                                { return "Idle" }
func (idleKind) Description() string                          { return "test" }
func (idleKind) Directions() []string                         { return []string{kind.DirectionEffluent} }
func (idleKind) RowTypes() []string                           { return []string{kind.RowTarget} }
func (idleKind) Settings() any                                { return &struct{}{} }
func (idleKind) Row(string) any                               { return &struct{}{} }
func (idleKind) DescribeSettings() map[string]kind.FieldDesc  { return nil }
func (idleKind) DescribeRow(string) map[string]kind.FieldDesc { return nil }
func (idleKind) ValidateSettings(any) []kind.FieldError       { return nil }
func (idleKind) ValidateRow(string, any) []kind.FieldError    { return nil }
func (idleKind) Actions() []kind.Action                       { return nil }

func TestReconcilerStartsIdleWithoutRows(t *testing.T) {
	kind.ResetForTest()
	kind.Register(idleKind{})
	store, err := storage.Open(filepath.Join(t.TempDir(), "klaxoff.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	svc, err := configsvc.New(store, "127.0.0.1:8082")
	if err != nil {
		t.Fatal(err)
	}
	rec := New(svc, nil)
	rec.Reconcile()
	status := rec.Status("idle-kind")
	if status["state"] != "idle" {
		t.Fatalf("status = %#v", status)
	}
}
