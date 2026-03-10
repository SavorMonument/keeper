// Package smanager provides implementation for managing docker compose services.
package smanager

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"

	"keeper/internal/mslice"

	"github.com/compose-spec/compose-go/v2/types"
)

const ServiceDirName = "services"

type ServiceManager struct {
	storagePath string
	installPath string
	repoURL     string
	managedApps map[string]*types.Project
	isStarted   bool

	fileSystem    fileSystem
	dockerHandler dockerHandler
}

func NewServiceManager(
	storagePath string,
	installPath string,
	repoURL string,
) (*ServiceManager, error) {
	dh, err := newDockerHandlerImpl()
	if err != nil {
		return nil, fmt.Errorf("create docker handler: %w", err)
	}
	if storagePath == "" {
		return nil, fmt.Errorf("storage path cannot be empty")
	}
	if installPath == "" {
		return nil, fmt.Errorf("install path cannot be empty")
	}
	if !strings.HasPrefix(repoURL, "http") {
		return nil, fmt.Errorf("invalid repository URL: %s", repoURL)
	}
	return &ServiceManager{
		storagePath:   storagePath,
		installPath:   installPath,
		repoURL:       repoURL,
		managedApps:   make(map[string]*types.Project),
		fileSystem:    &fileSystemImpl{},
		dockerHandler: dh,
	}, nil
}

func (sm *ServiceManager) Init(ctx context.Context) error {
	if err := sm.cloneRepoIfMissing(); err != nil {
		return fmt.Errorf("failed to initialize services repository: %w", err)
	}

	return sm.Update(ctx)
}

func (sm *ServiceManager) Start(ctx context.Context) error {
	for name, prj := range sm.managedApps {
		if err := sm.upProject(ctx, prj); err != nil {
			return fmt.Errorf("failed to start project %s: %w", name, err)
		}
	}
	sm.isStarted = true
	return nil
}

func (sm *ServiceManager) Stop(ctx context.Context) error {
	for name, prj := range sm.managedApps {
		if err := sm.downProject(ctx, prj); err != nil {
			return fmt.Errorf("failed to stop project %s: %w", name, err)
		}
	}
	sm.isStarted = false
	return nil
}

func (sm *ServiceManager) Update(ctx context.Context) error {
	if err := sm.fileSystem.PullRepo(filepath.Join(sm.installPath, ServiceDirName)); err != nil {
		return fmt.Errorf("failed to pull repository: %w", err)
	}

	var apps []string
	if a, err := sm.fileSystem.ListDirectoriesFlat(filepath.Join(sm.installPath, ServiceDirName)); err != nil {
		return fmt.Errorf("failed to list service directories: %w", err)
	} else {
		apps = a
	}

	newApps := make(map[string]*types.Project)
	for _, app := range apps {

		if ctx.Err() != nil {
			return ctx.Err()
		}

		project, err := sm.dockerHandler.GetProject(filepath.Join(sm.installPath, ServiceDirName, app))
		if err != nil {
			return err
		}

		if err := sm.ensureVolumes(ctx, project); err != nil {
			return fmt.Errorf("failed to initialize volumes for project %s: %w", project.Name, err)
		}

		// Make sure to pull the latest image in order to be prepared for a quick failover
		if err := sm.dockerHandler.PullProject(ctx, project); err != nil {
			return fmt.Errorf("failed to pull project %s: %w", project.Name, err)
		}
		newApps[app] = project
	}

	if sm.isStarted {
		excludedApps := mslice.MapDiff(sm.managedApps, newApps)
		for name, prj := range excludedApps {
			err := sm.downProject(ctx, prj)
			if err != nil {
				return fmt.Errorf("failed to stop project %s: %w", name, err)
			}
		}

		newAndUpdatedApps := mslice.MapDiff(newApps, sm.managedApps)
		for inBoth, value := range mslice.MapIntersection(newAndUpdatedApps, sm.managedApps) {
			if reflect.DeepEqual(value, sm.managedApps[inBoth]) {
				newAndUpdatedApps[inBoth] = sm.managedApps[inBoth]
			}
		}

		for name, prj := range newAndUpdatedApps {
			if err := sm.upProject(ctx, prj); err != nil {
				return fmt.Errorf("failed to start project %s: %w", name, err)
			}
		}
	}
	sm.managedApps = newApps

	return nil
}

func (sm *ServiceManager) upProject(ctx context.Context, project *types.Project) error {
	if err := sm.dockerHandler.Up(ctx, project); err != nil {
		return fmt.Errorf("failed to up project %s: %w", project.Name, err)
	}
	return nil
}

func (sm *ServiceManager) downProject(ctx context.Context, project *types.Project) error {
	if err := sm.dockerHandler.Down(ctx, project); err != nil {
		return fmt.Errorf("failed to stop project %s: %w", project.Name, err)
	}
	return nil
}

func (sm *ServiceManager) cloneRepoIfMissing() error {
	if ok, err := sm.fileSystem.DirExists(filepath.Join(sm.installPath, ServiceDirName)); err != nil {
		return fmt.Errorf("failed to check directory: %w", err)
	} else if ok {
		return nil
	}

	if err := sm.fileSystem.CloneRepo(sm.repoURL, filepath.Join(sm.installPath, ServiceDirName)); err != nil {
		return fmt.Errorf("failed to clone repository: %w", err)
	}

	return nil
}

func (sm *ServiceManager) ensureVolumes(ctx context.Context, project *types.Project) error {
	for name, vol := range project.Volumes {
		if !vol.External {
			return fmt.Errorf("volume %s is not marked as external, expected all volumes to be external", name)
		}

		bindLocation := filepath.Join(sm.storagePath, "volumes", project.Name, name)
		err := sm.dockerHandler.CreateVolume(ctx, name, bindLocation)
		if err != nil {
			return fmt.Errorf("failed to create volume %s: %w", name, err)
		}
	}
	return nil
}
