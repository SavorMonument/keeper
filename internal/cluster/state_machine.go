package cluster

import (
	"fmt"
	"log/slog"
	"time"

	"keeper/internal/util"
)

type machineCommand int

const (
	machineCommandNone machineCommand = iota
	machineCommandToDegraded
	machineCommandToPrimary
	machineCommandToSecondary
)

const InitializationDelay = 20 * time.Second

func (c machineCommand) String() string {
	switch c {
	case machineCommandNone:
		return "none"
	case machineCommandToDegraded:
		return "to degraded"
	case machineCommandToPrimary:
		return "to primary"
	case machineCommandToSecondary:
		return "to secondary"
	default:
		return "none"
	}
}

type machineState int

const (
	machineStateUnknown machineState = iota
	// Posible next states: Secondary, Primary, Degraded
	machineStateInitializing
	// Posible next states: Primary, Degraded
	machineStateSecondary
	// Posible next states: Secondary, Demoting
	machineStatePrimary
	// Posible next states: Promoting, Secondary
	machineStateDegraded
	// Posible next states: Primary, Secondary
	machineStatePromoting
	// Posible next states: Secondary, Primary
	machineStateDemoting
	// Posible next states: Degraded, Secondary, Primary
	machineStateDegrading
)

func (s machineState) String() string {
	switch s {
	case machineStateUnknown:
		return "Unknown"
	case machineStateInitializing:
		return "Initializing"
	case machineStateSecondary:
		return "Secondary"
	case machineStatePrimary:
		return "Primary"
	case machineStateDegraded:
		return "Degraded"
	case machineStateDegrading:
		return "Degrading"
	case machineStatePromoting:
		return "Promoting"
	case machineStateDemoting:
		return "Demoting"
	default:
		return "Unknown"
	}
}

type clusterStateSnapshot struct {
	HasQuorum              bool
	LocalNodeProxy         *NodeProxy
	RequiredNodesForQuorum int
	Nodes                  []*Node
}

type clusterStateTransition struct {
	From          machineState
	To            machineState
	Command       machineCommand
	Reason        string
	ShouldPromote bool
	ShouldDemote  bool
}

type clusterStateMachine struct {
	state          machineState
	startTimestamp int64
}

func newClusterStateMachine() *clusterStateMachine {
	return &clusterStateMachine{
		state:          machineStateInitializing,
		startTimestamp: time.Now().Unix(),
	}
}

func (m *clusterStateMachine) IsInitilizing() bool {
	return m.state == machineStateInitializing
}

func (m *clusterStateMachine) Transition(snapshot clusterStateSnapshot) clusterStateTransition {
	transition := clusterStateTransition{
		From:    m.state,
		To:      m.state,
		Command: machineCommandNone,
	}

	if time.Now().Unix()-m.startTimestamp < int64(InitializationDelay.Seconds()) {
		slog.Debug("Skipping state check during initialization delay")
		return transition
	}

	// toState := m.state
	switch m.state {
	case machineStateInitializing, machineStateUnknown:
		if ok, reason := m.isDegradedMaterial(snapshot); ok {
			transition.To = machineStateDegrading
			transition.Reason = "degraded material detected: " + reason
			transition.Command = machineCommandToDegraded
		} else if m.isPrimaryMaterial(snapshot) {
			transition.To = machineStatePromoting
			transition.Reason = "primary material detected"
			transition.Command = machineCommandToPrimary
		} else {
			transition.To = machineStateSecondary
			transition.Reason = "no primary or degraded material detected"
			transition.Command = machineCommandToSecondary
		}
	case machineStateSecondary:
		if ok, reason := m.isDegradedMaterial(snapshot); ok {
			transition.To = machineStateDegrading
			transition.Reason = "degraded material detected: " + reason
			transition.Command = machineCommandToDegraded
		} else if m.isPrimaryMaterial(snapshot) {
			transition.To = machineStatePromoting
			transition.Reason = "primary material detected"
			transition.Command = machineCommandToPrimary
		}
	case machineStatePrimary:
		if ok, reason := m.isDegradedMaterial(snapshot); ok {
			transition.To = machineStateDemoting
			transition.Reason = "degraded material detected: " + reason
			transition.Command = machineCommandToSecondary
		} else if !m.isPrimaryMaterial(snapshot) {
			transition.To = machineStateDegrading
			transition.Reason = "no primary material detected"
			transition.Command = machineCommandToSecondary
		}
	case machineStateDegraded:
		if m.isPrimaryMaterial(snapshot) {
			transition.To = machineStatePromoting
			transition.Reason = "primary material detected"
			transition.Command = machineCommandToPrimary
		} else if ok, reason := m.isDegradedMaterial(snapshot); !ok {
			transition.To = machineStateDemoting
			transition.Reason = "degraded material lost: " + reason
			transition.Command = machineCommandToSecondary
		}
	}

	return transition
}

