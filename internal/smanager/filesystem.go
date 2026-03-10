package smanager

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/go-git/go-git/v5"

	"github.com/compose-spec/compose-go/v2/loader"
	"github.com/compose-spec/compose-go/v2/types"
	composeapi "github.com/docker/compose/v2/pkg/api"
	"github.com/docker/compose/v2/pkg/compose"

	"github.com/docker/cli/cli/command"
	"github.com/docker/cli/cli/flags"
	"github.com/docker/docker/api/types/volume"
	"github.com/docker/docker/client"
)

// ---------------------------------------------------------------------------
// fileSystem interface + osFileSystem
// ---------------------------------------------------------------------------

type fileSystem interface {
	DirExists(path string) (bool, error)
	ListDirectoriesFlat(path string) ([]string, error)
	ListFiles(path string) ([]string, error)
	ReadFile(path string) ([]byte, error)
	CloneRepo(repoURL, destination string) error
	PullRepo(repoPath string) error
}

type fileSystemImpl struct{}

func (fs *fileSystemImpl) ListDirectoriesFlat(path string) ([]string, error) {
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, err
	}

	var dirs []string
	for _, entry := range entries {
		if entry.IsDir() && !strings.HasPrefix(entry.Name(), ".") {
			dirs = append(dirs, entry.Name())
		}
	}
	return dirs, nil
}

func (fs *fileSystemImpl) ListFiles(path string) ([]string, error) {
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

func (fs *fileSystemImpl) ReadFile(path string) ([]byte, error) {
	return os.ReadFile(path)
}

func (fs *fileSystemImpl) DirExists(path string) (bool, error) {
	info, err := os.Stat(path)
	if os.IsNotExist(err) || errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return info.IsDir(), nil
}

// CloneRepo clones repoURL into destination using go-git.
func (fs *fileSystemImpl) CloneRepo(repoURL, destination string) error {
	_, err := git.PlainClone(destination, false, &git.CloneOptions{
		URL:               repoURL,
		InsecureSkipTLS:   true,
		RecurseSubmodules: git.DefaultSubmoduleRecursionDepth,
	})
	if err != nil {
		return fmt.Errorf("git clone %q into %q: %w", repoURL, destination, err)
	}
	return nil
}

// PullRepo performs a fast-forward pull inside repoPath using go-git.
func (fs *fileSystemImpl) PullRepo(repoPath string) error {
	repo, err := git.PlainOpen(repoPath)
	if err != nil {
		return fmt.Errorf("open repo %q: %w", repoPath, err)
	}
	wt, err := repo.Worktree()
	if err != nil {
		return fmt.Errorf("get worktree %q: %w", repoPath, err)
	}
	err = wt.Pull(&git.PullOptions{
		InsecureSkipTLS: true,
	})
	if err != nil && !errors.Is(err, git.NoErrAlreadyUpToDate) {
		return fmt.Errorf("git pull in %q: %w", repoPath, err)
	}
	return nil
}

// ---------------------------------------------------------------------------
// dockerHandler interface + dockerHandlerImpl
// ---------------------------------------------------------------------------

type dockerHandler interface {
	GetProject(composePath string) (*types.Project, error)
	Up(ctx context.Context, project *types.Project) error
	Down(ctx context.Context, project *types.Project) error
	CreateVolume(ctx context.Context, volumeName, bindLocation string) error
	PullProject(ctx context.Context, project *types.Project) error
}

// dockerHandlerImpl delegates compose operations to the Docker Compose SDK
// (github.com/docker/compose/v2) instead of reimplementing container
// orchestration against the low-level Docker Engine API.
type dockerHandlerImpl struct {
	composeService composeapi.Compose
	dockerCli      client.APIClient
}

func newDockerHandlerImpl() (*dockerHandlerImpl, error) {
	// Create a Docker CLI instance required by the compose SDK.
	cli, err := command.NewDockerCli()
	if err != nil {
		return nil, fmt.Errorf("create docker cli: %w", err)
	}
	if err := cli.Initialize(flags.NewClientOptions()); err != nil {
		return nil, fmt.Errorf("initialize docker cli: %w", err)
	}

	return &dockerHandlerImpl{
		composeService: compose.NewComposeService(cli),
		dockerCli:      cli.Client(),
	}, nil
}

// GetProject loads a compose project from the given directory. It expects a
// docker-compose.yml file to be present there.
func (dh *dockerHandlerImpl) GetProject(composePath string) (*types.Project, error) {
	config := types.ConfigDetails{
		WorkingDir: composePath,
		ConfigFiles: []types.ConfigFile{
			{Filename: filepath.Join(composePath, "docker-compose.yml")},
		},
	}
	return loader.LoadWithContext(context.Background(), config)
}

// Up delegates to the compose SDK to bring up all services in the project.
// This handles network creation, dependency ordering, image pulling, container
// creation/recreation, and all other compose-up semantics automatically.
func (dh *dockerHandlerImpl) Up(ctx context.Context, project *types.Project) error {
	return dh.composeService.Up(ctx, project, composeapi.UpOptions{
		Create: composeapi.CreateOptions{
			RemoveOrphans: true,
			Recreate:      composeapi.RecreateDiverged,
			QuietPull:     true,
		},
	})
}

// Down delegates to the compose SDK to stop and remove all containers
// belonging to the project.
func (dh *dockerHandlerImpl) Down(ctx context.Context, project *types.Project) error {
	return dh.composeService.Down(ctx, project.Name, composeapi.DownOptions{
		RemoveOrphans: true,
		Project:       project,
	})
}

// CreateVolume creates a Docker named volume backed by a bind mount at
// bindLocation. If the volume already exists the call is a no-op.
func (dh *dockerHandlerImpl) CreateVolume(ctx context.Context, name, bindLocation string) error {
	// Ensure the host directory exists.
	if err := os.MkdirAll(bindLocation, 0o755); err != nil {
		return fmt.Errorf("create bind directory %q: %w", bindLocation, err)
	}

	volOptions := volume.CreateOptions{
		Name:   name,
		Driver: "local",
		Labels: map[string]string{"managed_by": "keeper"},
		DriverOpts: map[string]string{
			"type":   "none",
			"device": bindLocation,
			"o":      "bind",
		},
	}
	if _, err := dh.dockerCli.VolumeCreate(ctx, volOptions); err != nil {
		return fmt.Errorf("create volume %q: %w", name, err)
	}
	return nil
}

// PullProject delegates to the compose SDK to pull the latest images for
// every service defined in the project.
func (dh *dockerHandlerImpl) PullProject(ctx context.Context, project *types.Project) error {
	return dh.composeService.Pull(ctx, project, composeapi.PullOptions{
		Quiet: true,
	})
}
