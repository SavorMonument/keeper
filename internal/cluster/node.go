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

type Node struct {
	id           int
	hostname     string
	ip           string
	vipInterface string

	role           Role
	gatewayHealthy bool
	lastHeartbeat  int64

	cpuSnapshot     float64
	memortySnapshot health.MemorySnapshot
	diskSnapshots   []health.DiskSnapshot
}

func (n *Node) isHealthy() bool {
	return n.gatewayHealthy
}

func (n *Node) isReachable(heartBeat time.Duration) bool {
	return n.lastHeartbeat > time.Now().Add(-3*heartBeat).Unix()
}

// func (n *Node) UpdateState() {
// func (n *Node) UpdateState() {
// 	if n.gatewayState == StateHealthy {
// 		n.state = StateHealthy
// 	} else {
// 		n.state = StateUnhealthy
// 	}
// }
