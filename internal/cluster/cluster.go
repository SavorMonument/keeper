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
	"keeper/internal/drbd"
	"keeper/internal/hardware"
	"keeper/internal/util"
	"keeper/internal/notifier"
	"keeper/internal/smanager"
)

const (
	CPUUsageThreshold      = 80.0
	RAMUsageThreshold      = 80.0
	DiskMinRequiredSpaceGB = 10
)

const TraceLevel slog.Level = -6

type Notifier interface {
	Start(ctx context.Context)
	SendNotification(severitclustery notifier.Severity, title, message string)
}

type DrbdStatusGetter interface {
	GetStatus(resource string) (*drbd.DRBDStatus, error)
}

// InterfaceAddrFunc returns the list of network interface addresses.
type InterfaceAddrFunc func() ([]net.Addr, error)

func findThisNode(nodes []*Node, interfaceAddrs InterfaceAddrFunc) (int, error) {
	addrs, err := interfaceAddrs()
	if err != nil {
		return -1, err
	}

	// Loop through all network interfaces and find the IP address of the current node
	for _, address := range addrs {
		if ipnet, ok := address.(*net.IPNet); ok {
			if ipnet.IP.To4() != nil {
				for idx, node := range nodes {
					if node.IP == ipnet.IP.String() {
						slog.Info("Indetified self node", "node_id", node.ID, "ip", node.IP)
						return idx, nil
					}
				}
			}
		}
	}

	slog.Warn("Could not identify 'this' node in cluster")
	return -1, ErrThisNodeNotFound
}

// GatewayChecker checks connectivity to a gateway URI.
type (
	GatewayChecker   func(uri string, timeout time.Duration) bool
	CPUUsageChecker  func(context.Context, time.Duration) (float64, error)
	RAMUsageChecker  func(context.Context) (hardware.MemorySnapshot, error)
	DiskUsageChecker func(ctx context.Context, path string) (hardware.DiskSnapshot, error)
)

type ServiceHandler interface {
	Init(ctx context.Context) error
	Update(context.Context) error
	Start(context.Context) error
	Stop(context.Context) error
	GetRunningServices() []string
}

