package main

import (
	"context"

	"github.com/nigel-42/klaxoff/internal/configsvc"
	"github.com/nigel-42/klaxoff/internal/core"
	"github.com/nigel-42/klaxoff/internal/kind"
	"github.com/nigel-42/klaxoff/internal/kinds/discord"
	httpkind "github.com/nigel-42/klaxoff/internal/kinds/http"
	"github.com/nigel-42/klaxoff/internal/kinds/httpack"
	"github.com/nigel-42/klaxoff/internal/kinds/ntfy"
	"github.com/nigel-42/klaxoff/internal/kinds/shared"
	"github.com/nigel-42/klaxoff/internal/kinds/slog"
	smtpkind "github.com/nigel-42/klaxoff/internal/kinds/smtp"
	"github.com/nigel-42/klaxoff/internal/storage"
)

func bindKinds(store storage.Storage, svc *configsvc.Service, handler *core.Handler) {
	lookup := func(kindName string) func(string) (kind.Row, bool) {
		return func(name string) (kind.Row, bool) {
			for _, row := range svc.Snapshot().Targets {
				if row.Kind == kindName && row.Name == name {
					settings, _ := storage.DecodeJSONMap(row.Settings)
					secrets, _ := storage.DecodeJSONMap(row.Secrets)
					return kind.Row{ID: row.ID, Kind: row.Kind, Name: row.Name, Enabled: row.Enabled, Settings: settings, Secrets: secrets}, true
				}
			}
			return kind.Row{}, false
		}
	}
	for _, k := range kind.All() {
		switch item := k.(type) {
		case *slog.Kind:
			item.BindStore(store)
			handler.SetEffluentAdapter("slog", shared.KindAdapter{Kind: item, Lookup: lookup("slog")})
		case *ntfy.Kind:
			item.BindStore(store)
			handler.SetEffluentAdapter("ntfy", shared.KindAdapter{Kind: item, Lookup: lookup("ntfy")})
		case *discord.Kind:
			item.BindStore(store)
			handler.SetEffluentAdapter("discord", shared.KindAdapter{Kind: item, Lookup: lookup("discord")})
		case *smtpkind.Kind:
			item.Bind(store, func() (map[string]any, map[string]any, error) {
				stored, ok := svc.Snapshot().Settings["smtp"]
				if !ok {
					return map[string]any{}, map[string]any{}, nil
				}
				settings, _ := storage.DecodeJSONMap(stored.Settings)
				secrets, _ := storage.DecodeJSONMap(stored.Secrets)
				return settings, secrets, nil
			})
			handler.SetEffluentAdapter("smtp", shared.KindAdapter{Kind: item, Lookup: lookup("smtp")})
		case *httpkind.Kind:
			item.Bind(store, func() []kind.Row { return rowsOf(svc, "http", false) })
		case *httpack.Kind:
			item.Bind(store, func() ([]kind.Row, []kind.Row) {
				return rowsOf(svc, "http-ack", false), rowsOf(svc, "http-ack", true)
			})
			handler.SetInfluentAdapter("http-ack", item)
		}
	}
}

func rowsOf(svc *configsvc.Service, kindName string, acks bool) []kind.Row {
	snap := svc.Snapshot()
	src := snap.Sources
	if acks {
		src = snap.Acks
	}
	var out []kind.Row
	for _, row := range src {
		if row.Kind != kindName {
			continue
		}
		settings, _ := storage.DecodeJSONMap(row.Settings)
		secrets, _ := storage.DecodeJSONMap(row.Secrets)
		out = append(out, kind.Row{ID: row.ID, Kind: row.Kind, Name: row.Name, Enabled: row.Enabled, Settings: settings, Secrets: secrets})
	}
	return out
}

type noticeSink struct{ h *core.Handler }

func (s noticeSink) Submit(ctx context.Context, notice any) error {
	n, ok := notice.(core.Notice)
	if !ok {
		return core.Invalid("invalid notice")
	}
	return s.h.Submit(ctx, n)
}

type actionSink struct{ h *core.Handler }

func (s actionSink) SubmitAction(ctx context.Context, action any) error {
	a, ok := action.(core.UserAction)
	if !ok {
		return core.Invalid("invalid action")
	}
	return s.h.SubmitAction(ctx, a)
}
