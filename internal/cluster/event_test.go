package cluster

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestEvent_JSONRoundTrip(t *testing.T) {
	original := Event{
		Type: NodeStateEvent,
		Data: map[string]any{
			"id":             1,
			"gatewayHealthy": true,
		},
	}

	data, err := json.Marshal(original)
	if err != nil {
		t.Fatalf("Marshal failed: %v", err)
	}

	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.UseNumber()
	var decoded Event
	if err := decoder.Decode(&decoded); err != nil {
		t.Fatalf("Unmarshal failed: %v", err)
	}

	if decoded.Type != original.Type {
		t.Errorf("Type = %v, want %v", decoded.Type, original.Type)
	}

	if id, err := decoded.Data["id"].(json.Number).Int64(); err != nil || id != 1 {
		t.Errorf("Data[\"id\"] = %v, want 1", decoded.Data["id"])
	}
	if gw, ok := decoded.Data["gatewayHealthy"].(bool); !ok || !gw {
		t.Errorf("Data[\"gatewayHealthy\"] = %v, want true", decoded.Data["gatewayHealthy"])
	}
}
