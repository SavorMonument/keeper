package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"keeper/internal/config"
	"keeper/internal/keepertui/app"
)

const (
	defaultInstallConfigPath = "/opt/keeper/config.yml"
)

func main() {
	cfg, err := config.FromFile(defaultInstallConfigPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load config: %v\n", err)
		os.Exit(1)
	}

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	app, err := app.NewAppFromConfig(cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "create app: %v\n", err)
		os.Exit(1)
	}

	if err := app.Run(ctx, cancel); err != nil {
		fmt.Fprintf(os.Stderr, "tui failed: %v\n", err)
		os.Exit(1)
	}
}
