package cluster

type machineCommand int

const (
	machineCommandNone machineCommand = iota
	machineCommandToDegraded
	machineCommandToPrimary
	machineCommandToSecondary
)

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
	// Posible next states: Secondary, Primary, Degraded
	machineStateUnknown machineState = iota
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
	HasQuorum      bool
	ForceUnhealthy bool
	LocalNodeProxy *NodeProxy
	Nodes          []*Node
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
	state machineState
}

func newClusterStateMachine() *clusterStateMachine {
	return &clusterStateMachine{state: machineStateUnknown}
}

func (m *clusterStateMachine) Transition(snapshot clusterStateSnapshot) clusterStateTransition {
	transition := clusterStateTransition{
		From:    m.state,
		To:      m.state,
		Command: machineCommandNone,
	}

	// toState := m.state
	switch m.state {
	case machineStateUnknown:
		if m.isDegradedMaterial(snapshot) {
			transition.To = machineStateDegrading
			transition.Reason = "degraded material detected"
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
		if m.isDegradedMaterial(snapshot) {
			transition.To = machineStateDegrading
			transition.Reason = "degraded material detected"
			transition.Command = machineCommandToDegraded
		} else if m.isPrimaryMaterial(snapshot) {
			transition.To = machineStatePromoting
			transition.Reason = "primary material detected"
			transition.Command = machineCommandToPrimary
		}
	case machineStatePrimary:
		if m.isDegradedMaterial(snapshot) {
			transition.To = machineStateDemoting
			transition.Reason = "degraded material detected"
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
		} else if !m.isDegradedMaterial(snapshot) {
			transition.To = machineStateDemoting
			transition.Reason = "no degraded material detected"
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
	case machineStateUnknown:
		return StateUnknown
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
	if !snapshot.LocalNodeProxy.IsHealthy() || !snapshot.HasQuorum || snapshot.ForceUnhealthy {
		return false
	}

	if snapshot.LocalNodeProxy.State() != StateSecondary {
		return false
	}

	for _, node := range snapshot.Nodes {
		if node.State == StatePrimary {
			return false
		}
	}

	for idx, node := range snapshot.Nodes {
		if node.isHealthy() && idx != snapshot.LocalNodeProxy.ID() {
			return false
		}
		if idx == snapshot.LocalNodeProxy.ID() {
			return true
		}
	}

	return false
}

func (m *clusterStateMachine) isDegradedMaterial(snapshot clusterStateSnapshot) bool {
	return !snapshot.LocalNodeProxy.IsHealthy() && !snapshot.HasQuorum
}
