// Package clustercomm
package clustercomm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"time"

	"keeper/internal/cluster"
	"keeper/internal/config"

	"github.com/pebbe/zmq4"
)

const PublishSyncDelay = 250 * time.Millisecond

func Subscribe(ctx context.Context, cfg *config.Config, onLog func(string, ...any)) (<-chan *cluster.Event, error) {
	sub, err := zmq4.NewSocket(zmq4.SUB)
	if err != nil {
		return nil, fmt.Errorf("create ZMQ socket: %w", err)
	}

	if err := sub.SetSubscribe(""); err != nil {
		_ = sub.Close()
		return nil, fmt.Errorf("set ZMQ subscribe filter: %w", err)
	}

	_ = sub.SetReconnectIvl(100 * time.Millisecond)
	_ = sub.SetReconnectIvlMax(cluster.ReconnectMAXInterval)
	_ = sub.SetTcpKeepalive(1)
	_ = sub.SetTcpKeepaliveIdle(30)

	for idx, node := range cfg.Nodes {
		addr := fmt.Sprintf("tcp://%s:%d", node.IP, cfg.Cluster.ZMQStartPort+idx)
		if err := sub.Connect(addr); err != nil {
			onLog("connect failed %s (%v)", addr, err)
			continue
		}
		onLog("connected %s", addr)
	}

	out := make(chan *cluster.Event, 128)
	go func() {
		defer func() {
			_ = sub.Close()
			close(out)
		}()

		poller := zmq4.NewPoller()
		poller.Add(sub, zmq4.POLLIN)

		for {
			select {
			case <-ctx.Done():
				return
			default:
			}

			sockets, err := poller.Poll(250 * time.Millisecond)
			if err != nil {
				onLog("poll error: %v", err)
				continue
			}

			for _, socket := range sockets {
				if socket.Socket != sub {
					continue
				}

				raw, err := sub.Recv(0)
				if err != nil {
					onLog("recv error: %v", err)
					continue
				}

				var event cluster.Event
				dec := json.NewDecoder(bytes.NewBufferString(raw))
				dec.UseNumber()
				if err := dec.Decode(&event); err != nil {
					onLog("invalid event payload: %v", err)
					continue
				}

				select {
				case out <- &event:
				case <-ctx.Done():
					return
				}
			}
		}
	}()

	return out, nil
}

func PublishExternalCommand(cfg *config.Config, nodeID int, command cluster.ExternalCommand) error {
	nodeIP, err := findNodeIPByID(cfg, nodeID)
	if err != nil {
		return fmt.Errorf("resolve target node: %w", err)
	}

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

	addr := fmt.Sprintf("tcp://%s:%d", nodeIP, cluster.ExternalCommandPort(cfg.Cluster.ZMQStartPort, nodeID))
	if err := socket.Connect(addr); err != nil {
		return fmt.Errorf("connect to %s: %w", addr, err)
	}

	time.Sleep(PublishSyncDelay)

	payload, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("marshal event: %w", err)
	}

	if _, err := socket.Send(string(payload), 0); err != nil {
		return fmt.Errorf("send event: %w", err)
	}

	return nil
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

	if net.ParseIP(nodeIP) == nil {
		return "", fmt.Errorf("node id %d has invalid IP %q in config", nodeID, nodeIP)
	}

	return nodeIP, nil
}
