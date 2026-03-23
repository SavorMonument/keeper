package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"keeper/internal/cluster"
	"keeper/internal/config"
	"keeper/internal/hardware"

	"github.com/gdamore/tcell/v2"
	"github.com/pebbe/zmq4"
	"github.com/rivo/tview"
)

const (
	defaultInstallConfigPath = "/opt/keeper/config.yml"
	defaultLocalConfigPath   = "./config.yml"
	maxLogLines              = 200
)

type nodeView struct {
	ID              int
	Hostname        string
	IP              string
	Role            cluster.Role
	GatewayHealthy  bool
	DRBDHealthy     bool
	ForcedUnhealthy bool
	CPUSnapshot     float64
	MemorySnapshot  hardware.MemorySnapshot
	DiskSnapshots   []hardware.DiskSnapshot
	RunningServices []string
	LastUpdate      time.Time
}

func (n *nodeView) isHealthy() bool {
	return n.GatewayHealthy && n.DRBDHealthy && !n.ForcedUnhealthy
}

type dashboardModel struct {
	mu      sync.RWMutex
	nodes   map[int]*nodeView
	order   []int
	logText []string
	started time.Time
}

func newDashboardModel(cfg *config.Config) *dashboardModel {
	m := &dashboardModel{
		nodes:   make(map[int]*nodeView, len(cfg.Nodes)),
		order:   make([]int, 0, len(cfg.Nodes)),
		started: time.Now(),
	}

	for i, n := range cfg.Nodes {
		m.nodes[i] = &nodeView{
			ID:       i,
			Hostname: n.Name,
			IP:       n.IP,
			Role:     cluster.RoleUnknown,
		}
		m.order = append(m.order, i)
	}

	sort.Ints(m.order)
	return m
}

func (m *dashboardModel) updateNodeFromStateEvent(event *cluster.Event) error {
	typed, err := event.ParseNodeStateEventData()
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	node, ok := m.nodes[typed.ID]
	if !ok {
		node = &nodeView{ID: typed.ID}
		m.nodes[typed.ID] = node
		m.order = append(m.order, typed.ID)
		sort.Ints(m.order)
	}

	node.Role = typed.Role
	node.GatewayHealthy = typed.GatewayHealthy
	node.DRBDHealthy = typed.DRBDHealthy
	node.ForcedUnhealthy = typed.ForcedUnhealthy
	node.CPUSnapshot = readFloat(event.Data["cpuSnapshot"])
	node.MemorySnapshot = readMemorySnapshot(event.Data["memorySnapshot"])
	node.DiskSnapshots = readDiskSnapshots(event.Data["diskSnapshots"])
	node.RunningServices = readStringSlice(event.Data["runningServices"])
	node.LastUpdate = time.Now()

	if host, ok := event.Data["hostname"].(string); ok && host != "" {
		node.Hostname = host
	}
	if ip, ok := event.Data["ip"].(string); ok && ip != "" {
		node.IP = ip
	}

	return nil
}

func (m *dashboardModel) updateNodeFromHearthbeatEvent(event *cluster.Event) error {
	typed, err := event.ParseHeartbeatEventData()
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	node, ok := m.nodes[typed.ID]
	if !ok {
		node = &nodeView{ID: typed.ID}
		m.nodes[typed.ID] = node
		m.order = append(m.order, typed.ID)
		sort.Ints(m.order)
	}

	node.LastUpdate = time.Unix(typed.Timestamp, 0)

	return nil
}

func (m *dashboardModel) appendLogf(format string, args ...any) {
	m.mu.Lock()
	defer m.mu.Unlock()

	line := fmt.Sprintf("%s %s", time.Now().Format("15:04:05"), fmt.Sprintf(format, args...))
	m.logText = append(m.logText, line)
	if len(m.logText) > maxLogLines {
		m.logText = m.logText[len(m.logText)-maxLogLines:]
	}
}

func (m *dashboardModel) snapshot() ([]*nodeView, []string, time.Time) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	nodes := make([]*nodeView, 0, len(m.order))
	for _, id := range m.order {
		if n, ok := m.nodes[id]; ok {
			copyNode := *n
			copyNode.RunningServices = append([]string(nil), n.RunningServices...)
			copyNode.DiskSnapshots = append([]hardware.DiskSnapshot(nil), n.DiskSnapshots...)
			nodes = append(nodes, &copyNode)
		}
	}

	logs := append([]string(nil), m.logText...)
	return nodes, logs, m.started
}

func (m *dashboardModel) healthyForID(id int) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()

	n, ok := m.nodes[id]
	if !ok {
		return false
	}
	return n.isHealthy()
}

