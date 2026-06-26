// Package app
package app

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"keeper/internal/cluster"
	"keeper/internal/config"
	"keeper/internal/keepertui/clustercomm"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

type App struct {
	app        *tview.Application
	cfg        *config.Config
	selectMode bool
	staleAfter time.Duration
	model      *dashboardModel
	pages      *tview.Pages
	header     *tview.TextView
	table      *tview.Table
	logs       *tview.TextView
	footer     *tview.TextView
}

func NewAppFromConfig(cfg *config.Config) (*App, error) {
	app := tview.NewApplication()

	header := tview.NewTextView().
		SetText(" keeper cluster overview (NodeState events)").
		SetDynamicColors(true)
	header.SetBorder(true).SetTitle("keepertui")

	table := tview.NewTable().
		SetBorders(false).
		SetSelectable(true, false).
		SetFixed(1, 0)
	table.SetBorder(true).SetTitle("Nodes")

	logs := tview.NewTextView().
		SetDynamicColors(true).
		SetScrollable(true)
	logs.SetBorder(true).SetTitle("Event Log")

	footer := tview.NewTextView().
		SetText("")
	footer.SetBorder(true)

	root := tview.NewFlex().
		SetDirection(tview.FlexRow).
		AddItem(header, 3, 0, false).
		AddItem(table, 0, 1, true).
		AddItem(logs, 0, 1, false).
		AddItem(footer, 3, 0, false)

	pages := tview.NewPages().AddPage("main", root, true, true)
	app.SetRoot(pages, true)

	selectMode := false
	if len(cfg.Nodes) > 0 {
		table.Select(1, 0)
	}
	table.SetSelectable(false, false)

	staleAfter := time.Duration(cfg.Cluster.HearthbeatIntervalSec*3) * time.Second
	model := newDashboardModelFromConfig(cfg)

	return &App{
		app:        app,
		cfg:        cfg,
		selectMode: selectMode,
		staleAfter: staleAfter,
		model:      model,
		pages:      pages,
		header:     header,
		table:      table,
		logs:       logs,
		footer:     footer,
	}, nil
}

func (a *App) updateFooter() {
	if a.selectMode {
		a.footer.SetText(" mode: SELECT | tab toggle mode | arrows select row | f force_unhealthy | c clear | u update services | r restart services | q quit")
	} else {
		a.footer.SetText(" mode: VIEW | tab toggle mode | no row selection | f/c/u/r disabled | q quit")
	}
}

func (a *App) Run(
	ctx context.Context,
	cancel context.CancelFunc,
) error {
	events, err := clustercomm.Subscribe(ctx, a.cfg, a.model.appendLogf)
	if err != nil {
		return fmt.Errorf("subscribe cluster events: %w", err)
	}

	a.updateFooter()
	a.app.SetFocus(a.table)
	a.app.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyTAB {
			a.selectMode = !a.selectMode
			if a.selectMode {
				a.table.SetSelectable(true, false)
				if selectedNodeID(a.table) < 0 && len(a.cfg.Nodes) > 0 {
					a.table.Select(1, 0)
				}
				a.app.SetFocus(a.table)
			} else {
				a.table.SetSelectable(false, false)
				a.app.SetFocus(a.table)
			}
			a.updateFooter()
			return nil
		}

		if event.Key() == tcell.KeyCtrlC || event.Rune() == 'q' || event.Rune() == 'Q' {
			cancel()
			a.app.Stop()
			return nil
		}

		if event.Rune() == 'f' || event.Rune() == 'F' {
			if !a.selectMode {
				a.model.appendLogf("switch to SELECT mode (tab) to send commands")
				return nil
			}
			nodeID := selectedNodeID(a.table)
			if nodeID < 0 {
				a.model.appendLogf("select a target node first")
				return nil
			}
			a.showConfirmSend(nodeID, cluster.ForceUnhleathyECommand)
			return nil
		}
		if event.Rune() == 'c' || event.Rune() == 'C' {
			if !a.selectMode {
				a.model.appendLogf("switch to SELECT mode (tab) to send commands")
				return nil
			}
			nodeID := selectedNodeID(a.table)
			if nodeID < 0 {
				a.model.appendLogf("select a target node first")
				return nil
			}
			a.showConfirmSend(nodeID, cluster.ForceUnhleathyClearECommand)
			return nil
		}
		if event.Rune() == 'u' || event.Rune() == 'U' {
			if !a.selectMode {
				a.model.appendLogf("switch to SELECT mode (tab) to send commands")
				return nil
			}
			nodeID := selectedNodeID(a.table)
			if nodeID < 0 {
				a.model.appendLogf("select a target node first")
				return nil
			}
			a.showConfirmSend(nodeID, cluster.UpdateServices)
			return nil
		}
		if event.Rune() == 'r' || event.Rune() == 'R' {
			if !a.selectMode {
				a.model.appendLogf("switch to SELECT mode (tab) to send commands")
				return nil
			}
			nodeID := selectedNodeID(a.table)
			if nodeID < 0 {
				a.model.appendLogf("select a target node first")
				return nil
			}
			a.showConfirmSend(nodeID, cluster.RestartServices)
			return nil
		}
		return event
	})

	a.render()

	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				a.app.QueueUpdateDraw(func() {
					a.model.appendLogf("stopping")
					a.render()
				})
				a.app.Stop()
				return
			case <-ticker.C:
				a.app.QueueUpdateDraw(func() {
					a.render()
				})
			case ev := <-events:
				var updateErr error
				switch ev.Type {
				case cluster.HeartbeatEvent:
					updateErr = a.model.updateNodeFromHearthbeatEvent(ev)
				case cluster.NodeStateEvent:
					updateErr = a.model.updateNodeFromStateEvent(ev)
				}
				a.app.QueueUpdateDraw(func() {
					if updateErr != nil {
						a.model.appendLogf("parse event error: %v", updateErr)
					} else {
						a.model.appendLogf("%s", eventSummary(ev))
					}
					a.render()
				})
			}
		}
	}()

	if err := a.app.Run(); err != nil {
		return fmt.Errorf("run tview app: %w", err)
	}
	return nil
}

