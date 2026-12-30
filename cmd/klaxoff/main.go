package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"sync"
	"syscall"

	"github.com/nigel-42/klaxoff/internal/adaptercli"
	"github.com/nigel-42/klaxoff/internal/api"
	"github.com/nigel-42/klaxoff/internal/config"
	"github.com/nigel-42/klaxoff/internal/configsvc"
	"github.com/nigel-42/klaxoff/internal/core"
	"github.com/nigel-42/klaxoff/internal/effluent"
	"github.com/nigel-42/klaxoff/internal/influent"
	_ "github.com/nigel-42/klaxoff/internal/kinds/http"
	_ "github.com/nigel-42/klaxoff/internal/kinds/httpack"
	_ "github.com/nigel-42/klaxoff/internal/kinds/ntfy"
	_ "github.com/nigel-42/klaxoff/internal/kinds/slog"
	"github.com/nigel-42/klaxoff/internal/reconcile"
	"github.com/nigel-42/klaxoff/internal/storage"
	"github.com/nigel-42/klaxoff/internal/supervise"
	"github.com/nigel-42/klaxoff/internal/version"
)

var stdout io.Writer = os.Stdout

func main() {
	os.Exit(run(os.Args[1:], os.LookupEnv, os.Environ(), os.Stderr))
}

func run(args []string, lookupEnv func(string) (string, bool), environ []string, stderr io.Writer) int {
	if code, handled := dispatchAdapterCLI(args, stdout, stderr); handled {
		return code
	}
	if len(args) > 0 && args[0] == "healthcheck" {
		return runHealthcheck(args[1:], lookupEnv, environ, stderr)
	}
	if len(args) > 0 && args[0] == "version" {
		return runVersion(stdout)
	}

	cfg, _, err := config.LoadEnviron(args, lookupEnv, environ)
	if err != nil {
		fmt.Fprintf(stderr, "klaxoff: %v\n", err)
		return 1
	}
	if err := cfg.Validate(); err != nil {
		fmt.Fprintf(stderr, "klaxoff: %v\n", err)
		return 1
	}

	level, err := config.SlogLevel(cfg.LogLevel)
	if err != nil {
		fmt.Fprintf(stderr, "klaxoff: %v\n", err)
		return 1
	}

	logger := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: level}))
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	info := version.Current()
	logger.Info("klaxoff starting", "version", info.Version, "commit", info.Commit, "build_time", info.BuildTime)

	store, err := storage.Open(cfg.DatabasePath)
	if err != nil {
		fmt.Fprintf(stderr, "klaxoff: %v\n", err)
		logger.Error("storage startup failed", "err", err)
		return 1
	}
	defer store.Close()

	if err := store.SeedSetupIfEmpty(storage.SetupValues{
		Timezone:                       cfg.SetupTimezone,
		MessageLogMaxDays:              cfg.SetupMessageLogMaxDays,
		MessageLogMaxSize:              cfg.SetupMessageLogMaxSize,
		MessageLogPruneIntervalSeconds: cfg.SetupMessageLogPruneIntervalSeconds,
	}); err != nil {
		fmt.Fprintf(stderr, "klaxoff: %v\n", err)
		logger.Error("storage setup failed", "err", err)
		return 1
	}
	svc, err := configsvc.New(store, cfg.APIListen)
	if err != nil {
		fmt.Fprintf(stderr, "klaxoff: %v\n", err)
		return 1
	}
	if err := seedFromConfig(cfg, store, svc, lookupEnv); err != nil {
		fmt.Fprintf(stderr, "klaxoff: %v\n", err)
		logger.Error("kind seed failed", "err", err)
		return 1
	}
	if err := store.SeedTopicsIfMissing(topicSeedsFromConfig(cfg)); err != nil {
		fmt.Fprintf(stderr, "klaxoff: %v\n", err)
		logger.Error("topic seed failed", "err", err)
		return 1
	}

	if err := serve(ctx, cfg, store, logger, influent.CompiledRegistry(), lookupEnv); err != nil {
		if ctx.Err() != nil {
			logger.Info("klaxoff shutting down")
			return 0
		}
		fmt.Fprintf(stderr, "klaxoff: %v\n", err)
		logger.Error("klaxoff run failed", "err", err)
		return 1
	}

	logger.Info("klaxoff shutting down")
	return 0
}

