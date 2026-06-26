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
	"keeper/internal/notifier"
	"keeper/internal/smanager"
	"keeper/internal/util"
)

const (
	CPUUsageThreshold      = 80.0
	RAMUsageThreshold      = 80.0
	DiskMinRequiredSpaceGB = 10
	NoPrimaryVote          = -1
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
	localNodeProxy *NodeProxy
	hasQuorum      bool
	stateMachine   *clusterStateMachine
	notifService   Notifier
	checkState     chan struct{}

	gatewayAsWitness  bool
	heartbeatInterval time.Duration
	storagePath       string
	gatewayURI        string
	vip               string
	zmqPort           int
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
			State:               StateInitializing,
			HearthbeatThreshold: time.Duration(config.Cluster.HearthbeatIntervalSec) * time.Second * 3,
			PrimaryVoteID:       NoPrimaryVote,
		}
	}

	// Sanity checks
	if len(nodes) < 2 {
		return nil, fmt.Errorf("at least 2 nodes are required to form a cluster")
	} else if config.Cluster.StoragePath == "" {
		return nil, fmt.Errorf("storage path is required for cluster state")
	} else if config.Cluster.GatewayURI == "" {
		return nil, fmt.Errorf("gateway URI is required for health checks")
	} else if config.Cluster.IP == "" {
		return nil, fmt.Errorf("cluster VIP IP is required")
	} else if config.Cluster.ZMQPort == 0 {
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
		return nil, fmt.Errorf("failed to initialize notification service: %w", error)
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
		debug:             config.Debug,
		nodes:             nodes,
		serviceManager:    serviceManager,
		drbdManager:       &drbdManager,
		storagePath:       config.Cluster.StoragePath,
		stateMachine:      newClusterStateMachine(),
		localNodeProxy:    NewNodeProxy(nodes[thisNodeID]),
		checkState:        make(chan struct{}, 1),
		notifService:      notifService,
		gatewayAsWitness:  config.Cluster.GatewayAsWitness,
		heartbeatInterval: time.Duration(config.Cluster.HearthbeatIntervalSec) * time.Second,
		gatewayURI:        config.Cluster.GatewayURI,
		vip:               config.Cluster.IP,
		drbdResourceName:  config.DRBD.ResourceName,
		zmqPort:           config.Cluster.ZMQPort,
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
			"role":               node.State.String(),
			"primary_vote_id":    node.PrimaryVoteID,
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
		Nodes     []map[string]any `json:"nodes"`
		IsHealthy bool             `json:"is_healthy"`
	}{
		Nodes:     nodes,
		IsHealthy: c.hasQuorum,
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
			c.localNodeProxy.SetCPUSnapshot(cpuProc)
			return cpuProc < CPUUsageThreshold
		},
		3, 6*time.Second, true)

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
			c.localNodeProxy.SetMemorySnapshot(ramProc)
			return ramProc.UsedPercent < RAMUsageThreshold
		},
		3, 5*time.Second, true)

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
			c.localNodeProxy.SetDiskSnapshots([]hardware.DiskSnapshot{diskProc})
			return diskProc.FreeGB > DiskMinRequiredSpaceGB
		},
		3, 10*time.Second, true)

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
		}, 5, 2*time.Second, false)

	// Start gateway health checks
	gatewayStateChangeCh := make(chan bool)
	startHealthCheck(
		ctx,
		gatewayStateChangeCh,
		func() bool {
			return c.gatewayChecker(c.gatewayURI, 5*time.Second)
		}, 5, 5*time.Second, false)

	// Start cluster event publisher
	if c.eventPublisher == nil {
		zmqPublisher, err := NewZMQPublisher(c.localNodeProxy.IP(), c.zmqPort)
		if err != nil {
			return fmt.Errorf("failed to create ZMQ socket: %w", err)
		}
		c.eventPublisher = zmqPublisher
	}
	outgoingEventCh := c.eventPublisher.Start(ctx, c.heartbeatInterval, c.localNodeProxy.ID())

	startStateHearthbeat(ctx, c.localNodeProxy.ID(), outgoingEventCh)

	quorumStateChangeCh := make(chan bool, 2)
	startHealthCheck(
		ctx,
		quorumStateChangeCh,
		func() bool {
			return c.quorumCheck()
		},
		1, 5*time.Second, false)

	// Start cluster event subscriber and heartbeat
	if c.eventSubscriber == nil {
		es, err := NewZMQSubscriber(c.nodes, c.localNodeProxy.ID(), c.zmqPort)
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

	c.setCheckState()
	slog.Debug("Entering main cluster loop")
	for {
		select {
		case <-ctx.Done():
			if ctx.Err() != nil {
				slog.Info("Context done, stopping cluster", "reason", ctx.Err())
			}
			return nil
		case cpuHealth := <-cpuStatusChan:
			c.cpuHealthEvent(cpuHealth)
		case ramHealth := <-ramStatusChan:
			c.ramHealthEvent(ramHealth)
		case diskHealth := <-rootDiskStatusChan:
			c.diskHealthEvent(diskHealth)
		case newState := <-gatewayStateChangeCh:
			c.gatewayStateEvent(ctx, outgoingEventCh, newState)
		case newState := <-drbdStatusCh:
			c.drbdHealthEvent(ctx, outgoingEventCh, newState)
		case quorumState := <-quorumStateChangeCh:
			c.quorumHealthEvent(ctx, outgoingEventCh, quorumState)
		case event := <-clusterEventCh:
			c.processClusterEvent(ctx, outgoingEventCh, event)
		case <-nodeCheckTicker.C:
			c.localNodeProxy.broadcastNodeState(outgoingEventCh, c.serviceManager)
			// c.setCheckState()
		case <-c.checkState:
			if len(clusterEventCh) == 0 {
				c.checkAndDoStateChange(ctx, outgoingEventCh)
			}
		}
		if c.debug {
			c.DumpClusterToDisk("/opt/keeper/cluster_state.json")
		}
	}
}

