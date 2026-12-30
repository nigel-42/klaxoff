// Package httpkind is the compiled-in HTTP influent kind.
package httpkind

import (
	"context"
	"net"
	"net/http"
	"sync"

	"github.com/nigel-42/klaxoff/internal/influent"
	"github.com/nigel-42/klaxoff/internal/kind"
	"github.com/nigel-42/klaxoff/internal/kinds/shared"
	"github.com/nigel-42/klaxoff/internal/storage"
)

func init() {
	kind.Register(&Kind{})
}

// Kind accepts notices over HTTP.
type Kind struct {
	mu     sync.Mutex
	store  storage.Storage
	lookup func() []kind.Row
}

func (k *Kind) Name() string         { return "http" }
func (k *Kind) Label() string        { return "HTTP" }
func (k *Kind) Description() string  { return "Accept notices over HTTP" }
func (k *Kind) Directions() []string { return []string{kind.DirectionInfluent} }
func (k *Kind) RowTypes() []string   { return []string{kind.RowSource} }
func (k *Kind) Settings() any        { return &shared.ListenSettings{Listen: ":8080"} }
func (k *Kind) Row(string) any       { return &shared.SourceSettings{} }
func (k *Kind) DescribeSettings() map[string]kind.FieldDesc {
	return shared.ListenSettings{}.Describe()
}
func (k *Kind) DescribeRow(string) map[string]kind.FieldDesc {
	return shared.SourceSettings{}.Describe()
}
func (k *Kind) ValidateSettings(any) []kind.FieldError    { return nil }
func (k *Kind) ValidateRow(string, any) []kind.FieldError { return nil }
func (k *Kind) Actions() []kind.Action {
	return []kind.Action{{Name: "rotate_key", Label: "Rotate key", Scope: kind.ScopeItem}}
}

// Bind records the store and live source lookup.
func (k *Kind) Bind(store storage.Storage, lookup func() []kind.Row) {
	k.store = store
	k.lookup = lookup
}

func (k *Kind) Start(ctx context.Context, rt kind.Runtime) error {
	listen, _ := rt.Settings["listen"].(string)
	if listen == "" {
		listen = ":8080"
	}
	ln, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", influent.HandleHealthz)
	mux.HandleFunc("POST /v1/notices", func(w http.ResponseWriter, r *http.Request) {
		influent.HandleNoticePOST(w, r, shared.NoticeSink(rt.Sink), k.keys())
	})
	return shared.Serve(ctx, ln, mux)
}

func (k *Kind) keys() influent.HTTPRuntimeConfig {
	var rows []kind.Row
	if k.lookup != nil {
		rows = k.lookup()
	}
	return shared.KeysFromRows(rows, false)
}

func (k *Kind) RunAction(ctx context.Context, name string, row *kind.Row, input map[string]any) kind.ActionResult {
	return shared.RotateSourceKey(k.store, storage.RowTableSources, name, row)
}
