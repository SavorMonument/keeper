package cluster

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"testing"
	"time"

	"keeper/internal/config"
)

// --- Test doubles ---

// mockVIPManager records calls to AddVIP/DelVIP.
type mockVIPManager struct {
	addCalls []vipCall
	delCalls []vipCall
	addErr   error
	delErr   error
}

type vipCall struct {
	ifaceName string
	vipAddr   string
}

func (m *mockVIPManager) AddVIP(ifaceName, vipAddr string) error {
	m.addCalls = append(m.addCalls, vipCall{ifaceName, vipAddr})
	return m.addErr
}

func (m *mockVIPManager) DelVIP(ifaceName, vipAddr string) error {
	m.delCalls = append(m.delCalls, vipCall{ifaceName, vipAddr})
	return m.delErr
}

// fakePublisher implements ClusterEventsPublisher for tests.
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

// makeFakeInterfaceAddrs creates an InterfaceAddrFunc that returns the given IPs as /24 IPNets.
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

// --- Helper to build test clusters ---

// newTestCluster builds a Cluster with n nodes, all with default state.
// thisNode is set to the given index. All dependencies are faked.
// Nodes start with RoleSecondary (matching NewClusterFromConfig behavior).
func newTestCluster(nodeCount int, thisNodeIdx int) *Cluster {
	nodes := make([]*Node, nodeCount)
	for i := range nodeCount {
		nodes[i] = &Node{
			ID:                  i,
			Hostname:            fmt.Sprintf("node-%d", i),
			IP:                  fmt.Sprintf("10.0.0.%d", i+1),
			VipInterface:        "eth0",
			Role:                RoleSecondary,
			HearthbeatThreshold: 15 * time.Second, // 5s interval * 3
		}
	}

	return &Cluster{
		nodes:             nodes,
		thisNode:          thisNodeIdx,
		state:             StateUnknown,
		gatewayAsWitness:  true,
		heartbeatInterval: 5 * time.Second,
		vip:               "10.0.0.100/24",
		vipManager:        &mockVIPManager{},
		gatewayChecker:    func(_ string, _ time.Duration) bool { return true },
		interfaceAddrs:    makeFakeInterfaceAddrs("10.0.0.1"),
	}
}

// setNodeHealthy marks a node as gateway-healthy with a recent heartbeat.
// Since isHealthy() = GatewayHealthy && isReachable(), both must be set.
func setNodeHealthy(n *Node) {
	n.GatewayHealthy = true
	n.LastHeartbeat = time.Now().Unix()
}

// setNodeUnhealthy marks a node as gateway-unhealthy with a stale heartbeat.
func setNodeUnhealthy(n *Node) {
	n.GatewayHealthy = false
	n.LastHeartbeat = 0
}

// --- findThisNode tests ---

func TestFindThisNode_MatchFound(t *testing.T) {
	c := newTestCluster(3, 0)
	// Node 1 has IP 10.0.0.2 — make interface addrs return that
	c.interfaceAddrs = makeFakeInterfaceAddrs("192.168.1.1", "10.0.0.2")

	err := c.findThisNode()
	if err != nil {
		t.Fatalf("findThisNode() returned unexpected error: %v", err)
	}
	if c.thisNode != 1 {
		t.Errorf("thisNode = %d, want 1", c.thisNode)
	}
}

func TestFindThisNode_NoMatch(t *testing.T) {
	c := newTestCluster(3, 0)
	c.interfaceAddrs = makeFakeInterfaceAddrs("172.16.0.1", "172.16.0.2")

	err := c.findThisNode()
	if !errors.Is(err, ErrThisNodeNotFound) {
		t.Errorf("findThisNode() error = %v, want ErrThisNodeNotFound", err)
	}
}

func TestFindThisNode_InterfaceError(t *testing.T) {
	c := newTestCluster(3, 0)
	expectedErr := errors.New("interface enumeration failed")
	c.interfaceAddrs = func() ([]net.Addr, error) {
		return nil, expectedErr
	}

	err := c.findThisNode()
	if !errors.Is(err, expectedErr) {
		t.Errorf("findThisNode() error = %v, want %v", err, expectedErr)
	}
}

