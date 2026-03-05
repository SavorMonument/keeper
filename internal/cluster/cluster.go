package cluster

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"time"

	"github.com/pebbe/zmq4"

	"keeper/internal/config"
	"keeper/internal/health"
	"keeper/internal/mslice"
	"keeper/internal/vip"
)

type Cluster struct {
	nodes []*Node
	// serviceManager smanager.ServiceManager
	thisNode int
	state    State

	gatewayAsWitness  bool
	heartbeatInterval time.Duration
	storagePath       string
	gatewayURI        string
	vip               string
	zmqStarPort       int
}

func NewClusterFromConfig(config *config.Config) *Cluster {
	nodes := make([]*Node, len(config.Nodes))
	for idx, nodeConfig := range config.Nodes {
		nodes[idx] = &Node{
			id:           idx,
			hostname:     nodeConfig.Name,
			ip:           nodeConfig.IP,
			vipInterface: nodeConfig.VIPInterface,
		}
	}

	return &Cluster{
		nodes:       nodes,
		storagePath: config.Cluster.StoragePath,
		state:       StateUnknown,
		// serviceManager: smanager.NewServiceManager(),
		gatewayAsWitness:  config.Cluster.GatewayAsWitness,
		heartbeatInterval: time.Duration(config.Cluster.HearthbeatIntervalSec) * time.Second,
		gatewayURI:        config.GatewayURI,
		vip:               config.Cluster.IP,
		zmqStarPort:       config.ZMQStartPort,
	}
}

func (c *Cluster) findThisNode() error {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		slog.Error("Failed to get network interfaces", "error", err)
		return err
	}

	// Loop through all network interfaces and find the IP address of the current node
	for _, address := range addrs {
		if ipnet, ok := address.(*net.IPNet); ok {
			if ipnet.IP.To4() != nil {
				for idx, node := range c.nodes {
					if node.ip == ipnet.IP.String() {
						c.thisNode = idx
						slog.Info("Indetified self node", "node_id", node.id, "ip", node.ip)
						return nil
					}
				}
			}
		}
	}

	slog.Warn("Could not identify 'this' node in cluster")
	return ErrThisNodeNotFound
}

// Start is the main cluster loop
func (c *Cluster) Start(ctx context.Context) error {
	// Ensure VIP is removed on startup in case it was left in an inconsistent state from a previous run
	_ = vip.DelVIP(c.nodes[c.thisNode].vipInterface, c.vip)

	if err := c.findThisNode(); err != nil {
		return fmt.Errorf("failed to find self node: %w", err)
	}

	zmqPublisher, err := NewZMQPublisher(c.nodes[c.thisNode].ip, c.zmqStarPort+c.thisNode)
	if err != nil {
		return fmt.Errorf("failed to create ZMQ socket: %w", err)
	}

	outgoingEventCh := zmqPublisher.Start(ctx, c.heartbeatInterval, c.thisNode)

	gatewayStateChangeCh := make(chan bool)
	go c.gatewayCheck(ctx, gatewayStateChangeCh)

	clusterEventCh := make(chan *Event, 100)
	go c.ZMQReceive(ctx, clusterEventCh)

	nodeCheck := false
	for {
		select {
		case <-ctx.Done():
			if ctx.Err() != nil {
				return fmt.Errorf("cluster stopped: %w", ctx.Err())
			}
			return nil
		case newState := <-gatewayStateChangeCh:
			slog.Info("Received gateway state change", "isHealthy", newState)
			c.nodes[c.thisNode].gatewayHealthy = newState
			c.sendState(outgoingEventCh)
			c.checkIfThisNodeNeedsAStateChange(outgoingEventCh)
		case event := <-clusterEventCh:
			switch event.Type {
			case NodeState:
				idNum, _ := event.Data["id"].(json.Number).Int64()
				id := int(idNum)
				c.nodes[id].gatewayHealthy = event.Data["gatewayHealthy"].(bool)
				roleNum, _ := event.Data["role"].(json.Number).Int64()
				c.nodes[id].role = Role(roleNum)
				// In case of buffered events(after a transition), we want to do a node check only after we have all the latest states
				// Sets the nodeCheck flag to trigger a node check after we have processed all buffered events
				nodeCheck = true
			case Heartbeat:
				idNum, _ := event.Data["id"].(json.Number).Int64()
				id := int(idNum)
				tsNum, _ := event.Data["timestamp"].(json.Number).Int64()
				c.nodes[id].lastHeartbeat = tsNum
				slog.Debug("Received heartbeat", "node", c.nodes[id].hostname, "node_id", id, "timestamp", tsNum)
			case RequestState:
				c.sendState(outgoingEventCh)
			}
			if len(clusterEventCh) == 0 && nodeCheck {
				c.checkIfThisNodeNeedsAStateChange(outgoingEventCh)
				nodeCheck = false
			}
		}
	}
}

