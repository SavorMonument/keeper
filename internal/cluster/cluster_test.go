package cluster

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"testing"
	"time"

	"keeper/internal/drbd"
	"keeper/internal/hardware"
	"keeper/internal/notifier"
)

type fakeServiceHandler struct {
	startCalls int
	stopCalls  int
	running    []string
}

func (f *fakeServiceHandler) Init(_ context.Context) error   { return nil }
func (f *fakeServiceHandler) Update(_ context.Context) error { return nil }
func (f *fakeServiceHandler) Start(_ context.Context) error {
	f.startCalls++
	return nil
}
func (f *fakeServiceHandler) Stop(_ context.Context) error {
	f.stopCalls++
	return nil
}
func (f *fakeServiceHandler) GetRunningServices() []string {
	if f.running == nil {
		return []string{}
	}
	return f.running
}

type fakeNotifier struct{}

func (f *fakeNotifier) Start(_ context.Context) {}

func (f *fakeNotifier) SendNotification(_ notifier.Severity, _, _ string) {}

type fakeDrbdStatusGetter struct{}

func (f *fakeDrbdStatusGetter) GetStatus(_ string) (*drbd.DRBDStatus, error) {
	return &drbd.DRBDStatus{DiskState: "UpToDate"}, nil
}

type fakePublisher struct {
	events []*Event
	ch     chan *Event
}

func newFakePublisher() *fakePublisher {
	return &fakePublisher{ch: make(chan *Event, 100)}
}

func (f *fakePublisher) Start(_ context.Context, _ time.Duration, _ int) chan<- *Event {
	go func() {
		for e := range f.ch {
			f.events = append(f.events, e)
		}
	}()
	return f.ch
}

type fakeSubscriber struct {
	events []*Event
}

func (f *fakeSubscriber) subscribe(_ context.Context) <-chan *Event {
	ch := make(chan *Event, len(f.events))
	for _, e := range f.events {
		ch <- e
	}
	return ch
}

func makeFakeInterfaceAddrs(ips ...string) InterfaceAddrFunc {
	return func() ([]net.Addr, error) {
		addrs := make([]net.Addr, len(ips))
		for i, ip := range ips {
			addrs[i] = &net.IPNet{
				IP:   net.ParseIP(ip),
				Mask: net.CIDRMask(24, 32),
			}
		}
		return addrs, nil
	}
}

func newTestCluster(nodeCount int, thisNodeIdx int) *Cluster {
	nodes := make([]*Node, nodeCount)
	for i := range nodeCount {
		nodes[i] = &Node{
			ID:                  i,
			Hostname:            fmt.Sprintf("node-%d", i),
			IP:                  fmt.Sprintf("10.0.0.%d", i+1),
			VipInterface:        "eth0",
			State:               StateSecondary,
			HearthbeatThreshold: 15 * time.Second,
		}
	}

	sm := newClusterStateMachine()
	sm.startTimestamp = time.Now().Add(-InitializationDelay).Unix()

	return &Cluster{
		nodes:             nodes,
		localNodeProxy:    NewNodeProxy(nodes[thisNodeIdx]),
		hasQuorum:         false,
		stateMachine:      sm,
		gatewayAsWitness:  true,
		heartbeatInterval: 5 * time.Second,
		vip:               "10.0.0.100/24",
		gatewayChecker:    func(_ string, _ time.Duration) bool { return true },
		cpuChecker:        func(context.Context, time.Duration) (float64, error) { return 1.0, nil },
		ramChecker: func(context.Context) (hardware.MemorySnapshot, error) {
			return hardware.MemorySnapshot{UsedPercent: 1.0, UsedGB: 1.0, TotalGB: 8.0}, nil
		},
		diskChecker: func(context.Context, string) (hardware.DiskSnapshot, error) {
			return hardware.DiskSnapshot{FreeGB: 100.0, TotalGB: 200.0}, nil
		},
		serviceManager:   &fakeServiceHandler{},
		drbdManager:      &fakeDrbdStatusGetter{},
		notifService:     &fakeNotifier{},
		checkState:       make(chan struct{}, 1),
		gatewayURI:       "gateway.local:443",
		drbdResourceName: "cluster_storage",
		zmqPort:          5000,
	}
}

func setNodeHealthy(n *Node) {
	n.GatewayHealthy = true
	n.DRBDHealthy = true
	n.LastHeartbeat = time.Now().Unix()
}

func setNodeUnhealthy(n *Node) {
	n.GatewayHealthy = false
	n.DRBDHealthy = false
	n.LastHeartbeat = 0
}

