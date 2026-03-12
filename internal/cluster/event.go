package cluster

import (
	"encoding/json"
	"fmt"
)

type EventType int

var ErrInvalidEventData = fmt.Errorf("invalid event data")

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

// NodeStateEventData is the typed payload for NodeStateEvent.
type NodeStateEventData struct {
	ID             int  `json:"id"`
	GatewayHealthy bool `json:"gatewayHealthy"`
	DRBDHealthy    bool `json:"drbdHealthy"`
	Role           Role `json:"role"`
}

// HeartbeatEventData is the typed payload for HeartbeatEvent.
type HeartbeatEventData struct {
	ID        int   `json:"id"`
	Timestamp int64 `json:"timestamp"`
}

// NewNodeStateEvent builds an Event from typed NodeStateEventData.
func NewNodeStateEvent(d NodeStateEventData) (*Event, error) {
	if d.ID < 0 {
		return nil, fmt.Errorf("%w: node id must be >= 0, got %d", ErrInvalidEventData, d.ID)
	}
	if !isValidRole(d.Role) {
		return nil, fmt.Errorf("%w: invalid role %d", ErrInvalidEventData, d.Role)
	}
	return &Event{
		Type: NodeStateEvent,
		Data: map[string]any{
			"id":             d.ID,
			"gatewayHealthy": d.GatewayHealthy,
			"drbdHealthy":    d.DRBDHealthy,
			"role":           int(d.Role),
		},
	}, nil
}

// NewHeartbeatEvent builds an Event from typed HeartbeatEventData.
func NewHeartbeatEvent(d HeartbeatEventData) (*Event, error) {
	if d.ID < 0 {
		return nil, fmt.Errorf("%w: node id must be >= 0, got %d", ErrInvalidEventData, d.ID)
	}
	return &Event{
		Type: HeartbeatEvent,
		Data: map[string]any{
			"id":        d.ID,
			"timestamp": d.Timestamp,
		},
	}, nil
}

// NewRequestStateEvent builds a RequestStateEvent (carries no payload).
func NewRequestStateEvent() *Event {
	return &Event{Type: RequestStateEvent}
}

// ParseNodeStateEventData extracts typed data from a NodeStateEvent.
// It works whether the event was just constructed (native Go types in Data)
// or decoded from the wire (json.Number values in Data).
func (e *Event) ParseNodeStateEventData() (NodeStateEventData, error) {
	if e.Type != NodeStateEvent {
		return NodeStateEventData{}, fmt.Errorf(
			"%w: expected event type %v, got %v",
			ErrInvalidEventData, NodeStateEvent, e.Type,
		)
	}

	id, err := mapInt(e.Data, "id")
	if err != nil {
		return NodeStateEventData{}, fmt.Errorf("%w: field \"id\": %v", ErrInvalidEventData, err)
	}
	if id < 0 {
		return NodeStateEventData{}, fmt.Errorf("%w: node id must be >= 0, got %d", ErrInvalidEventData, id)
	}

	gw, err := mapBool(e.Data, "gatewayHealthy")
	if err != nil {
		return NodeStateEventData{}, fmt.Errorf("%w: field \"gatewayHealthy\": %v", ErrInvalidEventData, err)
	}

	drbd, err := mapBool(e.Data, "drbdHealthy")
	if err != nil {
		return NodeStateEventData{}, fmt.Errorf("%w: field \"drbdHealthy\": %v", ErrInvalidEventData, err)
	}

	roleInt, err := mapInt(e.Data, "role")
	if err != nil {
		return NodeStateEventData{}, fmt.Errorf("%w: field \"role\": %v", ErrInvalidEventData, err)
	}
	role := Role(roleInt)
	if !isValidRole(role) {
		return NodeStateEventData{}, fmt.Errorf("%w: invalid role %d", ErrInvalidEventData, roleInt)
	}

	return NodeStateEventData{
		ID:             id,
		GatewayHealthy: gw,
		DRBDHealthy:    drbd,
		Role:           role,
	}, nil
}

// ParseHeartbeatEventData extracts typed data from a HeartbeatEvent.
func (e *Event) ParseHeartbeatEventData() (HeartbeatEventData, error) {
	if e.Type != HeartbeatEvent {
		return HeartbeatEventData{}, fmt.Errorf(
			"%w: expected event type %v, got %v",
			ErrInvalidEventData, HeartbeatEvent, e.Type,
		)
	}

	id, err := mapInt(e.Data, "id")
	if err != nil {
		return HeartbeatEventData{}, fmt.Errorf("%w: field \"id\": %v", ErrInvalidEventData, err)
	}
	if id < 0 {
		return HeartbeatEventData{}, fmt.Errorf("%w: node id must be >= 0, got %d", ErrInvalidEventData, id)
	}

	ts, err := mapInt64(e.Data, "timestamp")
	if err != nil {
		return HeartbeatEventData{}, fmt.Errorf("%w: field \"timestamp\": %v", ErrInvalidEventData, err)
	}

	return HeartbeatEventData{
		ID:        id,
		Timestamp: ts,
	}, nil
}

func isValidRole(r Role) bool {
	return r >= RoleUnknown && r <= RoleWitness
}

// extract an int from a json map
func mapInt(m map[string]any, key string) (int, error) {
	v, ok := m[key]
	if !ok {
		return 0, fmt.Errorf("missing key %q", key)
	}
	switch n := v.(type) {
	case json.Number:
		i, err := n.Int64()
		if err != nil {
			return 0, fmt.Errorf("key %q: %v", key, err)
		}
		return int(i), nil
	case float64:
		return int(n), nil
	case int:
		return n, nil
	default:
		return 0, fmt.Errorf("key %q: unexpected type %T", key, v)
	}
}

// extract an int64 from a json map
func mapInt64(m map[string]any, key string) (int64, error) {
	v, ok := m[key]
	if !ok {
		return 0, fmt.Errorf("missing key %q", key)
	}
	switch n := v.(type) {
	case json.Number:
		return n.Int64()
	case float64:
		return int64(n), nil
	case int64:
		return n, nil
	case int:
		return int64(n), nil
	default:
		return 0, fmt.Errorf("key %q: unexpected type %T", key, v)
	}
}

// extract an bool from a json map
func mapBool(m map[string]any, key string) (bool, error) {
	v, ok := m[key]
	if !ok {
		return false, fmt.Errorf("missing key %q", key)
	}
	b, ok := v.(bool)
	if !ok {
		return false, fmt.Errorf("key %q: expected bool, got %T", key, v)
	}
	return b, nil
}