func dispatchAdapterCLI(args []string, stdout, stderr io.Writer) (int, bool) {
	if len(args) < 3 || !adaptercli.IsDirection(args[0]) {
		return 0, false
	}
	fn, ok := adaptercli.Lookup(args[0], args[1], args[2])
	if !ok {
		fmt.Fprintf(stderr, "klaxoff: unknown %s adapter command %s %s\n", args[0], args[1], args[2])
		return 1, true
	}
	return fn(args[3:], stdout, stderr), true
}

type preparedAdapter struct {
	name    string
	factory func() influent.Adapter
	opts    influent.Options
	adapter influent.Adapter
}

type preparedEffluent struct {
	name    string
	factory func() effluent.Adapter
	opts    effluent.Options
	adapter effluent.Adapter
}

func serve(ctx context.Context, cfg config.Config, store storage.Storage, logger *slog.Logger, registry *influent.Registry, lookupEnv func(string) (string, bool)) error {
	svc, err := configsvc.New(store, cfg.APIListen)
	if err != nil {
		return err
	}
	handler := &core.Handler{
		Store:                            store,
		Logger:                           logger,
		SendConcurrency:                  cfg.SendConcurrencyCap,
		SupervisionRestartBackoffInitial: cfg.SupervisionRestartBackoffInitial,
		SupervisionRestartBackoffMax:     cfg.SupervisionRestartBackoffMax,
		SupervisionDeadAfterFailures:     cfg.SupervisionDeadAfterFailures,
	}
	bindKinds(store, svc, handler)
	rec := reconcile.New(svc, logger)
	rec.Sink = noticeSink{handler}
	rec.Actions = actionSink{handler}
	svc.OnWrite(rec.Reconcile)
	rec.Start(ctx)
	apiServer := api.New(api.Options{
		Config:     cfg,
		Handler:    handler,
		Store:      store,
		ConfigSvc:  svc,
		Reconciler: rec,
		Logger:     logger,
	})
	stop := func() {}
	if len(cfg.InfluentPlugins) > 0 || len(cfg.EffluentPlugins) > 0 {
		supervisor, supervisorStop, err := startSupervisor(ctx, cfg, store, logger, registry, lookupEnv, handler)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		stop = supervisorStop
		apiServer.SetSupervisor(supervisor)
	}
	if cfg.APIEnabled() {
		if err := apiServer.Bind(); err != nil {
			stop()
			return err
		}
	}
	loopDone := make(chan struct{})
	go func() {
		defer close(loopDone)
		handler.RunDueMessageLoop(ctx)
	}()
	pruneDone := make(chan struct{})
	go func() {
		defer close(pruneDone)
		handler.RunLogPruner(ctx)
	}()
	apiDone := make(chan struct{})
	go func() {
		defer close(apiDone)
		if err := apiServer.Serve(ctx); err != nil {
			logger.Error("config API stopped", "err", err)
		}
	}()
	<-ctx.Done()
	stop()
	<-apiDone
	<-loopDone
	<-pruneDone
	return nil
}

func startSupervisor(ctx context.Context, cfg config.Config, store storage.Storage, logger *slog.Logger, registry *influent.Registry, lookupEnv func(string) (string, bool), sink influent.Sink) (*Supervisor, func(), error) {
	handlerSink := sink
	if handlerSink == nil {
		handlerSink = &core.Handler{Store: store, Logger: logger}
	}
	handler, _ := handlerSink.(*core.Handler)

	prepared, err := prepareAdapters(ctx, cfg, store, registry, lookupEnv, handlerSink)
	if err != nil {
		return nil, nil, err
	}
	preparedOut, err := prepareEffluentAdapters(ctx, cfg, store, effluent.CompiledRegistry(), lookupEnv, handler)
	if err != nil {
		return nil, nil, err
	}

	supervisor := newSupervisor(cfg, handlerSink, logger)
	runCtx, cancel := context.WithCancel(ctx)

	var wg sync.WaitGroup
	for _, item := range prepared {
		logger.Info("starting influent adapter", "name", item.name)
		supervised := supervisor.Add(influentItem(item, handlerSink))
		wg.Add(1)
		go func(supervised *supervise.Handle, name string) {
			defer wg.Done()
			supervisor.Run(runCtx, supervised)
			logger.Info("stopped influent adapter", "name", name)
		}(supervised, item.name)
	}
	for _, item := range preparedOut {
		logger.Info("starting effluent adapter", "name", item.name)
		supervised := supervisor.Add(effluentItem(item, handler))
		wg.Add(1)
		go func(supervised *supervise.Handle, name string) {
			defer wg.Done()
			supervisor.Run(runCtx, supervised)
			logger.Info("stopped effluent adapter", "name", name)
		}(supervised, item.name)
	}

	stop := func() {
		cancel()
		wg.Wait()
	}
	return supervisor, stop, nil
}

