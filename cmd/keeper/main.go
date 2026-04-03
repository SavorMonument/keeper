// Package main
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"keeper/internal/cluster"
	"keeper/internal/config"
)

func doneOnSigint(cancel context.CancelFunc) {
	sigs := make(chan os.Signal, 1)

	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM)

	sig := <-sigs
	slog.Info("Received shutdown signal", "signal", sig)
	cancel()
}

func main() {
	config, err := config.FromFile("./config.yml")
	if err != nil {
		slog.Error("Failed to load configuration", "error", err)
		return
	}

	level := slog.LevelInfo
	if config.Debug {
		level = slog.Level(-10)
	}

	// Configure logging
	handler := slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: level,
	})
	logger := slog.New(handler)
	slog.SetDefault(logger)

	ctx, cancel := context.WithCancel(context.Background())
	go doneOnSigint(cancel)

	mainCluster, err := cluster.NewClusterFromConfig(config)
	if err != nil {
		slog.Error("Failed to create cluster", "error", err)
		return
	}

	if err := mainCluster.Start(ctx); err != nil {
		slog.Error("Cluster stopped with error", "error", err)
	}
	slog.Info("Cluster stopped")
}
