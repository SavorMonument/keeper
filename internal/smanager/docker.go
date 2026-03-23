package smanager

import (
	"context"
	"encoding/json"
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

// GetRunning returns unique Docker Compose project names that currently have
// at least one running container.
func (dh *dockerHandlerImpl) GetRunning(ctx context.Context) (map[string]struct{}, error) {
	cmd := exec.CommandContext(ctx, dh.dockerBin,
		"compose",
		"ls",
		"--format",
		"json",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("docker ps for running compose projects: %w\n%s", err, out)
	}

	data := []struct {
		Name   string `json:"Name"`
		Status string `json:"Status"`
	}{}

	if err := json.Unmarshal(out, &data); err != nil {
		return nil, fmt.Errorf("parse docker compose ls output: %w", err)
	}

	running := make(map[string]struct{})
	for _, item := range data {
		if strings.HasPrefix(item.Status, "running") {
			running[item.Name] = struct{}{}
		}
	}

	return running, nil
}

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

func (dh *dockerHandlerImpl) Down(ctx context.Context, project *types.Project) error {
	return dh.run(ctx,
		"compose", "-p", project.Name,
		"down", "--remove-orphans",
	)
}

func (dh *dockerHandlerImpl) CreateVolume(ctx context.Context, name, bindLocation string) error {
	// Ensure the host directory exists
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

func (dh *dockerHandlerImpl) PullProject(ctx context.Context, project *types.Project) error {
	tmpFile, err := writeTempComposeFile(project)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmpFile) }()

	return dh.run(ctx,
		"compose", "-f", tmpFile, "-p", project.Name,
		"pull", "--quiet",
	)
}

func (dh *dockerHandlerImpl) NetworkExists(ctx context.Context, networkName string) (bool, error) {
	cmd := exec.CommandContext(ctx, dh.dockerBin,
		"network", "inspect", networkName, "--format", "{{.Name}}",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return false, nil
	}
	return strings.TrimSpace(string(out)) == networkName, nil
}

// CreateNetwork creates a Docker bridge network with the given name.
func (dh *dockerHandlerImpl) CreateNetwork(ctx context.Context, networkName string) error {
	return dh.run(ctx, "network", "create", "--driver", "bridge", networkName)
}

func (dh *dockerHandlerImpl) ConnectNetwork(ctx context.Context, networkName, containerName string) error {
	return dh.run(ctx, "network", "connect", networkName, containerName)
}