func (c *Cluster) checkAndDoStateChange(
	ctx context.Context,
	outgoingEventCh chan<- *Event,
) {
	c.localNodeProxy.UpdateLastHeartbeat()
	c.updateStaleNodes()
	c.hasQuorum = c.quorumCheck()
	c.localNodeProxy.SetPrimaryVoteID(
		outgoingEventCh, c.serviceManager, c.determinePrimaryID())
	transition := c.stateMachine.Transition(c.currentStateSnapshot())

	if transition.Command != machineCommandNone {
		slog.Info(
			"Found state transition",
			"machine_from", transition.From.String(),
			"machine_to", transition.To.String(),
			"machine_reason", transition.Reason,
			"command", transition.Command.String())
	}

	switch transition.Command {
	case machineCommandToSecondary:
		c.secondaryTransition(ctx, outgoingEventCh, transition)
	case machineCommandToPrimary:
		c.primaryTransition(ctx, outgoingEventCh, transition)
	case machineCommandToDegraded:
		c.secondaryTransition(ctx, outgoingEventCh, transition)
	}
}

func (c *Cluster) setCheckState() {
	select {
	case c.checkState <- struct{}{}:
	default:
	}
}

func (c *Cluster) secondaryTransition(
	ctx context.Context,
	outgoingEventCh chan<- *Event,
	transition clusterStateTransition,
) {
	slog.Info("Stopping services", "node_id", c.localNodeProxy.ID())

	if err := c.serviceManager.Stop(ctx); err != nil {
		slog.Error("Failed to stop services during demotion", "error", err)
		c.stateMachine.UnsuccessfulTransition(transition)
		return
	}
	newState := c.stateMachine.SuccessfulTransition(transition)
	c.localNodeProxy.SetState(
		outgoingEventCh,
		c.serviceManager,
		newState)
}

func (c *Cluster) primaryTransition(
	ctx context.Context,
	outgoingEventCh chan<- *Event,
	transition clusterStateTransition,
) {
	slog.Info("Transitioning to primary, promoting", "node_id", c.localNodeProxy.ID())
	c.localNodeProxy.SetState(
		outgoingEventCh,
		c.serviceManager,
		StatePrimary)

	slog.Log(ctx, TraceLevel, "Sent state update after promotion")

	if err := c.serviceManager.Start(ctx); err != nil {
		slog.Error("Failed to start services", "error", err)
		newState := c.stateMachine.UnsuccessfulTransition(transition)
		c.localNodeProxy.SetState(
			outgoingEventCh,
			c.serviceManager,
			newState)
		slog.Log(ctx, TraceLevel, "Sent state update after failed promotion")
		return
	}

	newState := c.stateMachine.SuccessfulTransition(transition)
	c.localNodeProxy.SetState(
		outgoingEventCh,
		c.serviceManager,
		newState)
	slog.Log(ctx, TraceLevel, "Sent state update after successful promotion")
}