func readFloat(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case float32:
		return float64(n)
	case int:
		return float64(n)
	case int64:
		return float64(n)
	case json.Number:
		f, err := n.Float64()
		if err == nil {
			return f
		}
	}
	return 0
}

func readMemorySnapshot(v any) hardware.MemorySnapshot {
	m, ok := v.(map[string]any)
	if !ok {
		return hardware.MemorySnapshot{}
	}

	return hardware.MemorySnapshot{
		UsedPercent: readFloat(m["UsedPercent"]),
		UsedGB:      readFloat(m["UsedGB"]),
		TotalGB:     readFloat(m["TotalGB"]),
	}
}

func readDiskSnapshots(v any) []hardware.DiskSnapshot {
	raw, ok := v.([]any)
	if !ok {
		return nil
	}

	out := make([]hardware.DiskSnapshot, 0, len(raw))
	for _, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		out = append(out, hardware.DiskSnapshot{
			UsedPercent: readFloat(m["UsedPercent"]),
			FreeGB:      readFloat(m["FreeGB"]),
			TotalGB:     readFloat(m["TotalGB"]),
		})
	}

	return out
}

func readStringSlice(v any) []string {
	raw, ok := v.([]any)
	if !ok {
		if direct, ok := v.([]string); ok {
			return append([]string(nil), direct...)
		}
		return nil
	}

	out := make([]string, 0, len(raw))
	for _, item := range raw {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func loadConfig(path string) (*config.Config, string, error) {
	if path != "" {
		cfg, err := config.FromFile(path)
		return cfg, path, err
	}

	for _, candidate := range []string{defaultInstallConfigPath, defaultLocalConfigPath} {
		cfg, err := config.FromFile(candidate)
		if err == nil {
			return cfg, candidate, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return nil, "", err
		}
	}

	return nil, "", fmt.Errorf("no config file found (checked %s and %s)", defaultInstallConfigPath, defaultLocalConfigPath)
}

func render(table *tview.Table, logView *tview.TextView, model *dashboardModel, staleAfter time.Duration) {
	nodes, logs, started := model.snapshot()
	now := time.Now()

	table.Clear()
	headers := []string{
		"ID", "Host", "IP", "Role", "Healthy", "Gateway", "DRBD", "Forced", "CPU%", "Mem%", "Mem(GB)", "Disk Free(GB)", "Services", "Last Update",
	}
	for c, h := range headers {
		cell := tview.NewTableCell(h).
			SetSelectable(false).
			SetAlign(tview.AlignLeft).
			SetTextColor(tcell.ColorYellow)
		table.SetCell(0, c, cell)
	}

	for i, node := range nodes {
		row := i + 1
		isStale := false
		if node.LastUpdate.IsZero() {
			isStale = now.Sub(started) > staleAfter
		} else {
			isStale = now.Sub(node.LastUpdate) > staleAfter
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
			{text: node.Role.String(), color: tcell.ColorLightSkyBlue},
			{text: healthText, color: healthColor},
			{text: boolText(node.GatewayHealthy), color: boolColor(node.GatewayHealthy)},
			{text: boolText(node.DRBDHealthy), color: boolColor(node.DRBDHealthy)},
			{text: boolText(node.ForcedUnhealthy), color: boolColor(!node.ForcedUnhealthy)},
			{text: fmt.Sprintf("%.1f", node.CPUSnapshot), color: tcell.ColorWhite},
			{text: fmt.Sprintf("%.1f", node.MemorySnapshot.UsedPercent), color: tcell.ColorWhite},
			{text: fmt.Sprintf("%.1f/%.1f", node.MemorySnapshot.UsedGB, node.MemorySnapshot.TotalGB), color: tcell.ColorWhite},
			{text: fmt.Sprintf("%.1f", diskFree), color: tcell.ColorWhite},
			{text: serviceText, color: tcell.ColorWhite},
			{text: lastUpdate, color: lastUpdateColor},
		}

		for col, cell := range cells {
			table.SetCell(row, col, tview.NewTableCell(cell.text).SetTextColor(cell.color))
		}
	}

	logView.SetText(strings.Join(logs, "\n"))
	logView.ScrollToEnd()
}

func boolText(v bool) string {
	if v {
		return "YES"
	}
	return "NO"
}

func boolColor(v bool) tcell.Color {
	if v {
		return tcell.ColorGreen
	}
	return tcell.ColorIndianRed
}

func emptyFallback(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}

func subscribe(
	ctx context.Context,
	cfg *config.Config,
	out chan<- *cluster.Event,
	onLog func(string, ...any),
) error {
	sub, err := zmq4.NewSocket(zmq4.SUB)
	if err != nil {
		return fmt.Errorf("create ZMQ socket: %w", err)
	}

	if err := sub.SetSubscribe(""); err != nil {
		_ = sub.Close()
		return fmt.Errorf("set ZMQ subscribe filter: %w", err)
	}

	_ = sub.SetReconnectIvl(100 * time.Millisecond)
	_ = sub.SetReconnectIvlMax(cluster.ReconnectMAXInterval)
	_ = sub.SetTcpKeepalive(1)
	_ = sub.SetTcpKeepaliveIdle(30)

	for idx, node := range cfg.Nodes {
		addr := fmt.Sprintf("tcp://%s:%d", node.IP, cfg.Cluster.ZMQStartPort+idx)
		if err := sub.Connect(addr); err != nil {
			onLog("connect failed %s (%v)", addr, err)
			continue
		}
		onLog("connected %s", addr)
	}

	go func() {
		defer func() {
			_ = sub.Close()
			close(out)
		}()

		poller := zmq4.NewPoller()
		poller.Add(sub, zmq4.POLLIN)

		for {
			select {
			case <-ctx.Done():
				return
			default:
			}

			sockets, err := poller.Poll(250 * time.Millisecond)
			if err != nil {
				onLog("poll error: %v", err)
				continue
			}

			for _, socket := range sockets {
				if socket.Socket != sub {
					continue
				}

				raw, err := sub.Recv(0)
				if err != nil {
					onLog("recv error: %v", err)
					continue
				}

				var event cluster.Event
				dec := json.NewDecoder(bytes.NewBufferString(raw))
				dec.UseNumber()
				if err := dec.Decode(&event); err != nil {
					onLog("invalid event payload: %v", err)
					continue
				}

				if event.Type != cluster.NodeStateEvent && event.Type != cluster.HeartbeatEvent {
					continue
				}

				select {
				case out <- &event:
				case <-ctx.Done():
					return
				}
			}
		}
	}()

	return nil
}

func main() {
	var configPath string
	flag.StringVar(&configPath, "config", "", "Path to keeper config file")
	flag.Parse()

	cfg, resolvedPath, err := loadConfig(configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load config: %v\n", err)
		os.Exit(1)
	}

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	model := newDashboardModel(cfg)
	model.appendLogf("config loaded from %s", resolvedPath)

	app := tview.NewApplication()

	header := tview.NewTextView().
		SetText(" keeper cluster overview (NodeState events)").
		SetDynamicColors(true)
	header.SetBorder(true).SetTitle("keepertui")

	table := tview.NewTable().
		SetBorders(false).
		SetFixed(1, 0)
	table.SetBorder(true).SetTitle("Nodes")

	logs := tview.NewTextView().
		SetDynamicColors(true).
		SetScrollable(true)
	logs.SetBorder(true).SetTitle("Event Log")

	footer := tview.NewTextView().
		SetText(" q or Ctrl+C to quit ")
	footer.SetBorder(true)

	root := tview.NewFlex().
		SetDirection(tview.FlexRow).
		AddItem(header, 3, 0, false).
		AddItem(table, 0, 1, true).
		AddItem(logs, 10, 0, false).
		AddItem(footer, 3, 0, false)

	app.SetRoot(root, true)
	app.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyCtrlC || event.Rune() == 'q' || event.Rune() == 'Q' {
			cancel()
			app.Stop()
			return nil
		}
		return event
	})

	events := make(chan *cluster.Event, 128)
	if err := subscribe(ctx, cfg, events, model.appendLogf); err != nil {
		fmt.Fprintf(os.Stderr, "subscribe failed: %v\n", err)
		os.Exit(1)
	}

	staleAfter := time.Duration(cfg.Cluster.HearthbeatIntervalSec*3) * time.Second
	render(table, logs, model, staleAfter)

	go func() {
		<-ctx.Done()
		app.QueueUpdateDraw(func() {
			model.appendLogf("stopping")
			render(table, logs, model, staleAfter)
		})
		app.Stop()
	}()

	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				app.QueueUpdateDraw(func() {
					render(table, logs, model, staleAfter)
				})
			}
		}
	}()

	go func() {
		for event := range events {
			ev := event
			var updateErr error
			if ev.Type == cluster.HeartbeatEvent {
				updateErr = model.updateNodeFromHearthbeatEvent(ev)
			} else {
				updateErr = model.updateNodeFromStateEvent(ev)
			}
			app.QueueUpdateDraw(func() {
				if updateErr != nil {
					model.appendLogf("parse event error: %v", updateErr)
				} else {
					typed, parseErr := ev.ParseNodeStateEventData()
					if parseErr == nil {
						model.appendLogf("node %d update role=%s healthy=%t", typed.ID, typed.Role.String(), model.healthyForID(typed.ID))
					}
				}
				render(table, logs, model, staleAfter)
			})
		}
	}()

	if err := app.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "tui failed: %v\n", err)
		os.Exit(1)
	}
}