func (c *Cluster) checkIfThisNodeNeedsAStateChange(
	outgoingEventCh chan<- *Event,
) {
	if !c.quorumCheck() {
		c.state = StateUnhealthy
	} else {
		c.state = StateHealthy
	}

	thisNode := c.nodes[c.thisNode]
	// slog.Info("Triggering state change for this node", "node_id", thisNode.id, "new_gateway_state", thisNode.gatewayState)
	if c.shouldDemote() {

		slog.Warn("This node is unhealthy, triggering failover", "node_id", thisNode.id)

		// _ = c.serviceManager.StopServices()
		err := vip.DelVIP(thisNode.vipInterface, c.vip)
		if err != nil {
			slog.Error("Failed to remove VIP", "error", err)
		}
		// releaseVIP()
		// detachDrbd()
		// demoteToSecondary()
		c.nodes[c.thisNode].role = RoleSecondary
		c.sendState(outgoingEventCh)
	} else if c.shouldPromote() {
		slog.Info("This node is now healthy and was secondary, promoting", "node_id", thisNode)
		c.nodes[c.thisNode].role = RolePrimary
		c.sendState(outgoingEventCh)
		err := vip.AddVIP(thisNode.vipInterface, c.vip)
		if err != nil {
			slog.Error("Failed to add VIP", "error", err)
		}

		// if thisNode.ShouldPromote() {
		// 	promoteToPrimary()
		// 	broadcastStateChange()
		// 	attachDrbd()
		// 	attachVIP()
		// 	startServices()
		// }
	}
}

func (c *Cluster) shouldDemote() bool {
	return c.nodes[c.thisNode].role == RolePrimary && (c.state != StateHealthy || !c.nodes[c.thisNode].isHealthy())
}

func (c *Cluster) shouldPromote() bool {
	thisNode := c.nodes[c.thisNode]
	// If the cluster or this node is not healthy, we do not promote
	if !thisNode.isHealthy() || c.state != StateHealthy {
		return false
	}
	// If this node is not secondary, we do not promote
	if thisNode.role != RoleSecondary {
		return false
	}
	// If any other node is primary, we do not promote
	for _, node := range c.nodes {
		if node.role == RolePrimary {
			return false
		}
	}

	// If we find a node that is healthy and has higher priority, we do not promote
	for idx, node := range c.nodes {
		if node.isHealthy() && node.isReachable(c.heartbeatInterval) && idx != c.thisNode {
			return false
		}
		if idx == c.thisNode {
			return true
		}
	}

	return false
}

func (c *Cluster) sendState(outgoingEventCh chan<- *Event) {
	stateEvent := &Event{
		Type: NodeState,
		Data: map[string]any{
			"id":             c.thisNode,
			"gatewayHealthy": c.nodes[c.thisNode].gatewayHealthy,
			"role":           c.nodes[c.thisNode].role,
		},
	}
	outgoingEventCh <- stateEvent
}

