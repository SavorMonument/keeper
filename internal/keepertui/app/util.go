package app

import (
	"fmt"
	"strings"

	"keeper/internal/cluster"
	"keeper/internal/hardware"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func boolToText(v bool) string {
	if v {
		return "YES"
	}
	return "NO"
}

func boolToColor(v bool) tcell.Color {
	if v {
		return tcell.ColorGreen
	}
	return tcell.ColorIndianRed
}

func staleAwareRole(role cluster.Role, stale bool) cluster.Role {
	if stale {
		return cluster.RoleUnreachable
	}
	return role
}

func staleAwareBool(v bool, stale bool) bool {
	if stale {
		return false
	}
	return v
}

func staleAwareFloat(v float64, stale bool) string {
	if stale {
		return "-"
	}
	return fmt.Sprintf("%.1f", v)
}

func staleAwareMem(v hardware.MemorySnapshot, stale bool) string {
	if stale {
		return "-"
	}
	return fmt.Sprintf("%.1f/%.1f", v.UsedGB, v.TotalGB)
}

func staleAwareString(v string, stale bool) string {
	if stale {
		return "-"
	}
	return v
}

func emptyFallback(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}

func selectedNodeID(table *tview.Table) int {
	row, _ := table.GetSelection()
	if row <= 0 {
		return -1
	}
	return row - 1
}

func eventSummary(ev *cluster.Event) string {
	switch ev.Type {
	case cluster.NodeStateEvent:
		d, err := ev.ParseNodeStateEventData()
		if err != nil {
			return fmt.Sprintf("node state parse error: %v", err)
		}
		return fmt.Sprintf("node %d state role=%s healthy=%t", d.ID, d.Role.String(), d.GatewayHealthy && d.DRBDHealthy && !d.ForcedUnhealthy)
	case cluster.HeartbeatEvent:
		d, err := ev.ParseHeartbeatEventData()
		if err != nil {
			return fmt.Sprintf("heartbeat parse error: %v", err)
		}
		return fmt.Sprintf("node %d heartbeat", d.ID)
	case cluster.ExtenalCommandEvent:
		d, err := ev.ParseExternalCommandEventData()
		if err != nil {
			return fmt.Sprintf("external command parse error: %v", err)
		}
		return fmt.Sprintf("external command %s for node %d", d.Command.String(), d.ID)
	default:
		return fmt.Sprintf("event %s", ev.Type.String())
	}
}