// --- quorumCheck tests ---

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
			want: true, // quorum = 3/2 = 1, healthy = 1 >= 1
		},
		{
			name:             "3 nodes, 2 healthy (self + one other), gateway-as-witness",
			nodeCount:        3,
			thisNode:         0,
			gatewayAsWitness: true,
			setupNodes: func(nodes []*Node) {
				setNodeHealthy(nodes[0])
				setNodeHealthy(nodes[1])
				setNodeUnhealthy(nodes[2])
			},
			want: true, // quorum=1, healthy=2 >= 1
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
			want: true, // quorum=2, healthy=2 >= 2
		},
		{
			name:             "single node, healthy",
			nodeCount:        1,
			thisNode:         0,
			gatewayAsWitness: true,
			setupNodes: func(nodes []*Node) {
				setNodeHealthy(nodes[0])
			},
			want: true, // quorum = 1/2 = 0, healthy = 1 >= 0
		},
		{
			name:             "single node, unhealthy (quorum=0, 0 >= 0 passes)",
			nodeCount:        1,
			thisNode:         0,
			gatewayAsWitness: true,
			setupNodes: func(nodes []*Node) {
				setNodeUnhealthy(nodes[0])
			},
			want: true, // quorum = 1/2 = 0, healthy = 0, but 0 >= 0 is true
		},
		{
			name:             "3 nodes, self healthy but others unreachable (stale heartbeat)",
			nodeCount:        3,
			thisNode:         0,
			gatewayAsWitness: true,
			setupNodes: func(nodes []*Node) {
				setNodeHealthy(nodes[0])
				// Others have gateway healthy but stale heartbeats → isHealthy() = false
				nodes[1].GatewayHealthy = true
				nodes[1].LastHeartbeat = time.Now().Add(-60 * time.Second).Unix()
				nodes[2].GatewayHealthy = true
				nodes[2].LastHeartbeat = time.Now().Add(-60 * time.Second).Unix()
			},
			want: true, // quorum=1, only self healthy → 1 >= 1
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

// --- shouldPromote tests ---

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
				c.state = StateHealthy
				setNodeHealthy(c.nodes[0])
				c.nodes[0].Role = RoleSecondary
				// Others are unhealthy/unreachable
				setNodeUnhealthy(c.nodes[1])
				setNodeUnhealthy(c.nodes[2])
			},
			want: true,
		},
		{
			name:      "not eligible: lower priority (higher-priority node is healthy)",
			nodeCount: 3,
			thisNode:  1,
			setupFunc: func(c *Cluster) {
				c.state = StateHealthy
				setNodeHealthy(c.nodes[0])
				c.nodes[0].Role = RoleSecondary
				setNodeHealthy(c.nodes[1])
				c.nodes[1].Role = RoleSecondary
				setNodeUnhealthy(c.nodes[2])
			},
			want: false,
		},
		{
			name:      "not eligible: another healthy node is primary",
			nodeCount: 3,
			thisNode:  0,
			setupFunc: func(c *Cluster) {
				c.state = StateHealthy
				setNodeHealthy(c.nodes[0])
				c.nodes[0].Role = RoleSecondary
				setNodeHealthy(c.nodes[1])
				c.nodes[1].Role = RolePrimary
				setNodeUnhealthy(c.nodes[2])
			},
			want: false,
		},
		{
			name:      "eligible: another node is primary but unhealthy (unreachable)",
			nodeCount: 3,
			thisNode:  0,
			setupFunc: func(c *Cluster) {
				c.state = StateHealthy
				setNodeHealthy(c.nodes[0])
				c.nodes[0].Role = RoleSecondary
				// Node 1 is primary but unreachable
				c.nodes[1].Role = RolePrimary
				c.nodes[1].GatewayHealthy = true
				c.nodes[1].LastHeartbeat = 0 // stale → isHealthy() = false
				setNodeUnhealthy(c.nodes[2])
			},
			want: true,
		},
		{
			name:      "not eligible: this node unhealthy",
			nodeCount: 3,
			thisNode:  0,
			setupFunc: func(c *Cluster) {
				c.state = StateHealthy
				setNodeUnhealthy(c.nodes[0])
				c.nodes[0].Role = RoleSecondary
			},
			want: false,
		},
		{
			name:      "not eligible: cluster unhealthy",
			nodeCount: 3,
			thisNode:  0,
			setupFunc: func(c *Cluster) {
				c.state = StateUnhealthy
				setNodeHealthy(c.nodes[0])
				c.nodes[0].Role = RoleSecondary
			},
			want: false,
		},
		{
			name:      "not eligible: already primary",
			nodeCount: 3,
			thisNode:  0,
			setupFunc: func(c *Cluster) {
				c.state = StateHealthy
				setNodeHealthy(c.nodes[0])
				c.nodes[0].Role = RolePrimary
			},
			want: false,
		},
		{
			name:      "eligible: thisNode=1, node 0 unreachable",
			nodeCount: 3,
			thisNode:  1,
			setupFunc: func(c *Cluster) {
				c.state = StateHealthy
				// Node 0 has higher priority but is unreachable
				c.nodes[0].GatewayHealthy = true
				c.nodes[0].LastHeartbeat = 0 // stale
				c.nodes[0].Role = RoleSecondary
				setNodeHealthy(c.nodes[1])
				c.nodes[1].Role = RoleSecondary
				setNodeUnhealthy(c.nodes[2])
			},
			want: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newTestCluster(tt.nodeCount, tt.thisNode)
			tt.setupFunc(c)

			got := c.shouldPromote()
			if got != tt.want {
				t.Errorf("shouldPromote() = %v, want %v", got, tt.want)
			}
		})
	}
}

