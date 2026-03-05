// Package cluster provides the implementation of the cluster node, which is responsible for managing the cluster state and communication between nodes.
package cluster

import (
	"time"

	"keeper/internal/health"
)

type State int

const (
	StateUnknown State = iota
	StateTransitioning
	StateHealthy
	StateUnhealthy
)

func (s State) String() string {
	switch s {
	case StateUnknown:
		return "Unknown"
	case StateHealthy:
		return "Healthy"
	case StateUnhealthy:
		return "Unhealthy"
	default:
		return "InvalidState"
	}
}

type Role int

const (
	RoleSecondary Role = iota
	RolePrimary
	RoleQuorum
)

func (r Role) String() string {
	switch r {
	case RoleSecondary:
		return "Secondary"
	case RolePrimary:
		return "Primary"
	case RoleQuorum:
		return "Quorum"
	default:
		return "InvalidRole"
	}
}

type Node struct {
	ID           int
	Hostname     string
	IP           string
	VipInterface string

	Role           Role
	GatewayHealthy bool
	LastHeartbeat  int64

	CPUSnapshot     float64
	MemortySnapshot health.MemorySnapshot
	DiskSnapshots   []health.DiskSnapshot
}

func (n *Node) isHealthy() bool {
	return n.GatewayHealthy
}

func (n *Node) isReachable(heartBeat time.Duration) bool {
	return n.LastHeartbeat > time.Now().Add(-3*heartBeat).Unix()
}

// func (n *Node) UpdateState() {
// func (n *Node) UpdateState() {
// 	if n.gatewayState == StateHealthy {
// 		n.state = StateHealthy
// 	} else {
// 		n.state = StateUnhealthy
// 	}
// }
