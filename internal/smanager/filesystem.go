package smanager

import (
	"context"
	"errors"
	"os"

	"github.com/compose-spec/compose-go/loader"
	"github.com/compose-spec/compose-go/types"
	"github.com/docker/docker/api/types/volume"
	"github.com/docker/docker/client"
)

type fileSystem interface {
	DirExists(path string) (bool, error)
	ListDirectoriesFlat(path string) ([]string, error)
	ListFiles(path string) ([]string, error)
	ReadFile(path string) ([]byte, error)
	CloneRepo(repoURL, destination string) error
	PullRepo(repoPath string) error
}

type osFileSystem struct{}

func (fs *osFileSystem) ListDirectoriesFlat(path string) ([]string, error) {
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, err
	}

	var dirs []string
	for _, entry := range entries {
		if entry.IsDir() {
			dirs = append(dirs, entry.Name())
		}
	}
	return dirs, nil
}

func (fs *osFileSystem) ListFiles(path string) ([]string, error) {
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, err
	}

	var files []string
	for _, entry := range entries {
		if !entry.IsDir() {
			files = append(files, entry.Name())
		}
	}
	return files, nil
}

func (fs *osFileSystem) ReadFile(path string) ([]byte, error) {
	return os.ReadFile(path)
}

func (fs *osFileSystem) DirExists(path string) (bool, error) {
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return info.IsDir(), nil
}

func (fs *osFileSystem) CloneRepo(repoURL, destination string) error {
	return nil
}

func (fs *osFileSystem) PullRepo(repoPath string) error {
	return nil
}

type dockerHandler interface {
	GetProject(composePath string) (*types.Project, error)
	Up(ctx context.Context, project *types.Project) error
	Down(ctx context.Context, project *types.Project) error
	CreateVolume(ctx context.Context, volumeName, bindLocation string) error
	PullProject(ctx context.Context, project *types.Project) error
	ListRunningServices(composePath string) ([]string, error)
}

type dockerHandlerImpl struct{}

func (dh *dockerHandlerImpl) GetProject(composePath string) (*types.Project, error) {
	config := types.ConfigDetails{
		WorkingDir: composePath,
		ConfigFiles: []types.ConfigFile{
			{Filename: "docker-compose.yaml"},
		},
	}

	return loader.Load(config)
}

func (dh *dockerHandlerImpl) Up(ctx context.Context, project *types.Project) error {
	return nil
}

func (dh *dockerHandlerImpl) Down(ctx context.Context, project *types.Project) error {
	return nil
}

func (dh *dockerHandlerImpl) ListRunningServices(composePath string) ([]string, error) {
	return nil, nil
}

func (dh *dockerHandlerImpl) CreateVolume(ctx context.Context, name, bindLocation string) error {
	// 1. Initialize Client
	cli, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		return err
	}

	// 2. Define Volume Configuration
	volOptions := volume.CreateOptions{
		Name:   name,
		Driver: "local", // Default driver
		Labels: map[string]string{
			"managed_by": "keeper",
		},
		DriverOpts: map[string]string{
			"type":   "none",
			"device": bindLocation,
			"o":      "bind",
		},
	}

	// 3. Execute Creation
	if _, err := cli.VolumeCreate(ctx, volOptions); err != nil {
		return err
	}

	return nil
}

func (dh *dockerHandlerImpl) PullProject(ctx context.Context, project *types.Project) error {
	return nil
}
