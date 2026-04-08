package cluster

import (
	"time"

	"keeper/internal/hardware"
)

type NodeProxy struct {
	node *Node
}

func NewNodeProxy(
	node *Node,
) *NodeProxy {
	return &NodeProxy{
		node: node,
	}
}

func (p *NodeProxy) ID() int {
	return p.node.ID
}

func (p *NodeProxy) IP() string {
	return p.node.IP
}

func (p *NodeProxy) SetState(
	outgoingEventCh chan<- *Event,
	serviceManager ServiceHandler,
	state State,
) {
	p.node.State = state
	p.broadcastNodeState(outgoingEventCh, serviceManager)
}

func (p *NodeProxy) State() State {
	return p.node.State
}

func (p *NodeProxy) CPUSnapshot() float64 {
	return p.node.CPUSnapshot
}

func (p *NodeProxy) SetCPUSnapshot(
	snapshot float64,
) {
	p.node.CPUSnapshot = snapshot
}

func (p *NodeProxy) MemorySnapshot() hardware.MemorySnapshot {
	return p.node.MemorySnapshot
}

func (p *NodeProxy) SetMemorySnapshot(
	snapshot hardware.MemorySnapshot,
) {
	p.node.MemorySnapshot = snapshot
}

func (p *NodeProxy) SetDiskSnapshots(
	snapshots []hardware.DiskSnapshot,
) {
	p.node.DiskSnapshots = snapshots
}

func (p *NodeProxy) DiskSnapshots() []hardware.DiskSnapshot {
	return p.node.DiskSnapshots
}

func (p *NodeProxy) SetPrimaryVoteID(
	outgoingEventCh chan<- *Event,
	serviceManager ServiceHandler,
	voteID int,
) {
	if p.node.PrimaryVoteID != voteID {
		p.node.PrimaryVoteID = voteID
		p.broadcastNodeState(outgoingEventCh, serviceManager)
	}
}

func (p *NodeProxy) SetGatewayHealth(
	outgoingEventCh chan<- *Event,
	serviceManager ServiceHandler,
	health bool,
) {
	p.node.GatewayHealthy = health
	p.broadcastNodeState(outgoingEventCh, serviceManager)
}

func (p *NodeProxy) SetDRBDHealth(
	outgoingEventCh chan<- *Event,
	serviceManager ServiceHandler,
	health bool,
) {
	p.node.DRBDHealthy = health
	p.broadcastNodeState(outgoingEventCh, serviceManager)
}

func (p *NodeProxy) SetForceUnhealthy(
	outgoingEventCh chan<- *Event,
	serviceManager ServiceHandler,
	force bool,
) {
	p.node.ForceUnhealthy = force
	p.broadcastNodeState(outgoingEventCh, serviceManager)
}

func (p *NodeProxy) IsHealthy() bool {
	return p.node.isHealthy()
}

func (p *NodeProxy) broadcastNodeState(
	outgoingEventCh chan<- *Event,
	serviceManager ServiceHandler,
) {
	p.node.LastHeartbeat = time.Now().Unix()
	services := serviceManager.GetRunningServices()
	outgoingEventCh <- NewNodeStateEvent(p.node, services)
}

func (p *NodeProxy) UpdateLastHeartbeat() {
	p.node.LastHeartbeat = time.Now().Unix()
}

func (p *NodeProxy) IsForcedUnhealthy() bool {
	return p.node.ForceUnhealthy
}