// --- shouldDemote tests ---

func TestShouldDemote(t *testing.T) {
	tests := []struct {
		name      string
		setupFunc func(c *Cluster)
		want      bool
	}{
		{
			name: "primary + cluster unhealthy → demote",
			setupFunc: func(c *Cluster) {
				c.state = StateUnhealthy
				c.nodes[0].Role = RolePrimary
				setNodeHealthy(c.nodes[0])
			},
			want: true,
		},
		{
			name: "primary + node unhealthy → demote",
			setupFunc: func(c *Cluster) {
				c.state = StateHealthy
				c.nodes[0].Role = RolePrimary
				setNodeUnhealthy(c.nodes[0])
			},
			want: true,
		},
		{
			name: "primary + both healthy, no higher-priority secondary → no demote",
			setupFunc: func(c *Cluster) {
				c.state = StateHealthy
				c.nodes[0].Role = RolePrimary
				setNodeHealthy(c.nodes[0])
				// Other nodes are unhealthy
				setNodeUnhealthy(c.nodes[1])
				setNodeUnhealthy(c.nodes[2])
			},
			want: false,
		},
		{
			name: "secondary → never demote",
			setupFunc: func(c *Cluster) {
				c.state = StateUnhealthy
				c.nodes[0].Role = RoleSecondary
				setNodeUnhealthy(c.nodes[0])
			},
			want: false,
		},
		{
			name: "primary + higher-priority secondary is healthy → demote",
			setupFunc: func(c *Cluster) {
				// thisNode=0 is checked, but let's use thisNode=1 as primary
				// Node 0 (higher priority) is secondary and healthy → should demote node 1
			},
			want: false, // placeholder, tested via next case
		},
	}

	// Replace the last placeholder with a proper test
	tests[4] = struct {
		name      string
		setupFunc func(c *Cluster)
		want      bool
	}{
		name: "primary (node 1) + higher-priority secondary (node 0) is healthy → demote",
		setupFunc: func(c *Cluster) {
			c.state = StateHealthy
			setNodeHealthy(c.nodes[0])
			c.nodes[0].Role = RoleSecondary
			setNodeHealthy(c.nodes[1])
			c.nodes[1].Role = RolePrimary
			setNodeUnhealthy(c.nodes[2])
		},
		want: true,
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newTestCluster(3, 0)
			// For the higher-priority demotion test, set thisNode=1
			if tt.name == "primary (node 1) + higher-priority secondary (node 0) is healthy → demote" {
				c.thisNode = 1
			}
			tt.setupFunc(c)

			got := c.shouldDemote()
			if got != tt.want {
				t.Errorf("shouldDemote() = %v, want %v", got, tt.want)
			}
		})
	}
}

// --- checkIfThisNodeNeedsAStateChange tests ---

