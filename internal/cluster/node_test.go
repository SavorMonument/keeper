package cluster

import (
	"testing"
	"time"
)

func TestNode_isHealthy(t *testing.T) {
	tests := []struct {
		name           string
		gatewayHealthy bool
		reachable      bool
		want           bool
	}{
		{"healthy when gateway healthy and reachable", true, true, true},
		{"unhealthy when gateway unhealthy", false, true, false},
		{"unhealthy when unreachable", true, false, false},
		{"unhealthy when both unhealthy and unreachable", false, false, false},
	}

	threshold := 15 * time.Second // HearthbeatThreshold = heartbeatInterval * 3

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n := &Node{
				GatewayHealthy:      tt.gatewayHealthy,
				DRBDHealthy:         tt.gatewayHealthy,
				HearthbeatThreshold: threshold,
			}
			if tt.reachable {
				n.LastHeartbeat = time.Now().Unix()
			} else {
				n.LastHeartbeat = 0
			}
			if got := n.isHealthy(); got != tt.want {
				t.Errorf("isHealthy() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestNode_isReachable(t *testing.T) {
	threshold := 15 * time.Second // HearthbeatThreshold

	tests := []struct {
		name          string
		lastHeartbeat int64
		want          bool
	}{
		{
			"reachable with recent heartbeat",
			time.Now().Unix(),
			true,
		},
		{
			"reachable at boundary (just within 2x threshold)",
			time.Now().Add(-29 * time.Second).Unix(), // 2*15s = 30s window
			true,
		},
		{
			"unreachable with stale heartbeat",
			time.Now().Add(-60 * time.Second).Unix(),
			false,
		},
		{
			"unreachable with zero heartbeat",
			0,
			false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n := &Node{
				LastHeartbeat:       tt.lastHeartbeat,
				HearthbeatThreshold: threshold,
			}
			if got := n.isReachable(); got != tt.want {
				t.Errorf("isReachable() = %v, want %v (lastHeartbeat=%d, threshold=%v)",
					got, tt.want, tt.lastHeartbeat, threshold)
			}
		})
	}
}
