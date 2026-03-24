// Package hardware provides functions to check CPU, RAM, and Disk usage, as well as network connectivity.
package hardware

import (
	"context"
	"net"
	"time"

	"github.com/shirou/gopsutil/cpu"
	"github.com/shirou/gopsutil/disk"
	"github.com/shirou/gopsutil/mem"
)

type MemorySnapshot struct {
	UsedPercent float64 `json:"used_percent"`
	UsedGB      float64 `json:"used_gb"`
	TotalGB     float64 `json:"total_gb"`
}

type DiskSnapshot struct {
	UsedPercent float64 `json:"used_percent"`
	FreeGB      float64 `json:"free_gb"`
	TotalGB     float64 `json:"total_gb"`
}

func GetCPUUsage(ctx context.Context, interval time.Duration) (float64, error) {
	cpuPercent, err := cpu.PercentWithContext(ctx, interval, false)
	if err != nil {
		return 0, err
	}

	return cpuPercent[0], nil
}

func GetMemoryUsage(ctx context.Context) (MemorySnapshot, error) {
	v, err := mem.VirtualMemoryWithContext(ctx)
	if err != nil {
		return MemorySnapshot{}, err
	}

	return MemorySnapshot{
		UsedPercent: v.UsedPercent,
		UsedGB:      float64(v.Used) / 1024 / 1024 / 1024,
		TotalGB:     float64(v.Total) / 1024 / 1024 / 1024,
	}, nil
}

func GetDiskUsage(ctx context.Context, path string) (DiskSnapshot, error) {
	pathUsage, err := disk.UsageWithContext(ctx, path)
	if err != nil {
		return DiskSnapshot{}, err
	}

	return DiskSnapshot{
		UsedPercent: pathUsage.UsedPercent,
		FreeGB:      float64(pathUsage.Free) / 1024 / 1024 / 1024,
		TotalGB:     float64(pathUsage.Total) / 1024 / 1024 / 1024,
	}, nil
}

func CheckTCPConn(uri string, timeout time.Duration) bool {
	// Simple TCP handshake to check internet access
	conn, err := net.DialTimeout("tcp", uri, timeout)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}