func TestCheckIfThisNodeNeedsAStateChange_Demotion(t *testing.T) {
	c := newTestCluster(3, 0)
	vm := &mockVIPManager{}
	c.vipManager = vm

	// Setup: node 0 is Primary, but gateway unhealthy → should demote
	c.nodes[0].Role = RolePrimary
	// Make node 0 unhealthy (gateway down) but reachable
	c.nodes[0].GatewayHealthy = false
	c.nodes[0].LastHeartbeat = time.Now().Unix()
	setNodeUnhealthy(c.nodes[1])
	setNodeUnhealthy(c.nodes[2])

	outCh := make(chan *Event, 10)
	c.checkIfThisNodeNeedsAStateChange(context.Background(), outCh)

	// Verify: role changed to Secondary
	if c.nodes[0].Role != RoleSecondary {
		t.Errorf("role = %v, want RoleSecondary", c.nodes[0].Role)
	}

	// Verify: DelVIP was called
	if len(vm.delCalls) != 1 {
		t.Fatalf("DelVIP called %d times, want 1", len(vm.delCalls))
	}
	if vm.delCalls[0].ifaceName != "eth0" {
		t.Errorf("DelVIP ifaceName = %q, want %q", vm.delCalls[0].ifaceName, "eth0")
	}

	// Verify: state event was sent
	if len(outCh) != 1 {
		t.Fatalf("expected 1 event on outCh, got %d", len(outCh))
	}
	event := <-outCh
	if event.Type != NodeStateEvent {
		t.Errorf("event.Type = %v, want NodeStateEvent", event.Type)
	}
}

func TestCheckIfThisNodeNeedsAStateChange_Promotion(t *testing.T) {
	c := newTestCluster(3, 0)
	c.gatewayAsWitness = true
	vm := &mockVIPManager{}
	c.vipManager = vm

	// Setup: node 0 is Secondary, healthy, no one is primary, highest priority
	c.nodes[0].Role = RoleSecondary
	setNodeHealthy(c.nodes[0])
	setNodeUnhealthy(c.nodes[1])
	setNodeUnhealthy(c.nodes[2])

	outCh := make(chan *Event, 10)
	c.checkIfThisNodeNeedsAStateChange(context.Background(), outCh)

	// Verify: role changed to Primary
	if c.nodes[0].Role != RolePrimary {
		t.Errorf("role = %v, want RolePrimary", c.nodes[0].Role)
	}

	// Verify: AddVIP was called
	if len(vm.addCalls) != 1 {
		t.Fatalf("AddVIP called %d times, want 1", len(vm.addCalls))
	}
	if vm.addCalls[0].vipAddr != c.vip {
		t.Errorf("AddVIP vipAddr = %q, want %q", vm.addCalls[0].vipAddr, c.vip)
	}

	// Verify: state event was sent
	if len(outCh) != 1 {
		t.Fatalf("expected 1 event on outCh, got %d", len(outCh))
	}
	event := <-outCh
	if event.Type != NodeStateEvent {
		t.Errorf("event.Type = %v, want NodeStateEvent", event.Type)
	}
}

func TestCheckIfThisNodeNeedsAStateChange_NoChange(t *testing.T) {
	c := newTestCluster(3, 0)
	c.gatewayAsWitness = true
	vm := &mockVIPManager{}
	c.vipManager = vm

	// Setup: node 0 is Secondary, healthy, but node 1 is healthy Primary → no promote, no demote
	c.nodes[0].Role = RoleSecondary
	setNodeHealthy(c.nodes[0])
	setNodeHealthy(c.nodes[1])
	c.nodes[1].Role = RolePrimary
	setNodeUnhealthy(c.nodes[2])

	outCh := make(chan *Event, 10)
	c.checkIfThisNodeNeedsAStateChange(context.Background(), outCh)

	// Verify: role unchanged
	if c.nodes[0].Role != RoleSecondary {
		t.Errorf("role = %v, want RoleSecondary", c.nodes[0].Role)
	}

	// Verify: no VIP calls
	if len(vm.addCalls) != 0 {
		t.Errorf("AddVIP called %d times, want 0", len(vm.addCalls))
	}
	if len(vm.delCalls) != 0 {
		t.Errorf("DelVIP called %d times, want 0", len(vm.delCalls))
	}

	// Verify: no events sent
	if len(outCh) != 0 {
		t.Errorf("expected 0 events on outCh, got %d", len(outCh))
	}
}

