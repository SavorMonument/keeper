package cluster

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// simulateWireRoundTrip marshals an event to JSON and decodes it back using
// decoder.UseNumber(), exactly as the ZMQ subscriber does on the wire.
func simulateWireRoundTrip(t *testing.T, event *Event) *Event {
	t.Helper()
	b, err := json.Marshal(event)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var decoded Event
	decoder := json.NewDecoder(bytes.NewReader(b))
	decoder.UseNumber()
	if err := decoder.Decode(&decoded); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return &decoded
}

func TestNewNodeStateEvent_RoundTrip(t *testing.T) {
	node := &Node{
		ID:             2,
		GatewayHealthy: true,
		DRBDHealthy:    true,
		ForceUnhealthy: false,
		State:           StatePrimary,
	}
	runningServices := []string{"svc-a", "svc-b"}

	event := NewNodeStateEvent(node, runningServices)

	decoded := simulateWireRoundTrip(t, event)

	got, err := decoded.ParseNodeStateEventData()
	if err != nil {
		t.Fatalf("ParseNodeStateEventData: %v", err)
	}

	if got.ID != node.ID {
		t.Errorf("ID = %d, want %d", got.ID, node.ID)
	}
	if got.GatewayHealthy != node.GatewayHealthy {
		t.Errorf("GatewayHealthy = %v, want %v", got.GatewayHealthy, node.GatewayHealthy)
	}
	if got.DRBDHealthy != node.DRBDHealthy {
		t.Errorf("DRBDHealthy = %v, want %v", got.DRBDHealthy, node.DRBDHealthy)
	}
	if got.ForcedUnhealthy != node.ForceUnhealthy {
		t.Errorf("ForcedUnhealthy = %v, want %v", got.ForcedUnhealthy, node.ForceUnhealthy)
	}
	if got.Role != node.State {
		t.Errorf("Role = %v, want %v", got.Role, node.State)
	}
}

func TestNewHeartbeatEvent_RoundTrip(t *testing.T) {
	want := HeartbeatEventData{
		ID:        3,
		Timestamp: 1709000000,
	}

	event := NewHeartbeatEvent(want)

	decoded := simulateWireRoundTrip(t, event)

	got, err := decoded.ParseHeartbeatEventData()
	if err != nil {
		t.Fatalf("ParseHeartbeatEventData: %v", err)
	}

	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestNewRequestStateEvent(t *testing.T) {
	event := NewRequestStateEvent()
	if event.Type != RequestStateEvent {
		t.Errorf("Type = %v, want %v", event.Type, RequestStateEvent)
	}
	if event.Data != nil {
		t.Errorf("Data = %v, want nil", event.Data)
	}
}

func TestNewExternalCommandEvent_RoundTrip(t *testing.T) {
	want := ExternalCommandEventData{
		ID:      1,
		Command: ForceUnhleathyECommand,
	}

	event, err := NewExternalCommandEvent(want)
	if err != nil {
		t.Fatalf("NewExternalCommandEvent: %v", err)
	}

	decoded := simulateWireRoundTrip(t, event)

	got, err := decoded.ParseExternalCommandEventData()
	if err != nil {
		t.Fatalf("ParseExternalCommandEventData: %v", err)
	}

	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestNewExternalCommandEvent_RoundTrip_Clear(t *testing.T) {
	want := ExternalCommandEventData{
		ID:      2,
		Command: ForceUnhleathyClearECommand,
	}

	event, err := NewExternalCommandEvent(want)
	if err != nil {
		t.Fatalf("NewExternalCommandEvent: %v", err)
	}

	decoded := simulateWireRoundTrip(t, event)

	got, err := decoded.ParseExternalCommandEventData()
	if err != nil {
		t.Fatalf("ParseExternalCommandEventData: %v", err)
	}

	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestParseExternalCommandEventData_InvalidCommand(t *testing.T) {
	event := &Event{
		Type: ExtenalCommandEvent,
		Data: map[string]any{
			"id":      json.Number("1"),
			"command": json.Number("999"),
		},
	}

	_, err := event.ParseExternalCommandEventData()
	if err == nil {
		t.Fatal("expected error for invalid external command, got nil")
	}
	if !errors.Is(err, ErrInvalidEventData) {
		t.Errorf("expected ErrInvalidEventData, got %v", err)
	}
}

func TestParseNodeStateEventData_WrongType(t *testing.T) {
	event := &Event{Type: HeartbeatEvent}
	_, err := event.ParseNodeStateEventData()
	if !errors.Is(err, ErrInvalidEventData) {
		t.Errorf("expected ErrInvalidEventData, got %v", err)
	}
}

func TestParseHeartbeatEventData_WrongType(t *testing.T) {
	event := &Event{Type: NodeStateEvent}
	_, err := event.ParseHeartbeatEventData()
	if !errors.Is(err, ErrInvalidEventData) {
		t.Errorf("expected ErrInvalidEventData, got %v", err)
	}
}

func TestParseNodeStateEventData_MalformedData(t *testing.T) {
	// role field is a string instead of a number — should still survive
	// (json.Unmarshal will zero it), but a totally invalid JSON body should error.
	raw := `{"type":0,"data":{"id":"not-a-number","gatewayHealthy":true,"role":2}}`
	var event Event
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&event); err != nil {
		t.Fatalf("decode: %v", err)
	}
	_, err := event.ParseNodeStateEventData()
	if err == nil {
		t.Error("expected an error for malformed id, got nil")
	}
	if !errors.Is(err, ErrInvalidEventData) {
		t.Errorf("expected ErrInvalidEventData, got %v", err)
	}
}
