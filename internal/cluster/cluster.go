package cluster

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"os"
	"time"

	"keeper/internal/config"
	"keeper/internal/health"
	"keeper/internal/mslice"
	"keeper/internal/smanager"
)

const TraceLevel slog.Level = -6

type ServiceManager interface {
	StartServices() error
	StopServices() error
}

// GatewayChecker checks connectivity to a gateway URI.
type GatewayChecker func(uri string, timeout time.Duration) bool

// InterfaceAddrFunc returns the list of network interface addresses.
type InterfaceAddrFunc func() ([]net.Addr, error)

type ServiceHandler interface {
	Init(ctx context.Context) error
	Update(context.Context) error
	Start(context.Context) error
	Stop(context.Context) error
}

type Cluster struct {
	debug          bool
	nodes          []*Node
	serviceManager ServiceHandler
	thisNode       int
	state          State

	gatewayAsWitness  bool
	heartbeatInterval time.Duration
	storagePath       string
	gatewayURI        string
	vip               string
	zmqStarPort       int

	// Abstractions for testability
	vipManager      VIPManager
	gatewayChecker  GatewayChecker
	interfaceAddrs  InterfaceAddrFunc
	eventPublisher  ClusterEventsPublisher
	eventSubscriber ClusterEventsSubscriber
}

func NewClusterFromConfig(config *config.Config) (*Cluster, error) {
	nodes := make([]*Node, len(config.Nodes))
	for idx, nodeConfig := range config.Nodes {
		nodes[idx] = &Node{
			ID:                  idx,
			Hostname:            nodeConfig.Name,
			IP:                  nodeConfig.IP,
			VipInterface:        nodeConfig.VIPInterface,
			Role:                RoleSecondary,
			HearthbeatThreshold: time.Duration(config.Cluster.HearthbeatIntervalSec) * time.Second * 3,
		}
	}

	// Sanity checks
	if len(nodes) < 2 {
		return nil, fmt.Errorf("At least 2 nodes are required to form a cluster")
	} else if config.Cluster.StoragePath == "" {
		return nil, fmt.Errorf("Storage path is required for cluster state")
	} else if config.GatewayURI == "" {
		return nil, fmt.Errorf("Gateway URI is required for health checks")
	} else if config.Cluster.IP == "" {
		return nil, fmt.Errorf("Cluster VIP IP is required")
	} else if config.Cluster.ZMQStartPort == 0 {
		return nil, fmt.Errorf("Cluster ZMQ start port is required")
	} else if config.Cluster.HearthbeatIntervalSec <= 0 {
		return nil, fmt.Errorf("Cluster heartbeat interval must be greater than 0")
	}

	serviceManager, err := smanager.NewServiceManager(
		config.Cluster.StoragePath,
		config.InstallPath,
		config.Cluster.ServiceRepoURL,
	)
	if err != nil {
		return nil, fmt.Errorf(fmt.Sprintf("Failed to initialize service manager: %v", err))
	}

	return &Cluster{
		debug:          config.Debug,
		nodes:          nodes,
		serviceManager: serviceManager,
		storagePath:    config.Cluster.StoragePath,
		state:          StateUnknown,
		// serviceManager: smanager.NewServiceManager(),
		gatewayAsWitness:  config.Cluster.GatewayAsWitness,
		heartbeatInterval: time.Duration(config.Cluster.HearthbeatIntervalSec) * time.Second,
		gatewayURI:        config.GatewayURI,
		vip:               config.Cluster.IP,
		zmqStarPort:       config.Cluster.ZMQStartPort,
		vipManager:        &realVIPManager{},
		gatewayChecker:    health.CheckTCPConn,
		interfaceAddrs:    net.InterfaceAddrs,
	}, nil
}

func (c *Cluster) DumpClusterToDisk(path string) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		slog.Error("Failed to open file for writing cluster state", "error", err)
		return
	}
	defer func() {
		err := f.Close()
		if err != nil {
			slog.Error("Failed to close file after writing cluster state", "error", err)
		}
	}()

	nodes := make([]map[string]any, len(c.nodes))
	for i, node := range c.nodes {
		nodes[i] = map[string]any{
			"id":              node.ID,
			"hostname":        node.Hostname,
			"ip":              node.IP,
			"vip_interface":   node.VipInterface,
			"role":            node.Role.String(),
			"gateway_healthy": node.GatewayHealthy,
			"last_heartbeat":  node.LastHeartbeat,
			"cpu_snapshot":    node.CPUSnapshot,
			"mem_snapshot":    node.MemortySnapshot,
			"disk_snapshot":   node.DiskSnapshots,
			"is_healthy":      node.isHealthy(),
		}
	}

	data := struct {
		Nodes []map[string]any `json:"nodes"`
		State string           `json:"state"`
	}{
		Nodes: nodes,
		State: c.state.String(),
	}

	encoder := json.NewEncoder(f)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(data); err != nil {
		slog.Error("Failed to write cluster state to file", "error", err)
		return
	}
}

