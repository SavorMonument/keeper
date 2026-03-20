// Package main
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"keeper/internal/config"
	"keeper/internal/notifier"
)

func doneOnSigint(cancel context.CancelFunc) {
	sigs := make(chan os.Signal, 1)

	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM)

	sig := <-sigs
	slog.Info("Received shutdown signal", "signal", sig)
	cancel()
}

func main() {
	// Configure logging
	handler := slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		// Level: slog.LevelDebug,
		Level: slog.Level(-10),
	})
	logger := slog.New(handler)
	slog.SetDefault(logger)

	config, err := config.FromFile("./config.yml")
	if err != nil {
		slog.Error("Failed to load configuration", "error", err)
		return
	}

	// ctx, cancel := context.WithCancel(context.Background())
	// go doneOnSigint(cancel)

	notifService, err := notifier.NewNotifierServiceFromConfig(context.Background(), config)
	if err != nil {
		slog.Error("Failed to create notifier service", "error", err)
		return
	}
	ctx, _ := context.WithTimeout(context.Background(), time.Second*1)
	notifService.SendNotification(ctx, notifier.Low, "Meesage", "Keeper service started")

	// mainCluster, err := cluster.NewClusterFromConfig(config)
	// if err != nil {
	// 	slog.Error("Failed to create cluster", "error", err)
	// 	return
	// }

	// if err := mainCluster.Start(ctx); err != nil {
	// 	slog.Error("Cluster stopped with error", "error", err)
	// }
	// slog.Info("Cluster stopped")
}