type Cluster struct {
	debug          bool
	nodes          []*Node
	serviceManager ServiceHandler
	drbdManager    DrbdStatusGetter
	thisNode       int
	state          State
	notifService   Notifier
	checkState     chan struct{}

	gatewayAsWitness  bool
	heartbeatInterval time.Duration
	storagePath       string
	gatewayURI        string
	vip               string
	zmqStarPort       int
	drbdResourceName  string

	// Abstractions for testing
	gatewayChecker  GatewayChecker
	eventPublisher  ClusterEventsPublisher
	eventSubscriber ClusterEventsSubscriber
	cpuChecker      CPUUsageChecker
	ramChecker      RAMUsageChecker
	diskChecker     DiskUsageChecker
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
		return nil, fmt.Errorf("at least 2 nodes are required to form a cluster")
	} else if config.Cluster.StoragePath == "" {
		return nil, fmt.Errorf("storage path is required for cluster state")
	} else if config.GatewayURI == "" {
		return nil, fmt.Errorf("gateway URI is required for health checks")
	} else if config.Cluster.IP == "" {
		return nil, fmt.Errorf("cluster VIP IP is required")
	} else if config.Cluster.ZMQStartPort == 0 {
		return nil, fmt.Errorf("cluster ZMQ start port is required")
	} else if config.Cluster.HearthbeatIntervalSec <= 0 {
		return nil, fmt.Errorf("cluster heartbeat interval must be greater than 0")
	} else if config.Cluster.ServiceRepoURL == "" {
		return nil, fmt.Errorf("cluster service repository URL is required")
	} else if config.InstallPath == "" {
		return nil, fmt.Errorf("install path is required")
	} else if config.Cluster.StoragePath == "" {
		return nil, fmt.Errorf("storage path is required")
	} else if !config.Cluster.GatewayAsWitness && len(config.Nodes) < 3 {
		return nil, fmt.Errorf("at least 3 nodes are required to form a cluster without gateway as witness")
	} else if config.DRBD.ResourceName == "" {
		return nil, fmt.Errorf("drbd resource name is required")
	}

	var thisNodeID int
	if nid, err := findThisNode(nodes, net.InterfaceAddrs); err != nil {
		return nil, fmt.Errorf("failed to find self node: %w", err)
	} else {
		thisNodeID = nid
	}

	notifService, error := notifier.NewNotifierServiceFromConfig(config, thisNodeID)
	if error != nil {
		slog.Warn("Failed to initialize notification service, continuing without notifications", "error", error)
	}

	drbdManager := drbd.DrbdService{}

	serviceManager, err := smanager.NewServiceManager(
		config.Cluster.StoragePath,
		config.InstallPath,
		config.Cluster.ServiceRepoURL,
		config.Nodes[thisNodeID].VIPInterface,
		config.Cluster.IP,
		config.Cluster.IP,
		config.DRBD.ResourceName,
		config.DRBD.Device,
		&drbdManager,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize service manager: %v", err)
	}

	if err := serviceManager.Init(context.Background()); err != nil {
		return nil, fmt.Errorf("failed to initialize services: %v", err)
	}

	return &Cluster{
		debug:          config.Debug,
		nodes:          nodes,
		serviceManager: serviceManager,
		drbdManager:    &drbdManager,
		storagePath:    config.Cluster.StoragePath,
		state:          StateUnknown,
		thisNode:       thisNodeID,
		checkState:     make(chan struct{}, 1),
		notifService:   notifService,
		// serviceManager: smanager.NewServiceManager(),
		gatewayAsWitness:  config.Cluster.GatewayAsWitness,
		heartbeatInterval: time.Duration(config.Cluster.HearthbeatIntervalSec) * time.Second,
		gatewayURI:        config.GatewayURI,
		vip:               config.Cluster.IP,
		drbdResourceName:  config.DRBD.ResourceName,
		zmqStarPort:       config.Cluster.ZMQStartPort,
		gatewayChecker:    hardware.CheckTCPConn,
		cpuChecker:        hardware.GetCPUUsage,
		ramChecker:        hardware.GetMemoryUsage,
		diskChecker:       hardware.GetDiskUsage,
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
			"id":                 node.ID,
			"hostname":           node.Hostname,
			"ip":                 node.IP,
			"vip_interface":      node.VipInterface,
			"role":               node.Role.String(),
			"gateway_healthy":    node.GatewayHealthy,
			"drbd_healthy":       node.DRBDHealthy,
			"last_heartbeat":     node.LastHeartbeat,
			"cpu_snapshot":       node.CPUSnapshot,
			"mem_snapshot":       node.MemorySnapshot,
			"disk_snapshot":      node.DiskSnapshots,
			"is_healthy":         node.isHealthy(),
			"is_force_unhealthy": node.ForceUnhealthy,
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

// Start is the main cluster loop
func (c *Cluster) Start(ctx context.Context) error {
	slog.Info("Starting cluster")

	c.notifService.Start(ctx)
	c.notifService.SendNotification(notifier.High, "Cluster node starting", "")

	// Start CPU proc checks
	cpuStatusChan := make(chan bool)
	startHealthCheck(
		ctx,
		cpuStatusChan,
		func() bool {
			cpuProc, err := c.cpuChecker(ctx, 5*time.Second)
			if err != nil {
				slog.Error("Failed to get CPU usage", "error", err)
				return false
			}
			c.nodes[c.thisNode].CPUSnapshot = cpuProc
			return cpuProc < CPUUsageThreshold
		},
		3, 6*time.Second)

	ramStatusChan := make(chan bool)
	startHealthCheck(
		ctx,
		ramStatusChan,
		func() bool {
			ramProc, err := c.ramChecker(ctx)
			if err != nil {
				slog.Error("Failed to get RAM usage", "error", err)
				return false
			}
			c.nodes[c.thisNode].MemorySnapshot = ramProc
			return ramProc.UsedPercent < RAMUsageThreshold
		},
		3, 5*time.Second)

	rootDiskStatusChan := make(chan bool)
	startHealthCheck(
		ctx,
		rootDiskStatusChan,
		func() bool {
			diskProc, err := c.diskChecker(ctx, "/")
			if err != nil {
				slog.Error("Failed to get root disk usage", "error", err)
				return false
			}
			c.nodes[c.thisNode].DiskSnapshots = []hardware.DiskSnapshot{diskProc}
			return diskProc.FreeGB > DiskMinRequiredSpaceGB
		},
		3, 10*time.Second)

	// Start DRBD health checks
	drbdStatusCh := make(chan bool)
	startHealthCheck(
		ctx,
		drbdStatusCh,
		func() bool {
			status, err := c.drbdManager.GetStatus(c.drbdResourceName)
			if err != nil {
				slog.Error("Failed to get DRBD status", "error", err)
				return false
			}
			return status.DiskState == "UpToDate"
		}, 5, 2*time.Second)

	// Start gateway health checks
	gatewayStateChangeCh := make(chan bool)
	startHealthCheck(
		ctx,
		gatewayStateChangeCh,
		func() bool {
			return c.gatewayChecker(c.gatewayURI, 5*time.Second)
		}, 5, 5*time.Second)

	// Start cluster event publisher
	if c.eventPublisher == nil {
		zmqPublisher, err := NewZMQPublisher(c.nodes[c.thisNode].IP, c.zmqStarPort+c.thisNode)
		if err != nil {
			return fmt.Errorf("failed to create ZMQ socket: %w", err)
		}
		c.eventPublisher = zmqPublisher
	}
	outgoingEventCh := c.eventPublisher.Start(ctx, c.heartbeatInterval, c.thisNode)

	startStateHearthbeat(ctx, c.nodes[c.thisNode], outgoingEventCh)

	// Start cluster event subscriber and heartbeat
	if c.eventSubscriber == nil {
		es, err := NewZMQSubscriber(c.nodes, c.thisNode, c.zmqStarPort)
		if err != nil {
			return fmt.Errorf("failed to create ZMQ socket: %w", err)
		}
		c.eventSubscriber = es
	}
	clusterEventCh := c.eventSubscriber.subscribe(ctx)

	go func() {
		time.Sleep(ReconnectMAXInterval + 500*time.Millisecond)
		c.sendRequestStates(outgoingEventCh)
	}()
	nodeCheckTicker := time.NewTicker(5 * time.Second)

	slog.Debug("Entering main cluster loop")
	for {
		c.nodes[c.thisNode].LastHeartbeat = time.Now().Unix()

		select {
		case <-ctx.Done():
			if ctx.Err() != nil {
				slog.Info("Context done, stopping cluster", "reason", ctx.Err())
			}
			return nil
		case cpuHealth := <-cpuStatusChan:
			slog.Warn("Received CPU health change",
				"isHealthy", cpuHealth,
				"usage", fmt.Sprintf("%.2f%%", c.nodes[c.thisNode].CPUSnapshot),
			)
			msg := fmt.Sprintf("Healthy: %t\nUsage: %.2f%%",
				cpuHealth,
				c.nodes[c.thisNode].CPUSnapshot,
			)
			c.notifService.SendNotification(notifier.High, "CPU health change", msg)
		case ramHealth := <-ramStatusChan:
			thisNode := c.nodes[c.thisNode]
			slog.Warn("Received RAM health change",
				"isHealthy", ramHealth,
				"usage", fmt.Sprintf("%.2f/%.2f", thisNode.MemorySnapshot.UsedGB, thisNode.MemorySnapshot.TotalGB),
			)
			msg := fmt.Sprintf("Healthy: %t\nUsage: %.2f/%.2f GB",
				ramHealth,
				thisNode.MemorySnapshot.UsedGB,
				thisNode.MemorySnapshot.TotalGB,
			)
			c.notifService.SendNotification(notifier.High, "RAM health change", msg)
		case diskHealth := <-rootDiskStatusChan:
			thisNode := c.nodes[c.thisNode]
			slog.Warn("Received root disk health change",
				"isHealthy", diskHealth,
				"free_space",
				fmt.Sprintf("%.2f GB", thisNode.DiskSnapshots[0].FreeGB),
				"total_space", fmt.Sprintf("%.2f GB", thisNode.DiskSnapshots[0].TotalGB),
			)
			msg := fmt.Sprintf("Healthy: %t\nFree space: %.2f GB\nTotal space: %.2f GB",
				diskHealth,
				thisNode.DiskSnapshots[0].FreeGB,
				thisNode.DiskSnapshots[0].TotalGB,
			)
			c.notifService.SendNotification(notifier.High, "Root disk health change", msg)
		case newState := <-gatewayStateChangeCh:
			slog.Info("Received gateway state change", "isHealthy", newState)
			c.notifService.SendNotification(notifier.Medium, "Gateway state change", fmt.Sprintf("healthy: %t", newState))
			c.nodes[c.thisNode].GatewayHealthy = newState
			c.sendStateToNodes(outgoingEventCh)
			slog.Log(ctx, TraceLevel, "Sent state update after gateway state change")
			c.setCheckState()
		case newState := <-drbdStatusCh:
			slog.Info("Received DRBD status change", "isHealthy", newState)
			c.notifService.SendNotification(notifier.Medium, "DRBD state change", fmt.Sprintf("healthy: %t", newState))
			c.nodes[c.thisNode].DRBDHealthy = newState
			c.sendStateToNodes(outgoingEventCh)
			slog.Log(ctx, TraceLevel, "Sent state update after DRBD status change")
			c.setCheckState()
		case event := <-clusterEventCh:
			c.processClusterEvents(ctx, event, outgoingEventCh)
		case <-nodeCheckTicker.C:
			c.setCheckState()
		case <-c.checkState:
			if len(clusterEventCh) == 0 {
				c.checkIfThisNodeNeedsAStateChange(ctx, outgoingEventCh)
			}
			c.sendStateToNodes(outgoingEventCh)
		}
		if c.debug {
			c.DumpClusterToDisk("./cluster_state.json")
		}
	}
}

func (c *Cluster) setCheckState() {
	select {
	case c.checkState <- struct{}{}:
	default:
	}
}

func (c *Cluster) processClusterEvents(ctx context.Context, event *Event, outgoingEventCh chan<- *Event) {
	switch event.Type {
	case NodeStateEvent:
		d, err := event.ParseNodeStateEventData()
		if err != nil {
			slog.Error("Failed to parse node state event", "error", err)
			return
		}
		c.nodes[d.ID].GatewayHealthy = d.GatewayHealthy
		c.nodes[d.ID].DRBDHealthy = d.DRBDHealthy
		c.nodes[d.ID].Role = d.Role
		c.nodes[d.ID].ForceUnhealthy = d.ForcedUnhealthy
		c.nodes[d.ID].LastHeartbeat = time.Now().Unix()

		slog.Debug("Received node state",
			"node", c.nodes[d.ID].Hostname,
			"node_id", d.ID,
			"gatewayHealthy", d.GatewayHealthy,
			"role", d.Role.String(),
		)
	case RequestStateEvent:
		c.sendStateToNodes(outgoingEventCh)
		slog.Log(ctx, TraceLevel, "Sent state update after receiving state request")
	case ExtenalCommandEvent:
		d, err := event.ParseExternalCommandEventData()
		if err != nil {
			slog.Error("Failed to parse cluster command event", "error", err)
			return
		}
		slog.Info("Received cluster command", "command", d.Command)
		switch d.Command {
		case ForceUnhleathyECommand:
			c.notifService.SendNotification(notifier.Low, "Node forced unhealthy", "This node has been forced unhealthy by an external command")
			c.nodes[c.thisNode].ForceUnhealthy = true
			c.sendStateToNodes(outgoingEventCh)
		case ForceUnhleathyClearECommand:
			c.notifService.SendNotification(notifier.Low, "Node force unhealthy cleared", "This node is no longer forced unhealthy by an external command")
			c.nodes[c.thisNode].ForceUnhealthy = false
			c.sendStateToNodes(outgoingEventCh)
		default:
			slog.Warn("Received unknown cluster command", "command", d.Command)
		}
	}
}

func (c *Cluster) stopServices(
	ctx context.Context,
	outgoingEventCh chan<- *Event,
) {
	thisNode := c.nodes[c.thisNode]
	slog.Warn("Demoting this node to secondary", "node_id", thisNode.ID)

	if err := c.serviceManager.Stop(ctx); err != nil {
		slog.Error("Failed to stop services", "error", err)
		return
	}

	c.nodes[c.thisNode].Role = RoleSecondary
	c.sendStateToNodes(outgoingEventCh)
	slog.Log(ctx, TraceLevel, "Sent state update after demotion")
}

func (c *Cluster) startServices(
	ctx context.Context,
	outgoingEventCh chan<- *Event,
) {
	thisNode := c.nodes[c.thisNode]
	slog.Info("This node is now healthy and was secondary, promoting", "node_id", thisNode)
	c.nodes[c.thisNode].Role = RolePrimary
	c.sendStateToNodes(outgoingEventCh)
	slog.Log(ctx, TraceLevel, "Sent state update after promotion")

	if err := c.serviceManager.Start(ctx); err != nil {
		slog.Error("Failed to start services", "error", err)
		c.nodes[c.thisNode].Role = RoleSecondary
		c.sendStateToNodes(outgoingEventCh)
		slog.Log(ctx, TraceLevel, "Sent state update after failed promotion")
	}

	// if err := c.serviceManager.Init(ctx); err != nil {
	// 	slog.Error("Failed to initialize services", "error", err)
	// }
	//
	// if err := c.serviceManager.Start(ctx); err != nil {
	// 	slog.Error("Failed to start services", "error", err)
	// }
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
		c.stopServices(ctx, outgoingEventCh)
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

	for idx, node := range c.nodes {
		// If we find a node that is healthy and has higher priority, we do not promote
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
	services := c.serviceManager.GetRunningServices()

	outgoingEventCh <- NewNodeStateEvent(c.nodes[c.thisNode], services)
}

func (c *Cluster) sendRequestStates(outgoingEventCh chan<- *Event) {
	outgoingEventCh <- NewRequestStateEvent()
}

func (c *Cluster) quorumCheck() bool {
	quorum := len(c.nodes) / 2
	if !c.gatewayAsWitness {
		quorum++
	}

	healthyCount := util.CountF(c.nodes, func(node *Node) bool {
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