func (c *Cluster) ZMQReceive(
	ctx context.Context,
	clusterEventCh chan<- *Event,
) {
	subscriber, _ := zmq4.NewSocket(zmq4.SUB)
	defer func() { _ = subscriber.Close() }()

	// REQUIRED: ZMQ SUB sockets require a filter. Empty string = subscribe to all.
	if err := subscriber.SetSubscribe(""); err != nil {
		slog.Error("Failed to set subscription filter", "error", err)
		return
	}

	// Configure reconnection backoff (e.g., start at 100ms, max 10s)
	_ = subscriber.SetReconnectIvl(100 * time.Millisecond)
	_ = subscriber.SetReconnectIvlMax(5 * time.Second)
	_ = subscriber.SetTcpKeepalive(1)
	_ = subscriber.SetTcpKeepaliveIdle(30)

	for idx, node := range c.nodes {
		if idx == c.thisNode {
			continue
		}

		addr := fmt.Sprintf("tcp://%s:%d", node.ip, c.zmqStarPort+idx)
		if err := subscriber.Connect(addr); err != nil {
			slog.Error("Failed to connect to node", "node_id", node.id, "addr", addr, "err", err)
		}
	}

	poller := zmq4.NewPoller()
	poller.Add(subscriber, zmq4.POLLIN)

	for {
		select {
		case <-ctx.Done():
			_ = subscriber.Close()
			return

		default:
			// Poll with a short timeout to check ctx.Done() frequently
			sockets, err := poller.Poll(100 * time.Millisecond)
			if err != nil {
				slog.Error("ZMQ poll error", "error", err)
				continue
			}

			for _, socket := range sockets {
				if socket.Socket == subscriber {
					msg, err := subscriber.Recv(0)
					if err != nil {
						slog.Error("ZMQ receive error", "error", err)
						continue
					}

					var event Event
					decoder := json.NewDecoder(bytes.NewReader([]byte(msg)))
					decoder.UseNumber()
					if err := decoder.Decode(&event); err != nil {
						slog.Error("Failed to unmarshal event", "error", err)
						continue
					}

					select {
					case clusterEventCh <- &event:
					case <-ctx.Done():
						return
					}
				}
			}
		}
	}
}

func (c *Cluster) gatewayCheck(
	ctx context.Context,
	gatewayStateChangeCh chan<- bool,
) {
	checks := mslice.NewRollingSlice[bool](5)
	gatewayStateCh := make(chan bool)
	ticker := time.NewTicker(5 * time.Second)
	curentState := StateUnknown

	for {
		select {
		case <-ctx.Done():
			return
		case check := <-gatewayStateCh:
			checks.Add(check)

			if curentState == StateUnknown {
				if checks.Count(true) >= 3 {
					curentState = StateHealthy
					gatewayStateChangeCh <- true
				} else if checks.Count(false) >= 3 {
					curentState = StateUnhealthy
					gatewayStateChangeCh <- false
				}
			} else if curentState == StateHealthy && checks.Count(false) >= 3 {
				curentState = StateUnhealthy
				gatewayStateChangeCh <- false
			} else if curentState == StateUnhealthy && checks.Count(true) >= 3 {
				curentState = StateHealthy
				gatewayStateChangeCh <- true
			}

		case <-ticker.C:
			slog.Debug("Performing gateway check")
			go func() {
				gatewayStateCh <- health.CheckTCPConn(c.gatewayURI, 5*time.Second)
			}()
		}
	}
}

func (c *Cluster) quorumCheck() bool {
	quorum := len(c.nodes) / 2
	if !c.gatewayAsWitness {
		quorum++
	}

	healthyCount := mslice.CountF(c.nodes, func(node *Node) bool {
		return node.isHealthy() && node.isReachable(c.heartbeatInterval)
	})
	if c.nodes[c.thisNode].isHealthy() {
		healthyCount++
	}

	if healthyCount >= quorum {
		slog.Debug("Quorum check passed", "healthy_count", healthyCount, "quorum", quorum)
		return true
	}
	slog.Warn("Quorum check failed", "healthy_count", healthyCount, "quorum", quorum)
	return false
}
