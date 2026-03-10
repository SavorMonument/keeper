package smanager

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/go-git/go-git/v5"

	"github.com/compose-spec/compose-go/v2/loader"
	"github.com/compose-spec/compose-go/v2/types"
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

// dockerHandlerImpl delegates compose operations to the `docker compose` CLI
// instead of embedding the heavy Docker Compose SDK (which transitively pulls
// in Kubernetes, AWS SDK, BuildKit, and many other large dependencies).
type dockerHandlerImpl struct {
	dockerBin string // absolute path to the docker binary
}

func newDockerHandlerImpl() (*dockerHandlerImpl, error) {
	bin, err := exec.LookPath("docker")
	if err != nil {
		return nil, fmt.Errorf("docker binary not found in PATH: %w", err)
	}
	return &dockerHandlerImpl{dockerBin: bin}, nil
}

// composeFile returns the path to the docker-compose.yml file for a project.
func composeFile(project *types.Project) string {
	return filepath.Join(project.WorkingDir, "docker-compose.yml")
}

// run executes a command with the given context, returning a wrapped error
// that includes stderr output on failure.
func (dh *dockerHandlerImpl) run(ctx context.Context, args ...string) error {
	cmd := exec.CommandContext(ctx, dh.dockerBin, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %w\n%s", strings.Join(append([]string{"docker"}, args...), " "), err, out)
	}
	return nil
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

// Up shells out to `docker compose up` to bring up all services in the project.
func (dh *dockerHandlerImpl) Up(ctx context.Context, project *types.Project) error {
	return dh.run(ctx,
		"compose", "-f", composeFile(project), "-p", project.Name,
		"up", "-d", "--remove-orphans", "--quiet-pull",
	)
}

// Down shells out to `docker compose down` to stop and remove all containers
// belonging to the project.
func (dh *dockerHandlerImpl) Down(ctx context.Context, project *types.Project) error {
	return dh.run(ctx,
		"compose", "-f", composeFile(project), "-p", project.Name,
		"down", "--remove-orphans",
	)
}

// CreateVolume creates a Docker named volume backed by a bind mount at
// bindLocation. If the volume already exists the call is a no-op.
func (dh *dockerHandlerImpl) CreateVolume(ctx context.Context, name, bindLocation string) error {
	// Ensure the host directory exists.
	if err := os.MkdirAll(bindLocation, 0o755); err != nil {
		return fmt.Errorf("create bind directory %q: %w", bindLocation, err)
	}

	return dh.run(ctx,
		"volume", "create",
		"--driver", "local",
		"--label", "managed_by=keeper",
		"--opt", "type=none",
		"--opt", "device="+bindLocation,
		"--opt", "o=bind",
		name,
	)
}

// PullProject shells out to `docker compose pull` to pull the latest images
// for every service defined in the project.
func (dh *dockerHandlerImpl) PullProject(ctx context.Context, project *types.Project) error {
	return dh.run(ctx,
		"compose", "-f", composeFile(project), "-p", project.Name,
		"pull", "--quiet",
	)
}