func (c *Cluster) findThisNode() error {
	addrs, err := c.interfaceAddrs()
	if err != nil {
		slog.Error("Failed to get network interfaces", "error", err)
		return err
	}

	// Loop through all network interfaces and find the IP address of the current node
	for _, address := range addrs {
		if ipnet, ok := address.(*net.IPNet); ok {
			if ipnet.IP.To4() != nil {
				for idx, node := range c.nodes {
					if node.IP == ipnet.IP.String() {
						c.thisNode = idx
						slog.Info("Indetified self node", "node_id", node.ID, "ip", node.IP)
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
	if err := c.findThisNode(); err != nil {
		return fmt.Errorf("failed to find self node: %w", err)
	}

	if c.eventPublisher == nil {
		zmqPublisher, err := NewZMQPublisher(c.nodes[c.thisNode].IP, c.zmqStarPort+c.thisNode)
		if err != nil {
			return fmt.Errorf("failed to create ZMQ socket: %w", err)
		}
		c.eventPublisher = zmqPublisher
	}

	outgoingEventCh := c.eventPublisher.Start(ctx, c.heartbeatInterval, c.thisNode)

	gatewayStateChangeCh := make(chan bool)
	go c.gatewayCheck(ctx, gatewayStateChangeCh)

	if c.eventSubscriber == nil {
		es, err := NewZMQSubscriber(c.nodes, c.thisNode, c.zmqStarPort)
		if err != nil {
			return fmt.Errorf("failed to create ZMQ socket: %w", err)
		}
		c.eventSubscriber = es
	}
	clusterEventCh := c.eventSubscriber.subscribe(ctx)

	// Request the state of the other nodes at startup with a delay to allow for the zmq sockets to connect
	// TODO: is there a better way? This is prone to issues if the sockets are not connected by the time the sleep runs out
	go func() {
		time.Sleep(ReconnectMAXInterval + 500*time.Millisecond)
		c.sendRequestStates(outgoingEventCh)
	}()
	nodeCheckTicker := time.NewTicker(5 * time.Second)

	nodeCheck := false
	for {
		c.nodes[c.thisNode].LastHeartbeat = time.Now().Unix()

		select {
		case <-ctx.Done():
			if ctx.Err() != nil {
				slog.Info("Context done, stopping cluster", "reason", ctx.Err())
			}
			return nil
		case newState := <-gatewayStateChangeCh:
			slog.Info("Received gateway state change", "isHealthy", newState)
			c.nodes[c.thisNode].GatewayHealthy = newState
			c.sendStateToNodes(outgoingEventCh)
			c.checkIfThisNodeNeedsAStateChange(ctx, outgoingEventCh)
		case event := <-clusterEventCh:
			switch event.Type {
			case NodeStateEvent:
				d, err := event.ParseNodeStateEventData()
				if err != nil {
					slog.Error("Failed to parse node state event", "error", err)
					continue
				}
				c.nodes[d.ID].GatewayHealthy = d.GatewayHealthy
				c.nodes[d.ID].Role = d.Role
				c.nodes[d.ID].LastHeartbeat = time.Now().Unix()

				// In case of buffered events(after a transition), we want to do a node check only after we have all the latest states
				// Sets the nodeCheck flag to trigger a node check after we have processed all buffered events
				nodeCheck = true
				slog.Debug("Received node state",
					"node", c.nodes[d.ID].Hostname,
					"node_id", d.ID,
					"gatewayHealthy", d.GatewayHealthy,
					"role", d.Role.String(),
				)
			case HeartbeatEvent:
				d, err := event.ParseHeartbeatEventData()
				if err != nil {
					slog.Error("Failed to parse heartbeat event", "error", err)
					continue
				}
				c.nodes[d.ID].LastHeartbeat = d.Timestamp
			case RequestStateEvent:
				c.sendStateToNodes(outgoingEventCh)
			}
		case <-nodeCheckTicker.C:
			nodeCheck = true
		}
		if len(clusterEventCh) == 0 && nodeCheck {
			c.checkIfThisNodeNeedsAStateChange(ctx, outgoingEventCh)
			nodeCheck = false
		}
		if c.debug {
			c.DumpClusterToDisk("./cluster_state.json")
		}
	}
}

func (c *Cluster) stopServices(
	outgoingEventCh chan<- *Event,
) {
	thisNode := c.nodes[c.thisNode]
	slog.Warn("Demoting this node to secondary", "node_id", thisNode.ID)

	// _ = c.serviceManager.StopServices()
	err := c.vipManager.DelVIP(thisNode.VipInterface, c.vip)
	if err != nil {
		slog.Error("Failed to remove VIP", "error", err)
		return
	}
	// releaseVIP()
	// detachDrbd()
	// demoteToSecondary()

	c.nodes[c.thisNode].Role = RoleSecondary
	c.sendStateToNodes(outgoingEventCh)
}

func (c *Cluster) startServices(
	ctx context.Context,
	outgoingEventCh chan<- *Event,
) {
	thisNode := c.nodes[c.thisNode]
	slog.Info("This node is now healthy and was secondary, promoting", "node_id", thisNode)
	c.nodes[c.thisNode].Role = RolePrimary
	c.sendStateToNodes(outgoingEventCh)

	err := c.vipManager.AddVIP(thisNode.VipInterface, c.vip)
	if err != nil {
		slog.Error("Failed to add VIP", "error", err)
	}

	if err := c.serviceManager.Init(ctx); err != nil {
		slog.Error("Failed to initialize services", "error", err)
	}

	if err := c.serviceManager.Start(ctx); err != nil {
		slog.Error("Failed to start services", "error", err)
	}
}

func (c *Cluster) checkIfThisNodeNeedsAStateChange(
	ctx context.Context,
	outgoingEventCh chan<- *Event,
) {
	c.setUnreachableNodesToUnknown()

	if !c.quorumCheck() {
		c.state = StateUnhealthy
	} else {
		c.state = StateHealthy
	}

	slog.Log(ctx, TraceLevel,
		"Checking for state change",
		"should_demote", c.shouldDemote(),
		"should_promote", c.shouldPromote())

	if c.shouldDemote() {
		c.stopServices(outgoingEventCh)
	} else if c.shouldPromote() {
		c.startServices(ctx, outgoingEventCh)
	}
}

func (c *Cluster) shouldDemote() bool {
	if c.nodes[c.thisNode].Role != RolePrimary {
		return false
	}

	// If cluster is unhealthy or this node is unhealthy
	if c.state != StateHealthy || !c.nodes[c.thisNode].isHealthy() {
		return true
	}

	// If a secondary node with a higher priority is healthy
	for idx, node := range c.nodes {
		if idx == c.thisNode {
			break
		}

		if node.Role == RoleSecondary && node.isHealthy() {
			return true
		}
	}

	return false
}

func (c *Cluster) shouldPromote() bool {
	thisNode := c.nodes[c.thisNode]
	// If the cluster or this node is not healthy, we do not promote
	if !thisNode.isHealthy() || c.state != StateHealthy {
		return false
	}
	// If this node is not secondary, we do not promote
	if thisNode.Role != RoleSecondary {
		return false
	}
	// If any other node is primary, we do not promote
	for _, node := range c.nodes {
		if node.Role == RolePrimary {
			return false
		}
	}

	// If we find a node that is healthy and has higher priority, we do not promote
	for idx, node := range c.nodes {
		if node.isHealthy() && idx != c.thisNode {
			return false
		}
		if idx == c.thisNode {
			return true
		}
	}

	return false
}

func (c *Cluster) sendStateToNodes(outgoingEventCh chan<- *Event) {
	stateEvent, err := NewNodeStateEvent(NodeStateEventData{
		ID:             c.thisNode,
		GatewayHealthy: c.nodes[c.thisNode].GatewayHealthy,
		Role:           c.nodes[c.thisNode].Role,
	})
	if err != nil {
		slog.Error("Failed to construct node state event", "error", err)
		return
	}
	outgoingEventCh <- stateEvent
}

func (c *Cluster) sendRequestStates(outgoingEventCh chan<- *Event) {
	outgoingEventCh <- NewRequestStateEvent()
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
			go func() {
				gatewayStateCh <- c.gatewayChecker(c.gatewayURI, 5*time.Second)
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
		return node.isHealthy()
	})

	if healthyCount >= quorum {
		slog.Debug("Quorum check passed", "healthy_count", healthyCount, "quorum", quorum)
		return true
	}
	slog.Warn("Quorum check failed", "healthy_count", healthyCount, "quorum", quorum)
	return false
}

func (c *Cluster) setUnreachableNodesToUnknown() {
	for _, node := range c.nodes {
		if !node.isReachable() {
			node.Role = RoleUnknown
		}
	}
}
