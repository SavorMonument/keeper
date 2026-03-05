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
	want := NodeStateEventData{
		ID:             2,
		GatewayHealthy: true,
		Role:           RolePrimary,
	}

	event, err := NewNodeStateEvent(want)
	if err != nil {
		t.Fatalf("NewNodeStateEvent: %v", err)
	}

	decoded := simulateWireRoundTrip(t, event)

	got, err := decoded.ParseNodeStateEventData()
	if err != nil {
		t.Fatalf("ParseNodeStateEventData: %v", err)
	}

	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestNewHeartbeatEvent_RoundTrip(t *testing.T) {
	want := HeartbeatEventData{
		ID:        3,
		Timestamp: 1709000000,
	}

	event, err := NewHeartbeatEvent(want)
	if err != nil {
		t.Fatalf("NewHeartbeatEvent: %v", err)
	}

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