func TestFindThisNode_MatchFound(t *testing.T) {
	nodes := []*Node{{ID: 0, IP: "10.0.0.1"}, {ID: 1, IP: "10.0.0.2"}, {ID: 2, IP: "10.0.0.3"}}
	idx, err := findThisNode(nodes, makeFakeInterfaceAddrs("192.168.1.1", "10.0.0.2"))
	if err != nil {
		t.Fatalf("findThisNode() returned unexpected error: %v", err)
	}
	if idx != 1 {
		t.Errorf("idx = %d, want 1", idx)
	}
}

func TestFindThisNode_NoMatch(t *testing.T) {
	nodes := []*Node{{ID: 0, IP: "10.0.0.1"}, {ID: 1, IP: "10.0.0.2"}, {ID: 2, IP: "10.0.0.3"}}
	_, err := findThisNode(nodes, makeFakeInterfaceAddrs("172.16.0.1", "172.16.0.2"))
	if !errors.Is(err, ErrThisNodeNotFound) {
		t.Errorf("findThisNode() error = %v, want ErrThisNodeNotFound", err)
	}
}

func TestFindThisNode_InterfaceError(t *testing.T) {
	nodes := []*Node{{ID: 0, IP: "10.0.0.1"}, {ID: 1, IP: "10.0.0.2"}}
	want := errors.New("interface enumeration failed")
	_, err := findThisNode(nodes, func() ([]net.Addr, error) { return nil, want })
	if !errors.Is(err, want) {
		t.Errorf("findThisNode() error = %v, want %v", err, want)
	}
}

