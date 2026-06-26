package cluster

import (
	"fmt"
	"log/slog"

	"keeper/internal/hardware"
	"keeper/internal/util"
)

type ExternalCommand int

const (
	ForceUnhleathyECommand      ExternalCommand = iota
	ForceUnhleathyClearECommand ExternalCommand = iota
	UpdateServices              ExternalCommand = iota
	RestartServices             ExternalCommand = iota
)

func (c ExternalCommand) String() string {
	switch c {
	case ForceUnhleathyECommand:
		return "ForceUnhealthy"
	case ForceUnhleathyClearECommand:
		return "ForceUnhealthyClear"
	case UpdateServices:
		return "UpdateServices"
	case RestartServices:
		return "RestartServices"
	default:
		return "UnknownExternalCommand"
	}
}

type EventType int

var ErrInvalidEventData = fmt.Errorf("invalid event data")

const (
	NodeStateEvent EventType = iota
	// VoteEvent
	HeartbeatEvent
	RequestStateEvent
	ExtenalCommandEvent
)

func (et EventType) String() string {
	switch et {
	case NodeStateEvent:
		return "NodeState"
	// case VoteEvent:
	// 	return "Vote"
	case HeartbeatEvent:
		return "Heartbeat"
	case RequestStateEvent:
		return "RequestState"
	case ExtenalCommandEvent:
		return "ExternalCommand"
	default:
		return "UnknownEventType"
	}
}

type Event struct {
	Type EventType      `json:"type"`
	Data map[string]any `json:"data"`
}

type NodeStateEventData struct {
	ID              int                     `json:"id"`
	GatewayHealthy  bool                    `json:"gateway_healthy"`
	DRBDHealthy     bool                    `json:"drbd_healthy"`
	ForcedUnhealthy bool                    `json:"forced_unhealthy"`
	Role            State                   `json:"role"`
	PrimaryVoteID   int                     `json:"primary_vote_id"`
	CPUSnapshot     float64                 `json:"cpu_snapshot"`
	MemorySnapshot  hardware.MemorySnapshot `json:"memory_snapshot"`
	DiskSnapshots   []hardware.DiskSnapshot `json:"disk_snapshots"`
	RunningServices []string                `json:"running_services"`
}

// type VoteEventData struct {
// 	ID        int `json:"id"`
// 	PrimaryID int `json:"primary_id"`
// }

type HeartbeatEventData struct {
	ID        int   `json:"id"`
	Timestamp int64 `json:"timestamp"`
}

type ExternalCommandEventData struct {
	ID      int             `json:"id"`
	Command ExternalCommand `json:"command"`
}

func NewExternalCommandEvent(d ExternalCommandEventData) (*Event, error) {
	if d.ID < 0 {
		return nil, fmt.Errorf("%w: node id must be >= 0, got %d", ErrInvalidEventData, d.ID)
	}
	if !isValidExternalCommand(d.Command) {
		return nil, fmt.Errorf("%w: invalid external command %d", ErrInvalidEventData, d.Command)
	}

	return &Event{
		Type: ExtenalCommandEvent,
		Data: map[string]any{
			"id":      d.ID,
			"command": int(d.Command),
		},
	}, nil
}

func NewNodeStateEvent(node *Node, runningServices []string) *Event {
	return &Event{
		Type: NodeStateEvent,
		Data: map[string]any{
			"id":               node.ID,
			"gateway_healthy":  node.GatewayHealthy,
			"drbd_healthy":     node.DRBDHealthy,
			"forced_unhealthy": node.ForceUnhealthy,
			"role":             int(node.State),
			"primary_vote_id":  node.PrimaryVoteID,
			"cpu_snapshot":     node.CPUSnapshot,
			"memory_snapshot":  node.MemorySnapshot,
			"disk_snapshots":   node.DiskSnapshots,
			"running_services": runningServices,
		},
	}
}

// func newVoteEvent(d VoteEventData) *Event {
// 	return &Event{
// 		Type: VoteEvent,
// 		Data: map[string]any{
// 			"id":         d.ID,
// 			"primary_id": d.PrimaryID,
// 		},
// 	}
// }