func (m *clusterStateMachine) SuccessfulTransition(transition clusterStateTransition) State {
	switch transition.Command {
	case machineCommandToPrimary:
		m.state = machineStatePrimary
		return StatePrimary
	case machineCommandToSecondary:
		m.state = machineStateSecondary
		return StateSecondary
	case machineCommandToDegraded:
		m.state = machineStateDegraded
		return StateDegraded
	}
	return StateUnknown
}

func (m *clusterStateMachine) UnsuccessfulTransition(transition clusterStateTransition) State {
	m.state = transition.From
	switch transition.From {
	case machineStateInitializing:
		return StateInitializing
	case machineStateSecondary:
		return StateSecondary
	case machineStatePrimary:
		return StatePrimary
	case machineStateDegraded:
		return StateDegraded
	default:
		return StateUnknown
	}
}

// func (m *clusterStateMachine) isSecondaryMaterial(snapshot clusterStateSnapshot) bool {
// 	if !snapshot.HasQuorum || !snapshot.LocalNodeProxy.IsHealthy() {
// 		return false
// 	}
//
// 	for idx, node := range snapshot.Nodes {
// 		if idx == snapshot.LocalNodeProxy.ID() {
// 			break
// 		}
//
// 		if node.State == StateSecondary && node.isHealthy() {
// 			return true
// 		}
// 	}
//
// 	return false
// }

func (m *clusterStateMachine) isPrimaryMaterial(snapshot clusterStateSnapshot) bool {
	if !snapshot.LocalNodeProxy.IsHealthy() || !snapshot.HasQuorum {
		return false
	}

	// Make sure no other node is primary
	for _, node := range snapshot.Nodes {
		if node.State == StatePrimary && node.ID != snapshot.LocalNodeProxy.ID() {
			return false
		}
	}

	votes := m.countPrimaryVotes(snapshot, snapshot.LocalNodeProxy.ID())
	fmt.Printf("Node %d has %d primary votes\n", snapshot.LocalNodeProxy.ID(), votes)
	if votes >= snapshot.RequiredNodesForQuorum {
		return true
	}

	return false
}

func (m *clusterStateMachine) shouldPromote(snapshot clusterStateSnapshot) bool {
	return m.isPrimaryMaterial(snapshot)
}

func (m *clusterStateMachine) shouldDemote(snapshot clusterStateSnapshot) bool {
	if snapshot.LocalNodeProxy.State() != StatePrimary {
		return false
	}

	if ok, _ := m.isDegradedMaterial(snapshot); ok {
		return true
	}

	return !m.isPrimaryMaterial(snapshot)
}

func (m *clusterStateMachine) countPrimaryVotes(snapshot clusterStateSnapshot, id int) int {
	return util.CountF(snapshot.Nodes, func(node *Node) bool {
		return node.PrimaryVoteID == id
	})
}

func (m *clusterStateMachine) isDegradedMaterial(snapshot clusterStateSnapshot) (bool, string) {
	if !snapshot.LocalNodeProxy.IsHealthy() {
		return true, "local node is unhealthy"
	}

	if !snapshot.HasQuorum {
		return true, "cluster does not have quorum"
	}
	return false, ""
}
