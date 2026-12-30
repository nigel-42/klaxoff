// Package httpack is the compiled-in HTTP ack kind.
package httpack

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strings"

	"github.com/nigel-42/klaxoff/internal/core"
	"github.com/nigel-42/klaxoff/internal/influent"
	"github.com/nigel-42/klaxoff/internal/kind"
	"github.com/nigel-42/klaxoff/internal/kinds/shared"
	"github.com/nigel-42/klaxoff/internal/storage"
)

func init() {
	kind.Register(&Kind{})
}

// Kind accepts notices and action links over HTTP.
type Kind struct {
	store  storage.Storage
	lookup func() (sources, acks []kind.Row)
}

func (k *Kind) Name() string  { return "http-ack" }
func (k *Kind) Label() string { return "HTTP ack" }
func (k *Kind) Description() string {
	return "Accept notices and action links over HTTP"
}
func (k *Kind) Directions() []string {
	return []string{kind.DirectionInfluent, kind.DirectionAck}
}
func (k *Kind) RowTypes() []string { return []string{kind.RowSource, kind.RowAckSource} }
func (k *Kind) Settings() any      { return &shared.ListenSettings{Listen: ":8081"} }
func (k *Kind) Row(rowType string) any {
	if rowType == kind.RowAckSource {
		return &shared.AckSourceSettings{}
	}
	return &shared.SourceSettings{}
}
func (k *Kind) DescribeSettings() map[string]kind.FieldDesc {
	return shared.ListenSettings{}.Describe()
}
func (k *Kind) DescribeRow(rowType string) map[string]kind.FieldDesc {
	if rowType == kind.RowAckSource {
		return shared.AckSourceSettings{}.Describe()
	}
	return shared.SourceSettings{}.Describe()
}
func (k *Kind) ValidateSettings(any) []kind.FieldError    { return nil }
func (k *Kind) ValidateRow(string, any) []kind.FieldError { return nil }
func (k *Kind) Actions() []kind.Action {
	return []kind.Action{
		{Name: "rotate_key", Label: "Rotate key", Scope: kind.ScopeItem},
		{Name: "revoke_links", Label: "Revoke action links", Scope: kind.ScopeItem},
	}
}

// Bind records the store and live row lookup.
func (k *Kind) Bind(store storage.Storage, lookup func() (sources, acks []kind.Row)) {
	k.store = store
	k.lookup = lookup
}

func (k *Kind) Start(ctx context.Context, rt kind.Runtime) error {
	listen, _ := rt.Settings["listen"].(string)
	if listen == "" {
		listen = ":8081"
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
	mux.HandleFunc("GET /v1/ack/{token}", func(w http.ResponseWriter, r *http.Request) {
		influent.HandleActionConfirm(w, r, influent.ActionKindAck)
	})
	mux.HandleFunc("GET /v1/resolve/{token}", func(w http.ResponseWriter, r *http.Request) {
		influent.HandleActionConfirm(w, r, influent.ActionKindResolve)
	})
	mux.HandleFunc("POST /v1/ack/{token}", func(w http.ResponseWriter, r *http.Request) {
		influent.HandleActionPOST(w, r, shared.ActionSink(rt.Actions), influent.ActionKindAck)
	})
	mux.HandleFunc("POST /v1/resolve/{token}", func(w http.ResponseWriter, r *http.Request) {
		influent.HandleActionPOST(w, r, shared.ActionSink(rt.Actions), influent.ActionKindResolve)
	})
	return shared.Serve(ctx, ln, mux)
}

func (k *Kind) keys() influent.HTTPRuntimeConfig {
	var sources []kind.Row
	if k.lookup != nil {
		sources, _ = k.lookup()
	}
	return shared.KeysFromRows(sources, true)
}

// FormatAction builds an ack or resolve URL for one ack source.
func (k *Kind) FormatAction(ctx context.Context, req core.ActionFormatRequest) (string, error) {
	var acks []kind.Row
	if k.lookup != nil {
		_, acks = k.lookup()
	}
	for _, row := range acks {
		if row.Name != req.AckSource {
			continue
		}
		base, _ := row.Settings["base_url"].(string)
		base = strings.TrimRight(strings.TrimSpace(base), "/")
		if base == "" {
			return "", fmt.Errorf("ack source %q is missing base_url", req.AckSource)
		}
		return base + "/v1/" + req.Kind + "/" + req.Token, nil
	}
	return "", fmt.Errorf("unknown ack source %q", req.AckSource)
}

func (k *Kind) RunAction(ctx context.Context, name string, row *kind.Row, input map[string]any) kind.ActionResult {
	if name == "revoke_links" {
		if k.store == nil {
			return kind.ActionResult{Message: "store unavailable"}
		}
		if err := k.store.DeleteAllActionTokens(); err != nil {
			return kind.ActionResult{Message: err.Error()}
		}
		return kind.ActionResult{OK: true, Message: "action links revoked"}
	}
	return shared.RotateSourceKey(k.store, storage.RowTableSources, name, row)
}