func (a *App) render() {
	nodes, logs, started := a.model.snapshot()
	now := time.Now()

	a.table.Clear()
	headers := []string{
		"ID", "Host", "IP", "Role", "Healthy", "Gateway", "DRBD", "Forced", "CPU%", "Mem%", "Mem(GB)", "Disk Free(GB)", "Services", "Primary vote", "Last Update",
	}
	for c, h := range headers {
		cell := tview.NewTableCell(h).
			SetSelectable(false).
			SetAlign(tview.AlignLeft).
			SetTextColor(tcell.ColorYellow)
		a.table.SetCell(0, c, cell)
	}

	for i, node := range nodes {
		row := i + 1
		isStale := false
		if node.LastUpdate.IsZero() {
			isStale = now.Sub(started) > a.staleAfter
		} else {
			isStale = now.Sub(node.LastUpdate) > a.staleAfter
		}

		healthText := "NO"
		healthColor := tcell.ColorIndianRed
		if node.isHealthy() && !isStale {
			healthText = "YES"
			healthColor = tcell.ColorGreen
		}

		lastUpdate := "-"
		lastUpdateColor := tcell.ColorSilver
		if !node.LastUpdate.IsZero() {
			lastUpdate = now.Sub(node.LastUpdate).Round(time.Second).String() + " ago"
		}
		if isStale {
			lastUpdateColor = tcell.ColorIndianRed
		}

		serviceText := "-"
		if len(node.RunningServices) > 0 {
			serviceText = strings.Join(node.RunningServices, ",")
		}

		diskFree := 0.0
		if len(node.DiskSnapshots) > 0 {
			diskFree = node.DiskSnapshots[0].FreeGB
		}

		cells := []struct {
			text  string
			color tcell.Color
		}{
			{text: fmt.Sprintf("%d", node.ID), color: tcell.ColorWhite},
			{text: emptyFallback(node.Hostname, "-"), color: tcell.ColorWhite},
			{text: emptyFallback(node.IP, "-"), color: tcell.ColorWhite},
			{text: staleAwareRole(node.State, isStale).String(), color: tcell.ColorLightSkyBlue},
			{text: healthText, color: healthColor},
			{text: boolToText(staleAwareBool(node.GatewayHealthy, isStale)), color: boolToColor(staleAwareBool(node.GatewayHealthy, isStale))},
			{text: boolToText(staleAwareBool(node.DRBDHealthy, isStale)), color: boolToColor(staleAwareBool(node.DRBDHealthy, isStale))},
			{text: boolToText(node.ForcedUnhealthy), color: boolToColor(!node.ForcedUnhealthy)},
			{text: staleAwareFloat(node.CPUSnapshot, isStale), color: tcell.ColorWhite},
			{text: staleAwareFloat(node.MemorySnapshot.UsedPercent, isStale), color: tcell.ColorWhite},
			{text: staleAwareMem(node.MemorySnapshot, isStale), color: tcell.ColorWhite},
			{text: fmt.Sprintf("%.1f", diskFree), color: tcell.ColorWhite},
			{text: staleAwareString(serviceText, isStale), color: tcell.ColorWhite},
			{text: staleAwareString(strconv.Itoa(node.PrimaryVoteID), isStale), color: tcell.ColorWhite},
			{text: lastUpdate, color: lastUpdateColor},
		}

		for col, cell := range cells {
			a.table.SetCell(row, col, tview.NewTableCell(cell.text).SetTextColor(cell.color))
		}
	}

	a.logs.SetText(strings.Join(logs, "\n"))
	a.logs.ScrollToEnd()
}

func (a *App) showConfirmSend(
	nodeID int,
	command cluster.ExternalCommand,
) {
	if nodeID < 0 || nodeID >= len(a.cfg.Nodes) {
		a.model.appendLogf("invalid selected node id %d", nodeID)
		return
	}

	commandLabel := command.String()
	target := a.cfg.Nodes[nodeID]

	modal := tview.NewModal().
		SetText(fmt.Sprintf("Send %s to node %d (%s / %s)?", commandLabel, nodeID, target.Name, target.IP)).
		AddButtons([]string{"Send", "Cancel"}).
		SetDoneFunc(func(buttonIndex int, buttonLabel string) {
			a.pages.RemovePage("confirm")
			a.app.SetFocus(a.table)
			if buttonLabel != "Send" {
				return
			}

			go func() {
				err := clustercomm.PublishExternalCommand(a.cfg, nodeID, command)
				a.app.QueueUpdateDraw(func() {
					if err != nil {
						a.model.appendLogf("command %s to node %d failed: %v", commandLabel, nodeID, err)
						return
					}
					a.model.appendLogf("command %s sent to node %d (%s)", commandLabel, nodeID, target.IP)
				})
			}()
		})

	a.pages.AddPage("confirm", modal, true, true)
}
