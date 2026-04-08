package app

import (
	"fmt"
	"sync"
	"time"

	"keeper/internal/cluster"
	"keeper/internal/config"
	"keeper/internal/hardware"
	"keeper/internal/util"
)

const maxLogLines = 200

type nodeView struct {
	ID              int
	Hostname        string
	IP              string
	State           cluster.State
	PrimaryVoteID   int
	GatewayHealthy  bool
	DRBDHealthy     bool
	ForcedUnhealthy bool
	CPUSnapshot     float64
	MemorySnapshot  hardware.MemorySnapshot
	DiskSnapshots   []hardware.DiskSnapshot
	RunningServices []string
	LastUpdate      time.Time
}

func (n *nodeView) isHealthy() bool {
	return n.GatewayHealthy && n.DRBDHealthy && !n.ForcedUnhealthy
}

type dashboardModel struct {
	mu      sync.RWMutex
	nodes   []*nodeView
	logText util.RollingSlice[string]
	started time.Time
}

func newDashboardModelFromConfig(cfg *config.Config) *dashboardModel {
	m := &dashboardModel{
		nodes:   make([]*nodeView, len(cfg.Nodes)),
		started: time.Now(),
		logText: *util.NewRollingSlice[string](maxLogLines),
	}

	for i, n := range cfg.Nodes {
		m.nodes[i] = &nodeView{
			ID:       i,
			Hostname: n.Name,
			IP:       n.IP,
			State:    cluster.StateUnknown,
		}
	}

	return m
}

func (m *dashboardModel) updateNodeFromStateEvent(event *cluster.Event) error {
	typed, err := event.ParseNodeStateEventData()
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	node := m.nodes[typed.ID]

	node.State = typed.Role
	node.PrimaryVoteID = typed.PrimaryVoteID
	node.GatewayHealthy = typed.GatewayHealthy
	node.DRBDHealthy = typed.DRBDHealthy
	node.ForcedUnhealthy = typed.ForcedUnhealthy
	node.CPUSnapshot = typed.CPUSnapshot
	node.MemorySnapshot = typed.MemorySnapshot
	node.DiskSnapshots = typed.DiskSnapshots
	node.RunningServices = typed.RunningServices
	node.LastUpdate = time.Now()

	return nil
}

func (m *dashboardModel) updateNodeFromHearthbeatEvent(event *cluster.Event) error {
	typed, err := event.ParseHeartbeatEventData()
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	node := m.nodes[typed.ID]
	node.LastUpdate = time.Unix(typed.Timestamp, 0)

	return nil
}

func (m *dashboardModel) appendLogf(format string, args ...any) {
	m.mu.Lock()
	defer m.mu.Unlock()

	line := fmt.Sprintf("%s %s", time.Now().Format("15:04:05"), fmt.Sprintf(format, args...))

	m.logText.Add(line)
}

func (m *dashboardModel) snapshot() ([]*nodeView, []string, time.Time) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	nodes := make([]*nodeView, len(m.nodes))
	for i, n := range m.nodes {
		if n == nil {
			continue
		}
		clone := *n
		clone.RunningServices = append([]string(nil), n.RunningServices...)
		clone.DiskSnapshots = append([]hardware.DiskSnapshot(nil), n.DiskSnapshots...)
		nodes[i] = &clone
	}

	return nodes, m.logText.AsSlice(), m.started
}
