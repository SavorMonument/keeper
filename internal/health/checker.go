// Package health provides functions for performing health checks of the node
package health

import (
	"context"
	"net"
	"time"

	"github.com/shirou/gopsutil/cpu"
	"github.com/shirou/gopsutil/disk"
	"github.com/shirou/gopsutil/mem"
)

type MemorySnapshot struct {
	UsedPercent float64
	UsedMB      uint64
	TotalMB     uint64
}

type DiskSnapshot struct {
	UsedPercent float64
	FreeGB      uint64
	TotalGB     uint64
}

func GetCPUUsage(ctx context.Context, interval time.Duration) (float64, error) {
	cpuPercent, err := cpu.PercentWithContext(ctx, interval, false)
	if err != nil {
		return 0, err
	}

	return cpuPercent[0], nil
}

func GetRAMUsage(ctx context.Context) (MemorySnapshot, error) {
	v, err := mem.VirtualMemoryWithContext(ctx)
	if err != nil {
		return MemorySnapshot{}, err
	}

	return MemorySnapshot{
		UsedPercent: v.UsedPercent,
		UsedMB:      v.Used / 1024 / 1024,
		TotalMB:     v.Total / 1024 / 1024,
	}, nil
}

func GetDiskUsage(ctx context.Context, path string) (DiskSnapshot, error) {
	pathUsage, err := disk.UsageWithContext(ctx, path)
	if err != nil {
		return DiskSnapshot{}, err
	}

	return DiskSnapshot{
		UsedPercent: pathUsage.UsedPercent,
		FreeGB:      pathUsage.Free / 1024 / 1024 / 1024,
		TotalGB:     pathUsage.Total / 1024 / 1024 / 1024,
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
