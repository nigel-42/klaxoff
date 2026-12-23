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
	"time"

	"github.com/nigel-42/klaxoff/internal/config"
	"github.com/nigel-42/klaxoff/internal/core"
	"github.com/nigel-42/klaxoff/internal/influent"
	"github.com/nigel-42/klaxoff/internal/storage"
)

// Supervision values are not yet fixed by planning. These defaults keep a
// failed adapter from spinning while still restarting promptly.
var (
	healthPollInterval     = time.Second
	healthFailureThreshold = 3
	restartBackoffInitial  = 200 * time.Millisecond
	restartBackoffMax      = 5 * time.Second
)

var stdout io.Writer = os.Stdout

func main() {
	os.Exit(run(os.Args[1:], os.LookupEnv, os.Environ(), os.Stderr))
}

func run(args []string, lookupEnv func(string) (string, bool), environ []string, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "keygen" {
		return runKeygen(args[1:], stdout, stderr)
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

	if err := serve(ctx, cfg, store, logger, influent.CompiledRegistry(), lookupEnv); err != nil {
		fmt.Fprintf(stderr, "klaxoff: %v\n", err)
		logger.Error("klaxoff run failed", "err", err)
		return 1
	}

	logger.Info("klaxoff shutting down")
	return 0
}

type preparedAdapter struct {
	name    string
	factory func() influent.Adapter
	opts    influent.Options
	adapter influent.Adapter
}

func serve(ctx context.Context, cfg config.Config, store storage.Storage, logger *slog.Logger, registry *influent.Registry, lookupEnv func(string) (string, bool)) error {
	handler := &core.Handler{Store: store}

	prepared, err := prepareAdapters(ctx, cfg, store, registry, lookupEnv)
	if err != nil {
		return err
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var wg sync.WaitGroup
	for _, item := range prepared {
		logger.Info("starting influent adapter", "name", item.name)
		wg.Add(1)
		go func(item preparedAdapter) {
			defer wg.Done()
			superviseAdapter(runCtx, item, handler, logger)
			logger.Info("stopped influent adapter", "name", item.name)
		}(item)
	}

	<-ctx.Done()
	cancel()
	wg.Wait()
	return nil
}

func prepareAdapters(ctx context.Context, cfg config.Config, store storage.Storage, registry *influent.Registry, lookupEnv func(string) (string, bool)) ([]preparedAdapter, error) {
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
			Config:    cfg.InfluentConfig[name],
			Setup:     cfg.InfluentSetup[name],
			LookupEnv: config.ScopedInfluentLookup(name, lookupEnv),
			Store:     store,
		}
		adapter := factory()
		if err := adapter.Prepare(ctx, opts); err != nil {
			return nil, fmt.Errorf("influent adapter %s: %w", name, err)
		}
		out = append(out, preparedAdapter{name: name, factory: factory, opts: opts, adapter: adapter})
	}
	return out, nil
}

func superviseAdapter(ctx context.Context, item preparedAdapter, sink influent.Sink, logger *slog.Logger) {
	backoff := restartBackoffInitial
	adapter := item.adapter
	for ctx.Err() == nil {
		if adapter == nil {
			adapter = item.factory()
			if err := adapter.Prepare(ctx, item.opts); err != nil {
				logger.Error("influent adapter prepare failed", "name", item.name, "err", err)
				adapter = nil
				if !sleepBackoff(ctx, backoff) {
					return
				}
				backoff = nextBackoff(backoff)
				continue
			}
		}

		err := runAdapter(ctx, adapter, sink, logger)
		adapter = nil
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			logger.Error("influent adapter stopped", "name", item.name, "err", err)
		} else {
			logger.Error("influent adapter exited", "name", item.name)
		}
		if !sleepBackoff(ctx, backoff) {
			return
		}
		backoff = nextBackoff(backoff)
	}
}

func runAdapter(ctx context.Context, adapter influent.Adapter, sink influent.Sink, logger *slog.Logger) (err error) {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	done := make(chan error, 1)
	go func() {
		defer func() {
			if rec := recover(); rec != nil {
				done <- fmt.Errorf("panic: %v", rec)
			}
		}()
		done <- adapter.Start(runCtx, sink)
	}()

	ticker := time.NewTicker(healthPollInterval)
	defer ticker.Stop()
	failures := 0

	for {
		select {
		case <-ctx.Done():
			cancel()
			<-done
			return ctx.Err()
		case err := <-done:
			return err
		case <-ticker.C:
			if herr := adapter.Health(runCtx); herr != nil {
				failures++
				logger.Error("influent adapter healthcheck failed", "name", adapter.Name(), "err", herr, "failures", failures)
				if failures >= healthFailureThreshold {
					cancel()
					<-done
					return fmt.Errorf("healthcheck failed %d times: %w", failures, herr)
				}
				continue
			}
			failures = 0
		}
	}
}

func sleepBackoff(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func nextBackoff(current time.Duration) time.Duration {
	next := current * 2
	if next > restartBackoffMax {
		return restartBackoffMax
	}
	return next
}
