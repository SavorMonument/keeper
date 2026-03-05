package cluster

import (
	"testing"
	"time"
)

func TestNode_isHealthy(t *testing.T) {
	tests := []struct {
		name           string
		gatewayHealthy bool
		want           bool
	}{
		{"healthy when gateway is healthy", true, true},
		{"unhealthy when gateway is unhealthy", false, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n := &Node{GatewayHealthy: tt.gatewayHealthy}
			if got := n.isHealthy(); got != tt.want {
				t.Errorf("isHealthy() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestNode_isReachable(t *testing.T) {
	heartbeat := 5 * time.Second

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
			"reachable at boundary (just within 3x heartbeat)",
			time.Now().Add(-14 * time.Second).Unix(),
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
			n := &Node{LastHeartbeat: tt.lastHeartbeat}
			if got := n.isReachable(heartbeat); got != tt.want {
				t.Errorf("isReachable() = %v, want %v (lastHeartbeat=%d, threshold=%d)",
					got, tt.want, tt.lastHeartbeat, time.Now().Add(-3*heartbeat).Unix())
			}
		})
	}
}
