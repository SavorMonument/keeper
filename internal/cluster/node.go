// Package cluster provides the implementation of the cluster node, which is responsible for managing the cluster state and communication between nodes.
package cluster

import (
	"time"

	"keeper/internal/hardware"
)

type State int

const (
	StateUnreachable State = iota
	StateHealthy
	StateUnhealthy
)

func (s State) String() string {
	switch s {
	case StateUnreachable:
		return "Unreachable"
	case StateHealthy:
		return "Healthy"
	case StateUnhealthy:
		return "Unhealthy"
	default:
		return "InvalidState"
	}
}

type NodeState int

const (
	NodeStateUnknown NodeState = iota
	NodeStateHealthy
	NodeStateUnhealthy
)

type Role int

const (
	RoleUnreachable Role = iota
	RoleSecondary
	RolePrimary
	RoleWitness
)

// Transition states
// - Secondary -> Primary: when the current primary node becomes unhealthy, a secondary node can be promoted to primary.
// - Primary -> Secondary: when the current primary node becomes healthy again, it can be demoted to secondary.
// - Unknown -> Secondary: when a node starts up, it can be assigned the secondary role until it is promoted to primary or quorum.
// - Unknown -> Primary

func (r Role) String() string {
	switch r {
	case RoleUnreachable:
		return "Unreachable"
	case RoleSecondary:
		return "Secondary"
	case RolePrimary:
		return "Primary"
	case RoleWitness:
		return "Witness"
	default:
		return "InvalidRole"
	}
}

type Node struct {
	ID                  int
	Hostname            string
	IP                  string
	VipInterface        string
	HearthbeatThreshold time.Duration

	Role           Role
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
