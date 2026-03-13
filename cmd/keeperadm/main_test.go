package main

import (
	"testing"

	"keeper/internal/cluster"
)

func TestParseCommand(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    cluster.ExternalCommand
		wantErr bool
	}{
		{name: "force unhealthy underscore", input: "force_unhealthy", want: cluster.ForceUnhleathyECommand},
		{name: "force unhealthy dash", input: "force-unhealthy", want: cluster.ForceUnhleathyECommand},
		{name: "force unhealthy clear underscore", input: "force_unhealthy_clear", want: cluster.ForceUnhleathyClearECommand},
		{name: "force unhealthy clear dash", input: "force-unhealthy-clear", want: cluster.ForceUnhleathyClearECommand},
		{name: "invalid command", input: "unknown", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseCommand(tt.input)
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.want {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
		})
	}
}