func TestCheckIfThisNodeNeedsAStateChange_DemotesUnreachableToUnknown(t *testing.T) {
	c := newTestCluster(3, 0)
	vm := &mockVIPManager{}
	c.vipManager = vm

	// Setup: node 0 is healthy secondary, node 1 is primary but unreachable
	setNodeHealthy(c.nodes[0])
	c.nodes[0].Role = RoleSecondary
	c.nodes[1].Role = RolePrimary
	c.nodes[1].GatewayHealthy = true
	c.nodes[1].LastHeartbeat = 0 // unreachable
	setNodeUnhealthy(c.nodes[2])

	outCh := make(chan *Event, 10)
	c.checkIfThisNodeNeedsAStateChange(context.Background(), outCh)

	// Verify: unreachable nodes were demoted to RoleUnknown
	if c.nodes[1].Role != RoleUnknown {
		t.Errorf("node 1 role = %v, want RoleUnknown", c.nodes[1].Role)
	}
	if c.nodes[2].Role != RoleUnknown {
		t.Errorf("node 2 role = %v, want RoleUnknown", c.nodes[2].Role)
	}

	// Verify: node 0 should have been promoted since no healthy primary exists
	if c.nodes[0].Role != RolePrimary {
		t.Errorf("node 0 role = %v, want RolePrimary (should promote after unreachable primary demoted)", c.nodes[0].Role)
	}
}

// --- sendState tests ---

func TestSendState(t *testing.T) {
	c := newTestCluster(3, 1)
	c.nodes[1].GatewayHealthy = true
	c.nodes[1].Role = RolePrimary

	outCh := make(chan *Event, 10)
	c.sendStateToNodes(outCh)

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
	if d.Role != RolePrimary {
		t.Errorf("Role = %v, want RolePrimary", d.Role)
	}
}

// --- Start loop integration tests ---

func TestStart_FindThisNodeFailure(t *testing.T) {
	c := newTestCluster(3, 0)
	c.interfaceAddrs = makeFakeInterfaceAddrs("172.16.0.1") // no match

	ctx := t.Context()

	err := c.Start(ctx)
	if err == nil {
		t.Fatal("Start() should have returned an error")
	}
	if !errors.Is(err, ErrThisNodeNotFound) {
		t.Errorf("Start() error = %v, should wrap ErrThisNodeNotFound", err)
	}
}

// fakeSubscriber implements ClusterEventsSubscriber for testing the main event loop.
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

