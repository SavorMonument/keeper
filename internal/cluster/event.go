package cluster

type EventType int

const (
	NodeStateEvent EventType = iota
	HeartbeatEvent
	RequestStateEvent
)

func (et EventType) String() string {
	switch et {
	case NodeStateEvent:
		return "NodeState"
	case HeartbeatEvent:
		return "Heartbeat"
	case RequestStateEvent:
		return "RequestState"
	default:
		return "UnknownEventType"
	}
}

type Event struct {
	Type EventType      `json:"type"`
	Data map[string]any `json:"data"`
}
