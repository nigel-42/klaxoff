package main

import (
	"context"
	"log/slog"

	"github.com/nigel-42/klaxoff/internal/config"
	"github.com/nigel-42/klaxoff/internal/core"
	"github.com/nigel-42/klaxoff/internal/effluent"
	"github.com/nigel-42/klaxoff/internal/influent"
	"github.com/nigel-42/klaxoff/internal/supervise"
)

// Supervisor is the shared adapter supervisor used for influent adapters.
type Supervisor = supervise.Supervisor

func newSupervisor(cfg config.Config, handler influent.Sink, logger *slog.Logger) *Supervisor {
	return supervise.New(cfg, handler, logger)
}

func influentItem(item preparedAdapter, sink influent.Sink) supervise.Item {
	opts := item.opts
	opts.Sink = sink
	return supervise.Item{
		Name:      item.name,
		Direction: core.DirectionInfluent,
		Factory: func() supervise.Adapter {
			return item.factory()
		},
		Prepare: func(ctx context.Context, adapter supervise.Adapter) error {
			live := adapter.(influent.Adapter)
			if err := live.Prepare(ctx, opts); err != nil {
				return err
			}
			if handler, ok := sink.(*core.Handler); ok {
				if user, ok := live.(influent.UserActionAdapter); ok {
					handler.SetInfluentAdapter(item.name, user)
				} else {
					handler.SetInfluentAdapter(item.name, nil)
				}
			}
			return nil
		},
		Adapter: item.adapter,
	}
}

func effluentItem(item preparedEffluent, handler *core.Handler) supervise.Item {
	opts := item.opts
	return supervise.Item{
		Name:      item.name,
		Direction: core.DirectionEffluent,
		Factory: func() supervise.Adapter {
			return item.factory()
		},
		Prepare: func(ctx context.Context, adapter supervise.Adapter) error {
			live := adapter.(effluent.Adapter)
			if err := live.Prepare(ctx, opts); err != nil {
				return err
			}
			if handler != nil {
				handler.SetEffluentAdapter(item.name, live)
			}
			return nil
		},
		Adapter: item.adapter,
	}
}
