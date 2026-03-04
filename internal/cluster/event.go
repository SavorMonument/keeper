package cluster

type EventType int

const (
	NodeState EventType = iota
	Heartbeat
	RequestState
)

func (et EventType) String() string {
	switch et {
	case NodeState:
		return "NodeState"
	case RequestState:
		return "RequestState"
	default:
		return "UnknownEventType"
	}
}

type Event struct {
	Type EventType      `json:"type"`
	Data map[string]any `json:"data"`
}
