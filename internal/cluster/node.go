// Package cluster provides the implementation of the cluster node, which is responsible for managing the cluster state and communication between nodes.
package cluster

import (
	"time"

	"keeper/internal/hardware"
)

type State int

const (
	StateUnknown State = iota
	StateInitializing
	StateSecondary
	StatePrimary
	StateDegraded
	StateDown
	StateWitness
)

// Transition states
// - Secondary -> Primary: when the current primary node becomes unhealthy, a secondary node can be promoted to primary.
// - Primary -> Secondary: when the current primary node becomes healthy again, it can be demoted to secondary.
// - Unknown -> Degraded: when a node is unhealthy but still has some functionality, it can be marked as degraded.
// - Unknown -> Secondary: when a node starts up, it can be assigned the secondary role until it is promoted to primary or quorum.
// - Unknown -> Primary
// - Unknown -> Down: when a node is completely unhealthy, it can be marked as down.
// - Degraded -> Secondary: when a degraded node becomes healthy again, it can be demoted to secondary.
// - Degraded -> Down: when a degraded node becomes completely unhealthy, it can be marked as down.

func (r State) String() string {
	switch r {
	case StateUnknown:
		return "Unknown"
	case StateInitializing:
		return "Initializing"
	case StateSecondary:
		return "Secondary"
	case StatePrimary:
		return "Primary"
	case StateDegraded:
		return "Degraded"
	case StateDown:
		return "Down"
	case StateWitness:
		return "Witness"
	default:
		return "InvalidState"
	}
}

type Node struct {
	ID                  int
	Hostname            string
	IP                  string
	VipInterface        string
	HearthbeatThreshold time.Duration
	PrimaryVoteID       int

	State          State
	GatewayHealthy bool
	DRBDHealthy    bool
	ForceUnhealthy bool
	LastHeartbeat  int64

	CPUSnapshot    float64
	MemorySnapshot hardware.MemorySnapshot
	DiskSnapshots  []hardware.DiskSnapshot
}

func (n *Node) isHealthy() bool {
	return n.GatewayHealthy && n.DRBDHealthy && !n.ForceUnhealthy && n.isReachable()
}

func (n *Node) isReachable() bool {
	return n.LastHeartbeat > time.Now().Add(-2*n.HearthbeatThreshold).Unix()
}

// func (n *Node) UpdateState() {
// func (n *Node) UpdateState() {
// 	if n.gatewayState == StateHealthy {
// 		n.state = StateHealthy
// 	} else {
// 		n.state = StateUnhealthy
// 	}
// }