func TestStart_ProcessesNodeStateEvent(t *testing.T) {
	c := newTestCluster(3, 0)
	c.interfaceAddrs = makeFakeInterfaceAddrs("10.0.0.1")
	c.eventPublisher = newFakePublisher()
	c.eventSubscriber = &fakeSubscriber{
		events: []*Event{
			{
				Type: NodeStateEvent,
				Data: map[string]any{
					"id":             json.Number("1"),
					"gatewayHealthy": true,
					"role":           json.Number(fmt.Sprintf("%d", RolePrimary)),
				},
			},
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	_ = c.Start(ctx)

	// Verify: node 1's state was updated
	if !c.nodes[1].GatewayHealthy {
		t.Error("node 1 gatewayHealthy should be true after NodeState event")
	}
	if c.nodes[1].Role != RolePrimary {
		t.Errorf("node 1 role = %v, want RolePrimary", c.nodes[1].Role)
	}
}

func TestStart_ProcessesHeartbeatEvent(t *testing.T) {
	c := newTestCluster(3, 0)
	c.interfaceAddrs = makeFakeInterfaceAddrs("10.0.0.1")
	c.eventPublisher = newFakePublisher()

	now := time.Now().Unix()
	c.eventSubscriber = &fakeSubscriber{
		events: []*Event{
			{
				Type: HeartbeatEvent,
				Data: map[string]any{
					"id":        json.Number("2"),
					"timestamp": json.Number(fmt.Sprintf("%d", now)),
				},
			},
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	_ = c.Start(ctx)

	// Verify: node 2's heartbeat was updated
	if c.nodes[2].LastHeartbeat != now {
		t.Errorf("node 2 lastHeartbeat = %d, want %d", c.nodes[2].LastHeartbeat, now)
	}
}

func TestStart_ProcessesRequestStateEvent(t *testing.T) {
	c := newTestCluster(3, 0)
	c.interfaceAddrs = makeFakeInterfaceAddrs("10.0.0.1")
	fp := newFakePublisher()
	c.eventPublisher = fp
	c.eventSubscriber = &fakeSubscriber{
		events: []*Event{
			{
				Type: RequestStateEvent,
				Data: map[string]any{},
			},
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	_ = c.Start(ctx)

	// Verify: a state event was published in response to RequestState
	// The fakePublisher collects events asynchronously, give it a moment
	time.Sleep(50 * time.Millisecond)
	if len(fp.events) == 0 {
		t.Error("expected at least one event published in response to RequestState")
	}
}

// --- NewClusterFromConfig test ---

func TestNewClusterFromConfig(t *testing.T) {
	cfg := &config.Config{
		Nodes: []struct {
			Name         string `yaml:"name"`
			IP           string `yaml:"ip"`
			VIPInterface string `yaml:"vip_interface"`
			SSHUser      string `yaml:"ssh_user"`
			DRDBDisk     string `yaml:"drbd_disk"`
		}{
			{Name: "node-0", IP: "10.0.0.1", VIPInterface: "eth0"},
			{Name: "node-1", IP: "10.0.0.2", VIPInterface: "eth0"},
		},
		Cluster: struct {
			HearthbeatIntervalSec int    `yaml:"heartbeat_interval_sec"`
			IP                    string `yaml:"ip"`
			StoragePath           string `yaml:"storage_path"`
			ServiceRepoURL        string `yaml:"service_repo_url"`
			GatewayAsWitness      bool   `yaml:"gateway_as_witness"`
			ZMQStartPort          int    `yaml:"zmq_start_port"`
		}{
			HearthbeatIntervalSec: 5,
			IP:                    "10.0.0.100/24",
			StoragePath:           "/data",
			GatewayAsWitness:      true,
			ZMQStartPort:          5000,
		},
		GatewayURI:  "gw.example.com:443",
		InstallPath: "/opt/keeper",
	}

	c, _ := NewClusterFromConfig(cfg)

	if len(c.nodes) != 2 {
		t.Fatalf("nodes count = %d, want 2", len(c.nodes))
	}
	if c.nodes[0].Hostname != "node-0" {
		t.Errorf("nodes[0].hostname = %q, want %q", c.nodes[0].Hostname, "node-0")
	}
	if c.nodes[0].Role != RoleSecondary {
		t.Errorf("nodes[0].Role = %v, want RoleSecondary", c.nodes[0].Role)
	}
	if c.nodes[0].HearthbeatThreshold != 15*time.Second {
		t.Errorf("nodes[0].HearthbeatThreshold = %v, want 15s", c.nodes[0].HearthbeatThreshold)
	}
	if c.heartbeatInterval != 5*time.Second {
		t.Errorf("heartbeatInterval = %v, want 5s", c.heartbeatInterval)
	}
	if c.vip != "10.0.0.100/24" {
		t.Errorf("vip = %q, want %q", c.vip, "10.0.0.100/24")
	}
	if c.zmqStarPort != 5000 {
		t.Errorf("zmqStarPort = %d, want 5000", c.zmqStarPort)
	}
	if c.gatewayAsWitness != true {
		t.Error("gatewayAsWitness should be true")
	}
	if c.vipManager == nil {
		t.Error("vipManager should not be nil")
	}
	if c.gatewayChecker == nil {
		t.Error("gatewayChecker should not be nil")
	}
	if c.interfaceAddrs == nil {
		t.Error("interfaceAddrs should not be nil")
	}
}

// --- demoteUnreachableToUnknown tests ---

func TestDemoteUnreachableToUnknown(t *testing.T) {
	c := newTestCluster(3, 0)
	setNodeHealthy(c.nodes[0])
	c.nodes[0].Role = RolePrimary

	// Node 1: reachable secondary
	setNodeHealthy(c.nodes[1])
	c.nodes[1].Role = RoleSecondary

	// Node 2: unreachable secondary
	c.nodes[2].GatewayHealthy = true
	c.nodes[2].LastHeartbeat = 0 // stale
	c.nodes[2].Role = RoleSecondary

	c.setUnreachableNodesToUnknown()

	if c.nodes[0].Role != RolePrimary {
		t.Errorf("node 0 role = %v, want RolePrimary (still reachable)", c.nodes[0].Role)
	}
	if c.nodes[1].Role != RoleSecondary {
		t.Errorf("node 1 role = %v, want RoleSecondary (still reachable)", c.nodes[1].Role)
	}
	if c.nodes[2].Role != RoleUnknown {
		t.Errorf("node 2 role = %v, want RoleUnknown (unreachable)", c.nodes[2].Role)
	}
}
