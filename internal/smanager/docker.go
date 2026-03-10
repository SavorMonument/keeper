package smanager

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/compose-spec/compose-go/v2/loader"
	"github.com/compose-spec/compose-go/v2/types"
)

type dockerHandlerImpl struct {
	dockerBin string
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