func (c *Cluster) broadcastLocalNodeState(outgoingEventCh chan<- *Event) {
	c.localNodeProxy.broadcastNodeState(outgoingEventCh, c.serviceManager)
}

func (c *Cluster) currentStateSnapshot() clusterStateSnapshot {
	return clusterStateSnapshot{
		HasQuorum:              c.hasQuorum,
		LocalNodeProxy:         c.localNodeProxy,
		RequiredNodesForQuorum: c.requiredNodesForQuorum(),
		Nodes:                  c.nodes,
	}
}

func (c *Cluster) sendRequestStates(outgoingEventCh chan<- *Event) {
	outgoingEventCh <- NewRequestStateEvent()
}

func (c *Cluster) updateStaleNodes() {
	for _, node := range c.nodes {
		if node.ID != c.localNodeProxy.ID() && !node.isReachable() {
			node.State = StateDown
			node.PrimaryVoteID = NoPrimaryVote
		}
	}
}

func (c *Cluster) requiredNodesForQuorum() int {
	quorum := len(c.nodes) / 2
	if !c.gatewayAsWitness {
		quorum++
	}
	return quorum
}

func (c *Cluster) quorumCheck() bool {
	quorum := c.requiredNodesForQuorum()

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

func (c *Cluster) cpuHealthEvent(cpuHealth bool) {
	slog.Warn("Received CPU health change",
		"isHealthy", cpuHealth,
		"usage", fmt.Sprintf("%.2f%%", c.localNodeProxy.CPUSnapshot()),
	)
	if !c.stateMachine.IsInitilizing() {
		msg := fmt.Sprintf("Healthy: %t\nUsage: %.2f%%",
			cpuHealth,
			c.localNodeProxy.CPUSnapshot(),
		)
		c.notifService.SendNotification(notifier.High, "CPU health change", msg)
	}
}

func (c *Cluster) ramHealthEvent(ramHealth bool) {
	memorySnapshot := c.localNodeProxy.MemorySnapshot()
	slog.Warn("Received RAM health change",
		"isHealthy", ramHealth,
		"usage", fmt.Sprintf("%.2f/%.2f", memorySnapshot.UsedGB, memorySnapshot.TotalGB),
	)
	if !c.stateMachine.IsInitilizing() {
		msg := fmt.Sprintf("Healthy: %t\nUsage: %.2f/%.2f GB",
			ramHealth,
			memorySnapshot.UsedGB,
			memorySnapshot.TotalGB,
		)
		c.notifService.SendNotification(notifier.High, "RAM health change", msg)
	}
}

func (c *Cluster) diskHealthEvent(diskHealth bool) {
	diskSnapshot := c.localNodeProxy.DiskSnapshots()[0]
	slog.Warn("Received root disk health change",
		"isHealthy", diskHealth,
		"free_space",
		fmt.Sprintf("%.2f GB", diskSnapshot.FreeGB),
		"total_space", fmt.Sprintf("%.2f GB", diskSnapshot.TotalGB),
	)
	if !c.stateMachine.IsInitilizing() {
		msg := fmt.Sprintf("Healthy: %t\nFree space: %.2f GB\nTotal space: %.2f GB",
			diskHealth,
			diskSnapshot.FreeGB,
			diskSnapshot.TotalGB,
		)
		c.notifService.SendNotification(notifier.High, "Root disk health change", msg)
	}
}

func (c *Cluster) gatewayStateEvent(
	ctx context.Context,
	outgoingEventCh chan<- *Event,
	newState bool,
) {
	slog.Info("Received gateway state change", "isHealthy", newState)
	if !c.stateMachine.IsInitilizing() {
		c.notifService.SendNotification(notifier.Medium, "Gateway state change", fmt.Sprintf("healthy: %t", newState))
	}
	c.localNodeProxy.SetGatewayHealth(outgoingEventCh, c.serviceManager, newState)
	slog.Log(ctx, TraceLevel, "Sent state update after gateway state change")
	c.setCheckState()
}

func (c *Cluster) drbdHealthEvent(
	ctx context.Context,
	outgoingEventCh chan<- *Event,
	newState bool,
) {
	slog.Info("Received DRBD status change", "isHealthy", newState)
	if !c.stateMachine.IsInitilizing() {
		c.notifService.SendNotification(notifier.Medium, "DRBD state change", fmt.Sprintf("healthy: %t", newState))
	}
	c.localNodeProxy.SetDRBDHealth(outgoingEventCh, c.serviceManager, newState)
	slog.Log(ctx, TraceLevel, "Sent state update after DRBD status change")
	c.setCheckState()
}

func (c *Cluster) quorumHealthEvent(
	ctx context.Context,
	outgoingEventCh chan<- *Event,
	quorumState bool,
) {
	// if !c.stateMachine.IsInitilizing() {
	// 	c.notifService.SendNotification(notifier.High, "Quorum state change", fmt.Sprintf("quorum: %t", quorumState))
	// }
	// c.hasQuorum = quorumState
	c.setCheckState()
}

func (c *Cluster) processClusterEvent(ctx context.Context, outgoingEventCh chan<- *Event, event *Event) {
	switch event.Type {
	case NodeStateEvent:
		d, err := event.ParseNodeStateEventData()
		if err != nil {
			slog.Error("Failed to parse node state event", "error", err)
			return
		}
		c.nodes[d.ID].GatewayHealthy = d.GatewayHealthy
		c.nodes[d.ID].DRBDHealthy = d.DRBDHealthy
		c.nodes[d.ID].State = d.Role
		c.nodes[d.ID].PrimaryVoteID = d.PrimaryVoteID
		c.nodes[d.ID].ForceUnhealthy = d.ForcedUnhealthy
		c.nodes[d.ID].LastHeartbeat = time.Now().Unix()

		slog.Debug("Received node state",
			"node", c.nodes[d.ID].Hostname,
			"node_id", d.ID,
			"gatewayHealthy", d.GatewayHealthy,
			"role", d.Role.String(),
		)
	case RequestStateEvent:
		c.localNodeProxy.broadcastNodeState(outgoingEventCh, c.serviceManager)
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
			c.notifService.SendNotification(
				notifier.Low,
				"Node forced unhealthy",
				"This node has been forced unhealthy by an external command")
			c.localNodeProxy.SetForceUnhealthy(
				outgoingEventCh,
				c.serviceManager,
				true)
		case ForceUnhleathyClearECommand:
			c.notifService.SendNotification(notifier.Low,
				"Node force unhealthy cleared",
				"This node is no longer forced unhealthy by an external command")
			c.localNodeProxy.SetForceUnhealthy(
				outgoingEventCh,
				c.serviceManager,
				false)
		case UpdateServices:
			if err := c.serviceManager.Update(ctx); err != nil {
				slog.Info("Services updated successfully")
			} else {
				slog.Error("Failed to update services", "error", err)
			}
		case RestartServices:
			if err := c.serviceManager.Stop(ctx); err != nil {
				slog.Error("Failed to stop services for restart", "error", err)
			} else {
				slog.Info("Services stopped successfully for restart")
			}
			if err := c.serviceManager.Start(ctx); err != nil {
				slog.Error("Failed to start services after restart", "error", err)
			} else {
				slog.Info("Services started successfully after restart")
			}
		default:
			slog.Warn("Received unknown cluster command", "command", d.Command)
		}
	case HeartbeatEvent:
		d, err := event.ParseHeartbeatEventData()
		if err != nil {
			slog.Error("Failed to parse heartbeat event", "error", err)
			return
		}
		c.nodes[d.ID].LastHeartbeat = d.Timestamp
		slog.Debug("Received heartbeat", "node_id", d.ID)
	default:
		slog.Warn("Received unknown event type", "type", event.Type)
	}
	c.setCheckState()
}

func (c *Cluster) determinePrimaryID() int {
	for _, node := range c.nodes {
		if node.isHealthy() {
			return node.ID
		}
	}
	return NoPrimaryVote
}