func prepareAdapters(ctx context.Context, cfg config.Config, store storage.Storage, registry *influent.Registry, lookupEnv func(string) (string, bool), sink influent.Sink) ([]preparedAdapter, error) {
	seen := map[string]struct{}{}
	out := make([]preparedAdapter, 0, len(cfg.InfluentPlugins))
	for _, name := range cfg.InfluentPlugins {
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		factory, ok := registry.Lookup(name)
		if !ok {
			return nil, fmt.Errorf("unknown influent plugin %q", name)
		}
		opts := influent.Options{
			Config:             cfg.InfluentConfig[name],
			Setup:              cfg.InfluentSetup[name],
			LookupEnv:          config.ScopedInfluentLookup(name, lookupEnv),
			Store:              store,
			Sink:               sink,
			SourcePublisher:    sourcePublisherFor(sink, store, name),
			ActionSink:         actionSinkFor(sink),
			AckSourcePublisher: ackSourcePublisherFor(sink, store, name),
		}
		adapter := factory()
		if err := adapter.Prepare(ctx, opts); err != nil {
			return nil, fmt.Errorf("influent adapter %s: %w", name, err)
		}
		if handler, ok := sink.(*core.Handler); ok {
			if user, ok := adapter.(influent.UserActionAdapter); ok {
				handler.SetInfluentAdapter(name, user)
			}
		}
		out = append(out, preparedAdapter{name: name, factory: factory, opts: opts, adapter: adapter})
	}
	return out, nil
}

func sourcePublisherFor(sink influent.Sink, store storage.Storage, adapter string) influent.SourcePublisher {
	if handler, ok := sink.(*core.Handler); ok {
		return core.BoundSourcePublisher{Handler: handler, Adapter: adapter}
	}
	return storageSourcePublisher{store: store, adapter: adapter}
}

func actionSinkFor(sink influent.Sink) influent.ActionSink {
	if handler, ok := sink.(*core.Handler); ok {
		return handler
	}
	return nil
}

func ackSourcePublisherFor(sink influent.Sink, store storage.Storage, adapter string) influent.AckSourcePublisher {
	if handler, ok := sink.(*core.Handler); ok {
		return core.BoundAckSourcePublisher{Handler: handler, Adapter: adapter}
	}
	return storageAckSourcePublisher{store: store, adapter: adapter}
}

type storageAckSourcePublisher struct {
	store   storage.Storage
	adapter string
}

func (p storageAckSourcePublisher) PublishAckSources(ctx context.Context, ackSources []string) error {
	return p.store.PublishAckSources(ctx, p.adapter, ackSources)
}

type storageSourcePublisher struct {
	store   storage.Storage
	adapter string
}

func (p storageSourcePublisher) PublishSources(ctx context.Context, sources []string) error {
	return p.store.PublishSources(ctx, p.adapter, sources)
}

func prepareEffluentAdapters(ctx context.Context, cfg config.Config, store storage.Storage, registry *effluent.Registry, lookupEnv func(string) (string, bool), handler *core.Handler) ([]preparedEffluent, error) {
	seen := map[string]struct{}{}
	out := make([]preparedEffluent, 0, len(cfg.EffluentPlugins))
	for _, name := range cfg.EffluentPlugins {
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		factory, ok := registry.Lookup(name)
		if !ok {
			return nil, fmt.Errorf("unknown effluent plugin %q", name)
		}
		opts := effluent.Options{
			Config:    cfg.EffluentConfig[name],
			Setup:     cfg.EffluentSetup[name],
			LookupEnv: config.ScopedEffluentLookup(name, lookupEnv),
			Store:     store,
		}
		if handler != nil {
			opts.ReceiptSink = handler
			opts.TargetPublisher = core.BoundTargetPublisher{Handler: handler, Adapter: name}
		} else {
			opts.TargetPublisher = storageTargetPublisher{store: store, adapter: name}
		}
		adapter := factory()
		if err := adapter.Prepare(ctx, opts); err != nil {
			return nil, fmt.Errorf("effluent adapter %s: %w", name, err)
		}
		if handler != nil {
			handler.SetEffluentAdapter(name, adapter)
		}
		out = append(out, preparedEffluent{name: name, factory: factory, opts: opts, adapter: adapter})
	}
	return out, nil
}

type storageTargetPublisher struct {
	store   storage.Storage
	adapter string
}

func (p storageTargetPublisher) PublishTargets(ctx context.Context, targets []string) error {
	return p.store.PublishTargets(ctx, p.adapter, targets)
}
