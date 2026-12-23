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

	"github.com/nigel-42/klaxoff/internal/config"
	"github.com/nigel-42/klaxoff/internal/core"
	"github.com/nigel-42/klaxoff/internal/influent"
	"github.com/nigel-42/klaxoff/internal/storage"
)

func main() {
	os.Exit(run(os.Args[1:], os.LookupEnv, os.Environ(), os.Stderr))
}

func run(args []string, lookupEnv func(string) (string, bool), environ []string, stderr io.Writer) int {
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
	logger.Info("klaxoff starting")

	store, err := storage.Open(cfg.DatabasePath)
	if err != nil {
		fmt.Fprintf(stderr, "klaxoff: %v\n", err)
		logger.Error("storage startup failed", "err", err)
		return 1
	}
	defer store.Close()

	if err := store.SeedSetupIfEmpty(storage.SetupValues{
		Timezone:          cfg.SetupTimezone,
		MessageLogMaxDays: cfg.SetupMessageLogMaxDays,
		MessageLogMaxSize: cfg.SetupMessageLogMaxSize,
	}); err != nil {
		fmt.Fprintf(stderr, "klaxoff: %v\n", err)
		logger.Error("storage setup failed", "err", err)
		return 1
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := serve(ctx, cfg, store, logger, influent.CompiledRegistry()); err != nil {
		fmt.Fprintf(stderr, "klaxoff: %v\n", err)
		logger.Error("klaxoff run failed", "err", err)
		return 1
	}

	logger.Info("klaxoff shutting down")
	return 0
}

func serve(ctx context.Context, cfg config.Config, store storage.Storage, logger *slog.Logger, registry *influent.Registry) error {
	handler := &core.Handler{Store: store}
	adapters := registry.Available(cfg.InfluentPlugins)
	for _, name := range cfg.InfluentPlugins {
		if !adapterStarted(adapters, name) {
			logger.Info("influent plugin not available", "name", name)
		}
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	errCh := make(chan error, len(adapters))
	var wg sync.WaitGroup
	for _, adapter := range adapters {
		logger.Info("starting influent adapter", "name", adapter.Name())
		wg.Add(1)
		go func(a influent.Adapter) {
			defer wg.Done()
			if err := a.Start(runCtx, handler); err != nil && runCtx.Err() == nil {
				errCh <- fmt.Errorf("influent adapter %s: %w", a.Name(), err)
				cancel()
			}
		}(adapter)
	}

	var runErr error
	select {
	case <-ctx.Done():
	case runErr = <-errCh:
	}
	cancel()
	wg.Wait()
	for _, adapter := range adapters {
		logger.Info("stopped influent adapter", "name", adapter.Name())
	}
	return runErr
}

func adapterStarted(adapters []influent.Adapter, name string) bool {
	for _, adapter := range adapters {
		if adapter.Name() == name {
			return true
		}
	}
	return false
}