func NewHeartbeatEvent(d HeartbeatEventData) *Event {
	return &Event{
		Type: HeartbeatEvent,
		Data: map[string]any{
			"id":        d.ID,
			"timestamp": d.Timestamp,
		},
	}
}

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
	slog.Debug("Parsing NodeStateEvent data", "data", e.Data)

	id, err := util.MapInt(e.Data, "id")
	if err != nil {
		return NodeStateEventData{}, fmt.Errorf("%w: field \"id\": %v", ErrInvalidEventData, err)
	}
	if id < 0 {
		return NodeStateEventData{}, fmt.Errorf("%w: node id must be >= 0, got %d", ErrInvalidEventData, id)
	}

	gw, err := util.MapBool(e.Data, "gateway_healthy")
	if err != nil {
		return NodeStateEventData{}, fmt.Errorf("%w: field \"gateway_healthy\": %v", ErrInvalidEventData, err)
	}

	drbd, err := util.MapBool(e.Data, "drbd_healthy")
	if err != nil {
		return NodeStateEventData{}, fmt.Errorf("%w: field \"drbd_healthy\": %v", ErrInvalidEventData, err)
	}

	forcedUnhealthy, err := util.MapBool(e.Data, "forced_unhealthy")
	if err != nil {
		return NodeStateEventData{}, fmt.Errorf("%w: field \"forced_unhealthy\": %v", ErrInvalidEventData, err)
	}

	roleInt, err := util.MapInt(e.Data, "role")
	if err != nil {
		return NodeStateEventData{}, fmt.Errorf("%w: field \"role\": %v", ErrInvalidEventData, err)
	}
	role := State(roleInt)
	if !isValidRole(role) {
		return NodeStateEventData{}, fmt.Errorf("%w: invalid role %d", ErrInvalidEventData, roleInt)
	}

	voteID, err := util.MapInt(e.Data, "primary_vote_id")
	if err != nil {
		voteID = NoPrimaryVote
	}

	cpuSnapshot, err := util.MapFloat64(e.Data, "cpu_snapshot")
	if err != nil {
		cpuSnapshot = 0
	}

	memorySnapshotMap, err := mapMemorySnapshot(e.Data, "memory_snapshot")
	if err != nil {
		memorySnapshotMap = hardware.MemorySnapshot{}
	}

	diskSnapshots, err := mapDiskSnapshots(e.Data, "disk_snapshots")
	if err != nil {
		diskSnapshots = nil
	}

	runningServicesVal, err := util.MapStringSlice(e.Data, "running_services")
	if err != nil {
		runningServicesVal = make([]string, 0)
	}

	return NodeStateEventData{
		ID:              id,
		GatewayHealthy:  gw,
		DRBDHealthy:     drbd,
		ForcedUnhealthy: forcedUnhealthy,
		Role:            role,
		PrimaryVoteID:   voteID,
		CPUSnapshot:     cpuSnapshot,
		MemorySnapshot:  memorySnapshotMap,
		DiskSnapshots:   diskSnapshots,
		RunningServices: runningServicesVal,
	}, nil
}

//	func (e *Event) ParseVoteEventData() (VoteEventData, error) {
//		if e.Type != VoteEvent {
//			return VoteEventData{}, fmt.Errorf(
//				"%w: expected event type %v, got %v",
//				ErrInvalidEventData, VoteEvent, e.Type,
//			)
//		}
//
//		id, err := util.MapInt(e.Data, "id")
//		if err != nil {
//			return VoteEventData{}, fmt.Errorf("%w: field \"id\": %v", ErrInvalidEventData, err)
//		}
//		if id < 0 {
//			return VoteEventData{}, fmt.Errorf("%w: node id must be >= 0, got %d", ErrInvalidEventData, id)
//		}
//
//		primaryID, err := util.MapInt(e.Data, "primary_id")
//		if err != nil {
//			return VoteEventData{}, fmt.Errorf("%w: field \"primary_id\": %v", ErrInvalidEventData, err)
//		}
//		if primaryID < 0 {
//			return VoteEventData{}, fmt.Errorf("%w: primary node id must be >= 0, got %d", ErrInvalidEventData, primaryID)
//		}
//
//		return VoteEventData{
//			ID:        id,
//			PrimaryID: primaryID,
//		}, nil
//	}
func mapMemorySnapshot(m map[string]any, key string) (hardware.MemorySnapshot, error) {
	val, ok := m[key].(map[string]any)
	if !ok {
		return hardware.MemorySnapshot{}, fmt.Errorf("%w: field %q: expected MemorySnapshot, got %T", ErrInvalidEventData, key, m[key])
	}

	usedPercent, err := util.MapFloat64(val, "used_percent")
	if err != nil {
		return hardware.MemorySnapshot{}, fmt.Errorf("%w: field \"used_percent\": %v", ErrInvalidEventData, err)
	}

	usedGB, err := util.MapFloat64(val, "used_gb")
	if err != nil {
		return hardware.MemorySnapshot{}, fmt.Errorf("%w: field \"used_gb\": %v", ErrInvalidEventData, err)
	}

	totalGB, err := util.MapFloat64(val, "total_gb")
	if err != nil {
		return hardware.MemorySnapshot{}, fmt.Errorf("%w: field \"total_gb\": %v", ErrInvalidEventData, err)
	}

	return hardware.MemorySnapshot{
		UsedPercent: usedPercent,
		UsedGB:      usedGB,
		TotalGB:     totalGB,
	}, nil
}

