package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"keeper/internal/cluster"
	"keeper/internal/config"

	"github.com/pebbe/zmq4"
	"github.com/urfave/cli/v3"
)

const (
	publishSyncDelay         = 250 * time.Millisecond
	defaultInstallConfigPath = "/opt/keeper/config.yml"
)

var supportedCommands = map[string]cluster.ExternalCommand{
	"force_unhealthy":       cluster.ForceUnhleathyECommand,
	"force_unhealthy_clear": cluster.ForceUnhleathyClearECommand,
}

func main() {
	handler := slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})
	slog.SetDefault(slog.New(handler))

	app := &cli.Command{
		Name:  "keeperadm",
		Usage: "Send external command events to keeper nodes",
		Description: "Available commands:\n" +
			"  - force_unhealthy <node-id>\n" +
			"  - force_unhealthy_clear <node-id>",
		Flags: []cli.Flag{},
		Action: func(_ context.Context, c *cli.Command) error {
			if c.NArg() < 2 {
				return cli.ShowRootCommandHelp(c)
			}

			externalCommand, err := parseCommand(c.Args().Get(0))
			if err != nil {
				return err
			}

			nodeID, err := strconv.Atoi(c.Args().Get(1))
			if err != nil {
				return fmt.Errorf("invalid node id %q: %w", c.Args().Get(1), err)
			}

			cfg, err := config.FromFile(defaultInstallConfigPath)
			if err != nil {
				return fmt.Errorf("load config: %w", err)
			}

			nodeIP, err := findNodeIPByID(cfg, nodeID)
			if err != nil {
				return fmt.Errorf("resolve target node: %w", err)
			}

			if err := publishCommand(cfg.Cluster.ZMQStartPort, nodeID, nodeIP, externalCommand); err != nil {
				return err
			}

			slog.Info("External command published", "target_ip", nodeIP, "target_node_id", nodeID, "command", externalCommand.String())
			return nil
		},
	}

	if err := app.Run(context.Background(), os.Args); err != nil {
		slog.Error("keeperadm failed", "error", err)
		os.Exit(1)
	}
}

func parseCommand(raw string) (cluster.ExternalCommand, error) {
	normalized := strings.ToLower(strings.TrimSpace(raw))
	command, ok := supportedCommands[normalized]
	if !ok {
		return 0, fmt.Errorf("unsupported command %q (supported: force_unhealthy, force_unhealthy_clear)", raw)
	}
	return command, nil
}

func findNodeIPByID(cfg *config.Config, nodeID int) (string, error) {
	if nodeID < 0 {
		return "", fmt.Errorf("node id must be >= 0, got %d", nodeID)
	}

	if nodeID >= len(cfg.Nodes) {
		return "", fmt.Errorf("node id %d is out of range (cluster has %d nodes)", nodeID, len(cfg.Nodes))
	}

	node := cfg.Nodes[nodeID]
	nodeIP := strings.TrimSpace(node.IP)
	if nodeIP == "" {
		return "", fmt.Errorf("node id %d has empty IP in config", nodeID)
	}

	parsed := net.ParseIP(nodeIP)
	if parsed == nil {
		return "", fmt.Errorf("node id %d has invalid IP %q in config", nodeID, nodeIP)
	}

	return node.IP, nil
}

func publishCommand(zmqStartPort, nodeID int, targetIP string, command cluster.ExternalCommand) error {
	event, err := cluster.NewExternalCommandEvent(cluster.ExternalCommandEventData{
		ID:      nodeID,
		Command: command,
	})
	if err != nil {
		return fmt.Errorf("build event: %w", err)
	}

	socket, err := zmq4.NewSocket(zmq4.PUB)
	if err != nil {
		return fmt.Errorf("create pub socket: %w", err)
	}
	defer func() {
		_ = socket.Close()
	}()

	addr := fmt.Sprintf("tcp://%s:%d", targetIP, cluster.ExternalCommandPort(zmqStartPort, nodeID))
	if err := socket.Connect(addr); err != nil {
		return fmt.Errorf("connect to %s: %w", addr, err)
	}

	time.Sleep(publishSyncDelay)

	payload, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("marshal event: %w", err)
	}

	if _, err := socket.Send(string(payload), 0); err != nil {
		return fmt.Errorf("send event: %w", err)
	}

	return nil
}
