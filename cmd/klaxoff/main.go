package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/nigel-42/klaxoff/internal/config"
	"github.com/nigel-42/klaxoff/internal/storage"
)

func main() {
	os.Exit(run(os.Args[1:], os.LookupEnv, os.Stderr))
}

func run(args []string, lookupEnv func(string) (string, bool), stderr io.Writer) int {
	cfg, _, err := config.Load(args, lookupEnv)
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
	<-ctx.Done()

	logger.Info("klaxoff shutting down")
	return 0
}
