package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/nigel-42/klaxoff/internal/adaptercli"
	"github.com/nigel-42/klaxoff/internal/api"
	"github.com/nigel-42/klaxoff/internal/config"
	"github.com/nigel-42/klaxoff/internal/configsvc"
	"github.com/nigel-42/klaxoff/internal/core"
	_ "github.com/nigel-42/klaxoff/internal/influent"
	_ "github.com/nigel-42/klaxoff/internal/kinds/discord"
	_ "github.com/nigel-42/klaxoff/internal/kinds/http"
	_ "github.com/nigel-42/klaxoff/internal/kinds/httpack"
	_ "github.com/nigel-42/klaxoff/internal/kinds/ntfy"
	_ "github.com/nigel-42/klaxoff/internal/kinds/slog"
	_ "github.com/nigel-42/klaxoff/internal/kinds/smtp"
	"github.com/nigel-42/klaxoff/internal/reconcile"
	"github.com/nigel-42/klaxoff/internal/storage"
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

	if err := serve(ctx, cfg, store, logger); err != nil {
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

func serve(ctx context.Context, cfg config.Config, store storage.Storage, logger *slog.Logger) error {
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
	if cfg.APIEnabled() {
		if err := apiServer.Bind(); err != nil {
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
	<-apiDone
	<-loopDone
	<-pruneDone
	return nil
}
