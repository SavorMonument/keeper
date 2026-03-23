package smanager

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"
)

type DrbdManager interface {
	PromoteToPrimary(resource string) error
	DemoteToSecondary(resource string) error
	UpResource(resource string) error
}

type FileSystem interface {
	CreateDir(path string) error
	Mount(ctx context.Context, src, dst string) error
	Unmount(ctx context.Context, path string) error
}

type VIPManager interface {
	AddVIP(ifaceName, vipAddr string) error
	DelVIP(ifaceName, vipAddr string) error
}

type ServiceManager struct {
	vipInterface           string
	vip                    string
	drbdResource           string
	drbdDevice             string
	clusterStorageLocation string
	vipManager             VIPManager
	dockerServiceManager   *DockerServiceManager
	drbdManager            DrbdManager
	fileSystem             FileSystem
}

func NewServiceManager(
	storagePath string,
	installPath string,
	repoURL string,
	vipInterface string,
	vip string,
	clusterIP string,
	drbdResource string,
	drbdDevice string,
	DrbdManager DrbdManager,
) (*ServiceManager, error) {
	dsm, err := NewDockerServiceManager(storagePath, installPath, repoURL, clusterIP)
	if err != nil {
		return nil, err
	}

	if vip == "" {
		return nil, fmt.Errorf("VIP cannot be empty")
	} else if vipInterface == "" {
		return nil, fmt.Errorf("VIP interface cannot be empty")
	} else if DrbdManager == nil {
		return nil, fmt.Errorf("DRBD manager cannot be nil")
	} else if drbdResource == "" {
		return nil, fmt.Errorf("DRBD resource cannot be empty")
	} else if storagePath == "" {
		return nil, fmt.Errorf("storage path cannot be empty")
	} else if drbdDevice == "" {
		return nil, fmt.Errorf("DRBD device cannot be empty")
	}

	fileSystem := &fileSystemImpl{}
	return &ServiceManager{
		vipManager:             &realVIPManager{},
		vipInterface:           vipInterface,
		vip:                    vip,
		drbdResource:           drbdResource,
		drbdDevice:             drbdDevice,
		clusterStorageLocation: storagePath,
		dockerServiceManager:   dsm,
		drbdManager:            DrbdManager,
		fileSystem:             fileSystem,
	}, nil
}

func (sm *ServiceManager) Init(ctx context.Context) error {
	if err := sm.fileSystem.CreateDir(sm.clusterStorageLocation); err != nil {
		slog.Warn("Failed to create cluster storage directory", "error", err)
		return err
	}

	err := sm.drbdManager.UpResource(sm.drbdResource)
	if err != nil {
		slog.Warn("Failed to bring up DRBD resource", "error", err)
		return err
	}

	return sm.dockerServiceManager.Init(ctx)
}

func (sm *ServiceManager) tryRollBack(rollbackFuncs []func() error) {
	slog.Warn("operation failed, rolling back changes")
	for i := len(rollbackFuncs) - 1; i >= 0; i-- {
		if err := rollbackFuncs[i](); err != nil {
			// Log the error but continue rolling back
			slog.Error("rollback failed, continuing...", "error", err)
		}
	}
}

func (sm *ServiceManager) GetRunningServices() []string {
	running := sm.dockerServiceManager.GetRunning()
	return slices.Sorted(maps.Keys(running))
}

func (sm *ServiceManager) Start(ctx context.Context) error {
	rollbackFuncs := []func() error{}

	slog.Info("Starting services")
	if err := sm.vipManager.AddVIP(sm.vipInterface, sm.vip); err != nil {
		slog.Warn("Failed to add VIP", "error", err)
		return err
	}
	slog.Info("VIP added successfully", "interface", sm.vipInterface, "vip", sm.vip)

	rollbackFuncs = append(rollbackFuncs, func() error {
		return sm.vipManager.DelVIP(sm.vipInterface, sm.vip)
	})

	if ctx.Err() != nil {
		return ctx.Err()
	}

	if err := sm.drbdManager.PromoteToPrimary(sm.drbdResource); err != nil {
		slog.Warn("Failed to promote DRBD to primary", "error", err)
		sm.tryRollBack(rollbackFuncs)
		return err
	}
	slog.Info("DRBD promoted to primary successfully", "resource", sm.drbdResource)

	if ctx.Err() != nil {
		return ctx.Err()
	}

	rollbackFuncs = append(rollbackFuncs, func() error {
		return sm.drbdManager.DemoteToSecondary(sm.drbdResource)
	})

	if err := sm.fileSystem.Mount(ctx, sm.drbdDevice, sm.clusterStorageLocation); err != nil {
		slog.Warn("Failed to mount cluster storage", "error", err)
		sm.tryRollBack(rollbackFuncs)
		return err
	}
	slog.Info("Cluster storage mounted successfully", "location", sm.clusterStorageLocation)

	if ctx.Err() != nil {
		return ctx.Err()
	}

	rollbackFuncs = append(rollbackFuncs, func() error {
		return sm.fileSystem.Unmount(ctx, sm.clusterStorageLocation)
	})

	if err := sm.dockerServiceManager.Start(ctx); err != nil {
		slog.Warn("Failed to start Docker services", "error", err)
		sm.tryRollBack(rollbackFuncs)
		return err
	}
	slog.Info("Docker services started successfully")

	return nil
}

func (sm *ServiceManager) Stop(ctx context.Context) error {
	slog.Info("Stopping services")

	if err := sm.dockerServiceManager.Stop(ctx); err != nil {
		return err
	}

	slog.Info("Docker services stopped successfully")

	if err := sm.vipManager.DelVIP(sm.vipInterface, sm.vip); err != nil {
		slog.Warn("Failed to remove VIP", "error", err)
		return err
	}

	slog.Info("VIP removed successfully", "interface", sm.vipInterface, "vip", sm.vip)

	if ctx.Err() != nil {
		return ctx.Err()
	}

	if err := sm.fileSystem.Unmount(ctx, sm.drbdDevice); err != nil {
		slog.Warn("Failed to unmount cluster storage", "error", err)
		return err
	}

	slog.Info("Cluster storage unmounted successfully", "location", sm.clusterStorageLocation)

	if ctx.Err() != nil {
		return ctx.Err()
	}

	if err := sm.drbdManager.DemoteToSecondary(sm.drbdResource); err != nil {
		slog.Warn("Failed to demote DRBD to secondary", "error", err)
		return err
	}

	slog.Info("DRBD demoted to secondary successfully", "resource", sm.drbdResource)

	return nil
}

func (sm *ServiceManager) Update(ctx context.Context) error {
	if err := sm.dockerServiceManager.Update(ctx); err != nil {
		return err
	}
	return nil
}