func mapDiskSnapshots(m map[string]any, key string) ([]hardware.DiskSnapshot, error) {
	val, ok := m[key].([]any)
	if !ok {
		return nil, fmt.Errorf("%w: field %q: expected []map[string]any, got %T", ErrInvalidEventData, key, m[key])
	}

	results := make([]hardware.DiskSnapshot, 0)
	for _, diskVal := range val {
		diskMap, ok := diskVal.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%w: expected DiskSnapshot, got %T", ErrInvalidEventData, diskVal)
		}

		usedPercent, err := util.MapFloat64(diskMap, "used_percent")
		if err != nil {
			return nil, fmt.Errorf("%w: field \"UsedPercent\": %v", ErrInvalidEventData, err)
		}

		freeGB, err := util.MapFloat64(diskMap, "free_gb")
		if err != nil {
			return nil, fmt.Errorf("%w: field \"FreeGB\": %v", ErrInvalidEventData, err)
		}

		totalGB, err := util.MapFloat64(diskMap, "total_gb")
		if err != nil {
			return nil, fmt.Errorf("%w: field \"TotalGB\": %v", ErrInvalidEventData, err)
		}

		results = append(results, hardware.DiskSnapshot{
			UsedPercent: usedPercent,
			FreeGB:      freeGB,
			TotalGB:     totalGB,
		})

	}
	return results, nil
}

// ParseHeartbeatEventData extracts typed data from a HeartbeatEvent.
func (e *Event) ParseHeartbeatEventData() (HeartbeatEventData, error) {
	if e.Type != HeartbeatEvent {
		return HeartbeatEventData{}, fmt.Errorf(
			"%w: expected event type %v, got %v",
			ErrInvalidEventData, HeartbeatEvent, e.Type,
		)
	}

	id, err := util.MapInt(e.Data, "id")
	if err != nil {
		return HeartbeatEventData{}, fmt.Errorf("%w: field \"id\": %v", ErrInvalidEventData, err)
	}
	if id < 0 {
		return HeartbeatEventData{}, fmt.Errorf("%w: node id must be >= 0, got %d", ErrInvalidEventData, id)
	}

	ts, err := util.MapInt64(e.Data, "timestamp")
	if err != nil {
		return HeartbeatEventData{}, fmt.Errorf("%w: field \"timestamp\": %v", ErrInvalidEventData, err)
	}

	return HeartbeatEventData{
		ID:        id,
		Timestamp: ts,
	}, nil
}

func (e *Event) ParseExternalCommandEventData() (ExternalCommandEventData, error) {
	if e.Type != ExtenalCommandEvent {
		return ExternalCommandEventData{}, fmt.Errorf(
			"%w: expected event type %v, got %v",
			ErrInvalidEventData, ExtenalCommandEvent, e.Type,
		)
	}

	id, err := util.MapInt(e.Data, "id")
	if err != nil {
		return ExternalCommandEventData{}, fmt.Errorf("%w: field \"id\": %v", ErrInvalidEventData, err)
	}
	if id < 0 {
		return ExternalCommandEventData{}, fmt.Errorf("%w: node id must be >= 0, got %d", ErrInvalidEventData, id)
	}

	cmdInt, err := util.MapInt(e.Data, "command")
	if err != nil {
		return ExternalCommandEventData{}, fmt.Errorf("%w: field \"command\": %v", ErrInvalidEventData, err)
	}
	cmd := ExternalCommand(cmdInt)
	if !isValidExternalCommand(cmd) {
		return ExternalCommandEventData{}, fmt.Errorf("%w: invalid external command %d", ErrInvalidEventData, cmdInt)
	}

	return ExternalCommandEventData{
		ID:      id,
		Command: cmd,
	}, nil
}

func isValidRole(r State) bool {
	return r >= StateUnknown && r <= StateWitness
}

func isValidExternalCommand(c ExternalCommand) bool {
	return c >= ForceUnhleathyECommand && c <= RestartServices
}
