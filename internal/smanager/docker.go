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

func composeFile(project *types.Project) string {
	return filepath.Join(project.WorkingDir, "docker-compose.yml")
}

// writeTempComposeFile serializes from in-memory to a temporary disk file
func writeTempComposeFile(project *types.Project) (string, error) {
	data, err := project.MarshalYAML()
	if err != nil {
		return "", fmt.Errorf("marshal project %q to yaml: %w", project.Name, err)
	}
	f, err := os.CreateTemp("", "keeper-compose-*.yml")
	if err != nil {
		return "", fmt.Errorf("create temp compose file: %w", err)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(f.Name())
		return "", fmt.Errorf("write temp compose file: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(f.Name())
		return "", fmt.Errorf("close temp compose file: %w", err)
	}
	return f.Name(), nil
}

func (dh *dockerHandlerImpl) run(ctx context.Context, args ...string) error {
	cmd := exec.CommandContext(ctx, dh.dockerBin, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %w\n%s", strings.Join(append([]string{"docker"}, args...), " "), err, out)
	}
	return nil
}

// GetProject loads a compose project from the given directory. Expects a: 'docker-compose.yml'
func (dh *dockerHandlerImpl) GetProject(composePath string) (*types.Project, error) {
	config := types.ConfigDetails{
		WorkingDir: composePath,
		ConfigFiles: []types.ConfigFile{
			{Filename: filepath.Join(composePath, "docker-compose.yml")},
		},
	}
	return loader.LoadWithContext(context.Background(), config)
}

// Up calls 'docker compose up'
func (dh *dockerHandlerImpl) Up(ctx context.Context, project *types.Project) error {
	tmpFile, err := writeTempComposeFile(project)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmpFile) }()

	return dh.run(ctx,
		"compose", "-f", tmpFile, "-p", project.Name,
		"up", "-d", "--remove-orphans", "--quiet-pull",
	)
}

// Down calls `docker compose down`
func (dh *dockerHandlerImpl) Down(ctx context.Context, project *types.Project) error {
	tmpFile, err := writeTempComposeFile(project)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmpFile) }()

	return dh.run(ctx,
		"compose", "-f", tmpFile, "-p", project.Name,
		"down", "--remove-orphans",
	)
}

// CreateVolume creates a Docker named volume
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

// PullProject calls `docker compose pull`
func (dh *dockerHandlerImpl) PullProject(ctx context.Context, project *types.Project) error {
	return dh.run(ctx,
		"compose", "-f", composeFile(project), "-p", project.Name,
		"pull", "--quiet",
	)
}

// NetworkExists reports whether a Docker network with the given name exists.
func (dh *dockerHandlerImpl) NetworkExists(ctx context.Context, networkName string) (bool, error) {
	cmd := exec.CommandContext(ctx, dh.dockerBin,
		"network", "inspect", networkName, "--format", "{{.Name}}",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		// docker network inspect exits non-zero when the network is not found.
		return false, nil
	}
	return strings.TrimSpace(string(out)) == networkName, nil
}

// CreateNetwork creates a Docker bridge network with the given name.
func (dh *dockerHandlerImpl) CreateNetwork(ctx context.Context, networkName string) error {
	return dh.run(ctx, "network", "create", "--driver", "bridge", networkName)
}

// ConnectNetwork attaches a running container to a network.
func (dh *dockerHandlerImpl) ConnectNetwork(ctx context.Context, networkName, containerName string) error {
	return dh.run(ctx, "network", "connect", networkName, containerName)
}
