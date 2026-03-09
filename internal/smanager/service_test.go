package smanager

import (
	"context"
	"fmt"
	"log"
	"testing"

	"github.com/compose-spec/compose-go/loader"
	"github.com/compose-spec/compose-go/types"
	"github.com/docker/docker/api/types/volume"
	"github.com/docker/docker/client"
)

// ---------------------------------------------------------------------------
// mockDockerHandler
// ---------------------------------------------------------------------------

const mockComposeYAML = `
name: test-project
services:
  app1:
    image: nginx:alpine
    restart: unless-stopped
    # No host ports exposed — all traffic comes through the ingress
    volumes:
      - test-project_data:/usr/share/nginx/html:ro
    networks:
      - keeper_net

volumes:
  test-project_data:
    external: true

networks:
  keeper_net:
    external: true

`

type mockDockerHandler struct{}

func (m *mockDockerHandler) GetProject(composePath string) (types.Project, error) {
	project, err := loader.Load(types.ConfigDetails{
		WorkingDir: composePath,
		ConfigFiles: []types.ConfigFile{
			{
				Filename: "docker-compose.yml",
				Content:  []byte(mockComposeYAML),
			},
		},
		Environment: map[string]string{},
	})
	if err != nil {
		return types.Project{}, err
	}
	return *project, nil
}

func (m *mockDockerHandler) Up(composePath string) error {
	return nil
}

func (m *mockDockerHandler) Down(composePath string) error {
	return nil
}

func (m *mockDockerHandler) ListRunningServices(composePath string) ([]string, error) {
	return nil, nil
}

// ---------------------------------------------------------------------------
// Tests
// ---------------------------------------------------------------------------

func TestInitVolumes(t *testing.T) {
	// project, err := (&mockDockerHandler{}).GetProject(t.TempDir())
	// if err != nil {
	// 	t.Fatalf("GetProject: %v", err)
	// }

	// fmt.Printf("Loaded project: %#v\n", project)
	// fmt.Printf("Loaded project: %#v\n", project.Name)
	// fmt.Printf("Loaded project: %#v\n", project.Volumes["test-project_data"])
	// fmt.Printf("Loaded project: %#v\n", project.VolumeNames())

	ListVolumes()
	// sm := &ServiceManager{}
	// sm.initVolumes(&project)
	t.Fatalf("Test completed - check logs for volume initialization details")
}

func ListVolumes() {
	ctx := context.Background()

	// 1. Initialize the client (reads DOCKER_HOST env by default)
	cli, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		fmt.Printf("Unable to create docker client: %s", err)
	}

	// 2. Inspect a specific volume by name
	volumeName := "airpeople_db_data"
	vol, err := cli.VolumeInspect(ctx, volumeName)
	if err != nil {
		// Handle 404 if volume doesn't exist
		log.Fatalf("Error inspecting volume: %s", err)
	}

	// 3. Access the configuration
	fmt.Printf("Volume Name:  %s\n", vol.Name)
	fmt.Printf("Driver:       %s\n", vol.Driver)
	fmt.Printf("Mountpoint:   %s\n", vol.Mountpoint) // Path on host filesystem
	fmt.Printf("Created At:   %s\n", vol.CreatedAt)

	// Check labels to identify which Compose project it belongs to
	if project, ok := vol.Labels["com.docker.compose.project"]; ok {
		fmt.Printf("Compose Project: %s\n", project)
	}

	// 4. List all volumes if you want to find duplicates/orphans
	volumes, err := cli.VolumeList(ctx, volume.ListOptions{})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("\nTotal volumes on host: %d\n", len(volumes.Volumes))
}