func TestQuorumCheck(t *testing.T) {
	tests := []struct {
		name             string
		nodeCount        int
		thisNode         int
		gatewayAsWitness bool
		setupNodes       func(nodes []*Node)
		want             bool
	}{
		{
			name:             "3 nodes all healthy, gateway-as-witness",
			nodeCount:        3,
			thisNode:         0,
			gatewayAsWitness: true,
			setupNodes: func(nodes []*Node) {
				for _, n := range nodes {
					setNodeHealthy(n)
				}
			},
			want: true,
		},
		{
			name:             "3 nodes all healthy, no gateway-as-witness",
			nodeCount:        3,
			thisNode:         0,
			gatewayAsWitness: false,
			setupNodes: func(nodes []*Node) {
				for _, n := range nodes {
					setNodeHealthy(n)
				}
			},
			want: true,
		},
		{
			name:             "3 nodes only self healthy, gateway-as-witness (quorum=1, healthy=1)",
			nodeCount:        3,
			thisNode:         0,
			gatewayAsWitness: true,
			setupNodes: func(nodes []*Node) {
				setNodeHealthy(nodes[0])
				setNodeUnhealthy(nodes[1])
				setNodeUnhealthy(nodes[2])
			},
			want: true,
		},
		{
			name:             "3 nodes, 2 healthy (self + one other), no gateway-as-witness",
			nodeCount:        3,
			thisNode:         0,
			gatewayAsWitness: false,
			setupNodes: func(nodes []*Node) {
				setNodeHealthy(nodes[0])
				setNodeHealthy(nodes[1])
				setNodeUnhealthy(nodes[2])
			},
			want: true,
		},
		{
			name:             "single node, healthy",
			nodeCount:        1,
			thisNode:         0,
			gatewayAsWitness: true,
			setupNodes: func(nodes []*Node) {
				setNodeHealthy(nodes[0])
			},
			want: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newTestCluster(tt.nodeCount, tt.thisNode)
			c.gatewayAsWitness = tt.gatewayAsWitness
			tt.setupNodes(c.nodes)

			got := c.quorumCheck()
			if got != tt.want {
				t.Errorf("quorumCheck() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestShouldPromote(t *testing.T) {
	tests := []struct {
		name      string
		nodeCount int
		thisNode  int
		setupFunc func(c *Cluster)
		want      bool
	}{
		{
			name:      "eligible: secondary, healthy, no primary, highest priority",
			nodeCount: 3,
			thisNode:  0,
			setupFunc: func(c *Cluster) {
				c.hasQuorum = true
				setNodeHealthy(c.nodes[0])
				c.nodes[0].State = StateSecondary
				setNodeUnhealthy(c.nodes[1])
				setNodeUnhealthy(c.nodes[2])
			},
			want: true,
		},
		{
			name:      "not eligible: another healthy node is primary",
			nodeCount: 3,
			thisNode:  0,
			setupFunc: func(c *Cluster) {
				c.hasQuorum = true
				setNodeHealthy(c.nodes[0])
				c.nodes[0].State = StateSecondary
				setNodeHealthy(c.nodes[1])
				c.nodes[1].State = StatePrimary
			},
			want: false,
		},
		{
			name:      "not eligible: this node unhealthy",
			nodeCount: 3,
			thisNode:  0,
			setupFunc: func(c *Cluster) {
				c.hasQuorum = true
				setNodeUnhealthy(c.nodes[0])
				c.nodes[0].State = StateSecondary
			},
			want: false,
		},
		{
			name:      "not eligible: cluster unhealthy",
			nodeCount: 3,
			thisNode:  0,
			setupFunc: func(c *Cluster) {
				c.hasQuorum = false
				setNodeHealthy(c.nodes[0])
				c.nodes[0].State = StateSecondary
			},
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newTestCluster(tt.nodeCount, tt.thisNode)
			tt.setupFunc(c)

			got := c.stateMachine.shouldPromote(c.currentStateSnapshot())
			if got != tt.want {
				t.Errorf("stateMachine.shouldPromote() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestShouldDemote(t *testing.T) {
	tests := []struct {
		name      string
		setupFunc func(c *Cluster)
		want      bool
	}{
		{
			name: "primary + cluster unhealthy -> demote",
			setupFunc: func(c *Cluster) {
				c.hasQuorum = false
				c.nodes[0].State = StatePrimary
				setNodeHealthy(c.nodes[0])
			},
			want: true,
		},
		{
			name: "secondary -> no demote",
			setupFunc: func(c *Cluster) {
				c.hasQuorum = true
				c.nodes[0].State = StateSecondary
				setNodeHealthy(c.nodes[0])
			},
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newTestCluster(3, 0)
			tt.setupFunc(c)
			got := c.stateMachine.shouldDemote(c.currentStateSnapshot())
			if got != tt.want {
				t.Errorf("stateMachine.shouldDemote() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCheckIfThisNodeNeedsAStateChange_DemotionStopsService(t *testing.T) {
	c := newTestCluster(3, 0)
	sh := &fakeServiceHandler{}
	c.serviceManager = sh
	c.hasQuorum = true

	c.nodes[0].State = StatePrimary
	c.nodes[0].GatewayHealthy = false
	c.nodes[0].DRBDHealthy = true
	c.nodes[0].LastHeartbeat = time.Now().Unix()
	setNodeUnhealthy(c.nodes[1])
	setNodeUnhealthy(c.nodes[2])

	outCh := make(chan *Event, 10)
	c.checkAndDoStateChange(context.Background(), outCh)

	if c.nodes[0].State != StateDegraded {
		t.Errorf("role = %v, want RoleDegraded", c.nodes[0].State)
	}
	if sh.stopCalls != 1 {
		t.Errorf("Stop calls = %d, want 1", sh.stopCalls)
	}
	if len(outCh) != 2 {
		t.Fatalf("expected 2 events on outCh, got %d", len(outCh))
	}
}

func TestCheckIfThisNodeNeedsAStateChange_PromotionStartsService(t *testing.T) {
	c := newTestCluster(3, 0)
	sh := &fakeServiceHandler{}
	c.serviceManager = sh
	c.hasQuorum = true

	c.nodes[0].State = StateSecondary
	setNodeHealthy(c.nodes[0])
	setNodeUnhealthy(c.nodes[1])
	setNodeUnhealthy(c.nodes[2])

	outCh := make(chan *Event, 10)
	c.checkAndDoStateChange(context.Background(), outCh)

	if c.nodes[0].State != StatePrimary {
		t.Errorf("role = %v, want RolePrimary", c.nodes[0].State)
	}
	if sh.startCalls != 1 {
		t.Errorf("Start calls = %d, want 1", sh.startCalls)
	}
	if len(outCh) != 2 {
		t.Fatalf("expected 2 events on outCh, got %d", len(outCh))
	}
}

func TestCheckIfThisNodeNeedsAStateChange_NoChange(t *testing.T) {
	c := newTestCluster(3, 0)
	sh := &fakeServiceHandler{}
	c.serviceManager = sh
	c.hasQuorum = true

	c.nodes[0].State = StateSecondary
	c.stateMachine.state = machineStateSecondary
	setNodeHealthy(c.nodes[0])
	setNodeHealthy(c.nodes[1])
	c.nodes[1].State = StatePrimary
	setNodeUnhealthy(c.nodes[2])

	outCh := make(chan *Event, 10)
	c.checkAndDoStateChange(context.Background(), outCh)

	if c.nodes[0].State != StateSecondary {
		t.Errorf("role = %v, want RoleSecondary", c.nodes[0].State)
	}
	if sh.startCalls != 0 || sh.stopCalls != 0 {
		t.Errorf("expected no service calls, got start=%d stop=%d", sh.startCalls, sh.stopCalls)
	}
	if len(outCh) != 0 {
		t.Errorf("expected 0 events on outCh, got %d", len(outCh))
	}
}

func TestSendState(t *testing.T) {
	c := newTestCluster(3, 1)
	c.nodes[1].GatewayHealthy = true
	c.nodes[1].DRBDHealthy = true
	c.nodes[1].State = StatePrimary

	outCh := make(chan *Event, 10)
	c.broadcastLocalNodeState(outCh)

	if len(outCh) != 1 {
		t.Fatalf("expected 1 event, got %d", len(outCh))
	}

	event := <-outCh
	if event.Type != NodeStateEvent {
		t.Errorf("event.Type = %v, want NodeStateEvent", event.Type)
	}

	d, err := event.ParseNodeStateEventData()
	if err != nil {
		t.Fatalf("ParseNodeStateEventData: %v", err)
	}
	if d.ID != 1 {
		t.Errorf("ID = %v, want 1", d.ID)
	}
	if !d.GatewayHealthy {
		t.Errorf("GatewayHealthy = false, want true")
	}
	if !d.DRBDHealthy {
		t.Errorf("DRBDHealthy = false, want true")
	}
	if d.Role != StatePrimary {
		t.Errorf("Role = %v, want RolePrimary", d.Role)
	}
}

func TestStart_ProcessesNodeStateEvent(t *testing.T) {
	c := newTestCluster(3, 0)
	c.eventPublisher = newFakePublisher()
	c.eventSubscriber = &fakeSubscriber{events: []*Event{{
		Type: NodeStateEvent,
		Data: map[string]any{
			"id":               json.Number("1"),
			"gateway_healthy":  true,
			"drbd_healthy":     true,
			"forced_unhealthy": false,
			"role":             json.Number(fmt.Sprintf("%d", StatePrimary)),
		},
	}}}

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	_ = c.Start(ctx)

	if !c.nodes[1].GatewayHealthy {
		t.Error("node 1 gatewayHealthy should be true after NodeState event")
	}
	if !c.nodes[1].DRBDHealthy {
		t.Error("node 1 drbdHealthy should be true after NodeState event")
	}
	if c.nodes[1].State != StatePrimary {
		t.Errorf("node 1 role = %v, want RolePrimary", c.nodes[1].State)
	}
}

func TestStart_ProcessesHeartbeatEvent(t *testing.T) {
	c := newTestCluster(3, 0)
	c.eventPublisher = newFakePublisher()

	now := time.Now().Unix()
	c.eventSubscriber = &fakeSubscriber{events: []*Event{{
		Type: HeartbeatEvent,
		Data: map[string]any{
			"id":        json.Number("2"),
			"timestamp": json.Number(fmt.Sprintf("%d", now)),
		},
	}}}

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	_ = c.Start(ctx)

	if c.nodes[2].LastHeartbeat != now {
		t.Errorf("node 2 lastHeartbeat = %d, want %d", c.nodes[2].LastHeartbeat, now)
	}
}

func TestStart_ProcessesRequestStateEvent(t *testing.T) {
	c := newTestCluster(3, 0)
	fp := newFakePublisher()
	c.eventPublisher = fp
	c.eventSubscriber = &fakeSubscriber{events: []*Event{{Type: RequestStateEvent, Data: map[string]any{}}}}

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	_ = c.Start(ctx)

	time.Sleep(50 * time.Millisecond)
	if len(fp.events) == 0 {
		t.Error("expected at least one event published in response to RequestState")
	}
}

func TestStart_ProcessesExternalCommandEvent(t *testing.T) {
	c := newTestCluster(3, 0)
	c.eventPublisher = newFakePublisher()
	c.eventSubscriber = &fakeSubscriber{events: []*Event{{
		Type: ExtenalCommandEvent,
		Data: map[string]any{
			"id":      json.Number("0"),
			"command": json.Number(fmt.Sprintf("%d", ForceUnhleathyECommand)),
		},
	}}}

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	_ = c.Start(ctx)

	if !c.nodes[0].ForceUnhealthy {
		t.Error("node 0 ForceUnhealthy should be true after external command event")
	}
}

func TestStart_ProcessesExternalCommandClearEvent(t *testing.T) {
	c := newTestCluster(3, 0)
	c.nodes[0].ForceUnhealthy = true
	c.eventPublisher = newFakePublisher()
	c.eventSubscriber = &fakeSubscriber{events: []*Event{{
		Type: ExtenalCommandEvent,
		Data: map[string]any{
			"id":      json.Number("0"),
			"command": json.Number(fmt.Sprintf("%d", ForceUnhleathyClearECommand)),
		},
	}}}

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	_ = c.Start(ctx)

	if c.nodes[0].ForceUnhealthy {
		t.Error("node 0 ForceUnhealthy should be false after external clear command event")
	}
}
