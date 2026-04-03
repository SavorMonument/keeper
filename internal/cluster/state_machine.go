package cluster

type machineCommand int

const (
	machineCommandNone machineCommand = iota
	machineCommandPromote
	machineCommandDemote
)

func (c machineCommand) String() string {
	switch c {
	case machineCommandPromote:
		return "promote"
	case machineCommandDemote:
		return "demote"
	default:
		return "none"
	}
}

type machineState int

const (
	machineStateUnknown machineState = iota
	machineStateSecondary
	machineStatePrimary
	machineStatePromoting
	machineStateDemoting
	machineStateUnhealthy
	machineStateForcedUnhealthy
)

func (s machineState) String() string {
	switch s {
	case machineStateUnknown:
		return "Unknown"
	case machineStateSecondary:
		return "Secondary"
	case machineStatePrimary:
		return "Primary"
	case machineStatePromoting:
		return "Promoting"
	case machineStateDemoting:
		return "Demoting"
	case machineStateUnhealthy:
		return "Isolated"
	case machineStateForcedUnhealthy:
		return "ForcedUnhealthy"
	default:
		return "Unknown"
	}
}

type clusterStateSnapshot struct {
	ClusterState   State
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
		From: m.state,
		To:   m.state,
	}

	shouldDemote := m.shouldDemote(snapshot)
	shouldPromote := m.shouldPromote(snapshot)

	if shouldDemote {
		transition.To = machineStateDemoting
		transition.Command = machineCommandDemote
		transition.Reason = "demotion policy matched"
		m.state = transition.To
		return transition
	}

	if shouldPromote {
		transition.To = machineStatePromoting
		transition.Command = machineCommandPromote
		transition.Reason = "promotion policy matched"
		m.state = transition.To
		return transition
	}

	switch {
	case snapshot.LocalNodeProxy.IsForcedUnhealthy():
		transition.To = machineStateForcedUnhealthy
		transition.Reason = "node is forced unhealthy"
	case snapshot.ClusterState != StateHealthy || !snapshot.LocalNodeProxy.IsHealthy():
		transition.To = machineStateUnhealthy
		transition.Reason = "cluster or local node unhealthy"
	case snapshot.LocalNodeProxy.Role() == RolePrimary:
		transition.To = machineStatePrimary
		transition.Reason = "node is primary"
	default:
		transition.To = machineStateSecondary
		transition.Reason = "node is secondary"
	}

	m.state = transition.To
	return transition
}

func (m *clusterStateMachine) shouldDemote(snapshot clusterStateSnapshot) bool {
	if snapshot.LocalNodeProxy.Role() != RolePrimary {
		return false
	}

	if snapshot.ClusterState != StateHealthy || !snapshot.LocalNodeProxy.IsHealthy() {
		return true
	}

	for idx, node := range snapshot.Nodes {
		if idx == snapshot.LocalNodeProxy.ID() {
			break
		}

		if node.Role == RoleSecondary && node.isHealthy() {
			return true
		}
	}

	return false
}

func (m *clusterStateMachine) shouldPromote(snapshot clusterStateSnapshot) bool {
	if !snapshot.LocalNodeProxy.IsHealthy() || snapshot.ClusterState != StateHealthy {
		return false
	}

	if snapshot.LocalNodeProxy.Role() != RoleSecondary {
		return false
	}

	for _, node := range snapshot.Nodes {
		if node.Role == RolePrimary {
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
