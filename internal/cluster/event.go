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

type NodeStateEventData struct {
	NodeID    int   `json:"node_id"`
	Role      Role  `json:"role"`
	Heartbeat int64 `json:"heartbeat"`
}

func NodeStateEventFromEventData(data map[string]any) (*NodeStateEventData, error) {
	nodeID, ok := data["node_id"].(json.Number)
	if !ok {
		return nil, ErrInvalidEventData
	}

	nodeIDInt, err := nodeID.Int64()
	if err != nil {
		return nil, ErrInvalidEventData
	}

	roleStr, ok := data["role"].(json.Number)
	if !ok {
		return nil, ErrInvalidEventData
	}

	roleInt, err := roleStr.Int64()
	if err != nil {
		return nil, ErrInvalidEventData
	}

	heartbeat, ok := data["heartbeat"].(json.Number)
	if !ok {
		return nil, ErrInvalidEventData
	}

	heartbeatInt, err := heartbeat.Int64()
	if err != nil {
		return nil, ErrInvalidEventData
	}

	return &NodeStateEventData{
		NodeID:    int(nodeIDInt),
		Role:      Role(roleInt),
		Heartbeat: heartbeatInt,
	}, nil
}
