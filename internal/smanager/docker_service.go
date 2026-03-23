// Package smanager provides implementation for managing docker compose services.
package smanager

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"reflect"
	"strings"
	"text/template"
	"time"

	"keeper/internal/mslice"

	"github.com/compose-spec/compose-go/v2/types"
)

const (
	ServiceDirName   = "services"
	NginxNetworkName = "keeper_nginx"
	NginxProjectName = "keeper_nginx"
)

type fileSystem interface {
	DirExists(path string) (bool, error)
	ListDirectoriesFlat(path string) ([]string, error)
	ListFiles(path string) ([]string, error)
	ReadFile(path string) ([]byte, error)
	WriteFile(path string, data []byte) error
	MkdirAll(path string) error
	CloneRepo(repoURL, destination string) error
	PullRepo(repoPath string) error
}

type dockerHandler interface {
	GetRunning(ctx context.Context) (map[string]struct{}, error)
	GetProject(composePath string) (*types.Project, error)
	Up(ctx context.Context, project *types.Project) error
	Down(ctx context.Context, project *types.Project) error
	CreateVolume(ctx context.Context, volumeName, bindLocation string) error
	PullProject(ctx context.Context, project *types.Project) error
	NetworkExists(ctx context.Context, networkName string) (bool, error)
	CreateNetwork(ctx context.Context, networkName string) error
	ConnectNetwork(ctx context.Context, networkName, containerName string) error
}

type DockerServiceManager struct {
	storagePath   string
	installPath   string
	repoURL       string
	clusterIP     string
	templatesPath string
	caCertPath    string
	caKeyPath     string
	managedApps   map[string]*types.Project
	runningApps   map[string]struct{}
	isStarted     bool

	// certGenerator allows tests to inject a fake cert generation function.
	certGenerator func(serviceName, caCertPath, caKeyPath, certOut, keyOut string) error

	fileSystem    fileSystem
	dockerHandler dockerHandler
}

func NewDockerServiceManager(
	storagePath string,
	installPath string,
	repoURL string,
	clusterIP string,
) (*DockerServiceManager, error) {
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
	if clusterIP == "" {
		return nil, fmt.Errorf("cluster IP cannot be empty")
	}
	return &DockerServiceManager{
		storagePath:   storagePath,
		installPath:   installPath,
		repoURL:       repoURL,
		clusterIP:     clusterIP,
		templatesPath: filepath.Join(installPath, "templates"),
		caCertPath:    filepath.Join(installPath, "certs", "ca.crt"),
		caKeyPath:     filepath.Join(installPath, "certs", "ca.key"),
		managedApps:   make(map[string]*types.Project),
		certGenerator: generateServiceCert,
		fileSystem:    &fileSystemImpl{},
		dockerHandler: dh,
	}, nil
}

func (sm *DockerServiceManager) Init(ctx context.Context) error {
	if err := sm.cloneRepoIfMissing(); err != nil {
		return fmt.Errorf("failed to initialize services repository: %w", err)
	}

	sm.startServiceChecker(ctx)

	return sm.Update(ctx)
}

func (sm *DockerServiceManager) startServiceChecker(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				running, err := sm.dockerHandler.GetRunning(ctx)
				if err != nil {
					slog.Error("Failed to get running containers", "error", err)
					continue
				}
				sm.runningApps = running
			}
		}
	}()
}

func (sm *DockerServiceManager) GetRunning() map[string]struct{} {
	return sm.runningApps
}

func (sm *DockerServiceManager) Start(ctx context.Context) error {
	if err := sm.ensureNginxNetwork(ctx); err != nil {
		return err
	}

	for name, prj := range sm.managedApps {
		if err := sm.upProject(ctx, prj); err != nil {
			return fmt.Errorf("failed to start project %s: %w", name, err)
		}
	}

	if err := sm.startNginx(ctx); err != nil {
		return fmt.Errorf("failed to start nginx: %w", err)
	}

	sm.isStarted = true
	return nil
}

func (sm *DockerServiceManager) Stop(ctx context.Context) error {
	if err := sm.stopNginx(ctx); err != nil {
		slog.Error("Failed to stop nginx", "error", err)
	}

	for name, prj := range sm.managedApps {
		if err := sm.downProject(ctx, prj); err != nil {
			return fmt.Errorf("failed to stop project %s: %w", name, err)
		}
	}
	sm.isStarted = false
	return nil
}

func (sm *DockerServiceManager) Update(ctx context.Context) error {
	// Pull the github repository
	if err := sm.fileSystem.PullRepo(filepath.Join(sm.installPath, ServiceDirName)); err != nil {
		return fmt.Errorf("failed to pull repository: %w", err)
	}

	// Read all directory services listed in the repository
	var apps []string
	if a, err := sm.fileSystem.ListDirectoriesFlat(filepath.Join(sm.installPath, ServiceDirName)); err != nil {
		return fmt.Errorf("failed to list service directories: %w", err)
	} else {
		apps = a
	}

	// Merge new and existing apps
	newApps := make(map[string]*types.Project)
	for _, app := range apps {

		if ctx.Err() != nil {
			return ctx.Err()
		}

		// Read project config(docker compose) from disk
		project, err := sm.dockerHandler.GetProject(filepath.Join(sm.installPath, ServiceDirName, app))
		if err != nil {
			slog.Error("Failed to read project configuration", "app", app, "error", err)
			continue
		}

		// TODO: check required port as well
		if web_service, ok := project.Services["web"]; !ok {
			slog.Warn("Project does not have a 'web' service, skipping project", "app", app)
			continue
		} else {
			// Attach the nginx network
			web_service.Networks[NginxNetworkName] = &types.ServiceNetworkConfig{
				Aliases: []string{app + "-web"},
			}
		}

		project.Networks[NginxNetworkName] = types.NetworkConfig{
			Name:     NginxNetworkName,
			External: true,
		}

		// Create all missing volumes defined in the compose file
		if err := sm.ensureVolumes(ctx, project); err != nil {
			slog.Error("Failed to initialize volumes for project", "app", app, "error", err)
		}

		// Pull all compose images so they are ready
		if err := sm.dockerHandler.PullProject(ctx, project); err != nil {
			slog.Error("Failed to pull project images", "app", app, "error", err)
		}

		newApps[app] = project
	}

	if sm.isStarted {
		// Stop apps that are no longer defined in the repository
		excludedApps := mslice.MapDiff(sm.managedApps, newApps)
		for name, prj := range excludedApps {
			err := sm.downProject(ctx, prj)
			if err != nil {
				slog.Error("Failed to stop project", "app", name, "error", err)
			}
		}

		// Compute new apps and apps with updated configuration
		newAndUpdatedApps := mslice.MapDiff(newApps, sm.managedApps)
		for inBoth, value := range mslice.MapIntersection(newApps, sm.managedApps) {
			if reflect.DeepEqual(value, sm.managedApps[inBoth]) {
				newAndUpdatedApps[inBoth] = sm.managedApps[inBoth]
			}
		}

		// Start new apps and apps with updated configuration
		for name, prj := range newAndUpdatedApps {
			if err := sm.upProject(ctx, prj); err != nil {
				slog.Error("Failed to start project", "app", name, "error", err)
			}
		}
	}
	sm.managedApps = newApps

	return nil
}

func (sm *DockerServiceManager) upProject(ctx context.Context, project *types.Project) error {
	if err := sm.dockerHandler.Up(ctx, project); err != nil {
		return fmt.Errorf("failed to up project %s: %w", project.Name, err)
	}
	return nil
}

func (sm *DockerServiceManager) downProject(ctx context.Context, project *types.Project) error {
	if err := sm.dockerHandler.Down(ctx, project); err != nil {
		return fmt.Errorf("failed to stop project %s: %w", project.Name, err)
	}
	return nil
}

func (sm *DockerServiceManager) cloneRepoIfMissing() error {
	if ok, err := sm.fileSystem.DirExists(filepath.Join(sm.installPath, ServiceDirName)); err != nil {
		return fmt.Errorf("failed to check directory: %w", err)
	} else if ok {
		if err := sm.fileSystem.PullRepo(filepath.Join(sm.installPath, ServiceDirName)); err != nil {
			return fmt.Errorf("failed to pull repository: %w", err)
		}
	} else {
		if err := sm.fileSystem.CloneRepo(sm.repoURL, filepath.Join(sm.installPath, ServiceDirName)); err != nil {
			return fmt.Errorf("failed to clone repository: %w", err)
		}
	}

	return nil
}

func (sm *DockerServiceManager) ensureVolumes(ctx context.Context, project *types.Project) error {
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

// startNginx creates the shared nginx Docker network, generates per-service
// TLS certificates, renders the nginx configuration files, attaches the nginx
// network to every managed service's 'web' container, and brings up the nginx
// reverse-proxy container.
func (sm *DockerServiceManager) startNginx(ctx context.Context) error {
	// 2. Prepare on-disk directories for nginx configuration and certs.
	nginxConfDir := filepath.Join(sm.storagePath, "nginx", "conf.d")
	nginxCertsDir := filepath.Join(sm.storagePath, "nginx", "certs")
	nginxConfPath := filepath.Join(sm.storagePath, "nginx", "nginx.conf")

	for _, dir := range []string{nginxConfDir, nginxCertsDir} {
		if err := sm.fileSystem.MkdirAll(dir); err != nil {
			return fmt.Errorf("create nginx dir %q: %w", dir, err)
		}
	}

	// 3. Write the main nginx.conf from the template (only if missing).
	if err := sm.writeNginxConf(nginxConfPath); err != nil {
		return err
	}

	// 4. For each managed application, generate cert + nginx site config, then
	//    connect the app's 'web' container to the nginx network.
	siteTmplPath := filepath.Join(sm.templatesPath, "nginx_site.tmpl")
	siteTmplBytes, err := sm.fileSystem.ReadFile(siteTmplPath)
	if err != nil {
		return fmt.Errorf("read nginx_site template: %w", err)
	}
	siteTmpl, err := template.New("nginx_site").Parse(string(siteTmplBytes))
	if err != nil {
		return fmt.Errorf("parse nginx_site template: %w", err)
	}

	for appName := range sm.managedApps {
		// Generate TLS certificate signed by the cluster CA (idempotent: skip
		// if the cert file already exists on disk).
		certPath := filepath.Join(nginxCertsDir, appName+".crt")
		keyPath := filepath.Join(nginxCertsDir, appName+".key")

		if _, readErr := sm.fileSystem.ReadFile(certPath); readErr != nil {
			if err := sm.certGenerator(appName, sm.caCertPath, sm.caKeyPath, certPath, keyPath); err != nil {
				return fmt.Errorf("generate cert for %q: %w", appName, err)
			}
			slog.Info("Generated TLS certificate for service", "service", appName)
		}

		// Render and write the nginx site config (only if missing).
		siteConfPath := filepath.Join(nginxConfDir, appName+".conf")
		if _, readErr := sm.fileSystem.ReadFile(siteConfPath); readErr != nil {
			var buf bytes.Buffer
			if err := siteTmpl.Execute(&buf, map[string]string{
				"server_name": appName,
				"upstream":    appName + "-web:8080",
			}); err != nil {
				return fmt.Errorf("render nginx site config for %q: %w", appName, err)
			}
			if err := sm.fileSystem.WriteFile(siteConfPath, buf.Bytes()); err != nil {
				return fmt.Errorf("write nginx site config for %q: %w", appName, err)
			}
			slog.Info("Created nginx site config for service", "service", appName)
		}

		// Connect the app's 'web' container to the nginx network so nginx can
		// reach it. The convention is that every project must have a service
		// named 'web' running on port 8080.
		webContainer := appName + "_web_1"
		if err := sm.dockerHandler.ConnectNetwork(ctx, NginxNetworkName, webContainer); err != nil {
			// Non-fatal: log the error but continue so other services are not
			// blocked.
			slog.Error("Failed to attach nginx network to service container",
				"service", appName, "container", webContainer, "error", err)
		}
	}

	// 5. Bring up the nginx container via the nginx.tmpl compose file.
	if err := sm.upNginxContainer(ctx, nginxConfPath, nginxConfDir, nginxCertsDir); err != nil {
		return err
	}

	slog.Info("Nginx started successfully")
	return nil
}

// stopNginx brings the nginx compose project down.
func (sm *DockerServiceManager) stopNginx(ctx context.Context) error {
	nginxProject, err := sm.buildNginxProject(
		filepath.Join(sm.storagePath, "nginx", "nginx.conf"),
		filepath.Join(sm.storagePath, "nginx", "conf.d"),
		filepath.Join(sm.storagePath, "nginx", "certs"),
	)
	if err != nil {
		return fmt.Errorf("build nginx compose project for teardown: %w", err)
	}
	return sm.dockerHandler.Down(ctx, nginxProject)
}

// ensureNginxNetwork creates the keeper nginx Docker network if it does not
// already exist.
func (sm *DockerServiceManager) ensureNginxNetwork(ctx context.Context) error {
	exists, err := sm.dockerHandler.NetworkExists(ctx, NginxNetworkName)
	if err != nil {
		return fmt.Errorf("check nginx network: %w", err)
	}
	if !exists {
		if err := sm.dockerHandler.CreateNetwork(ctx, NginxNetworkName); err != nil {
			return fmt.Errorf("create nginx network: %w", err)
		}
		slog.Info("Created nginx Docker network", "network", NginxNetworkName)
	}
	return nil
}

// writeNginxConf renders and writes the main nginx.conf if it is missing.
func (sm *DockerServiceManager) writeNginxConf(destPath string) error {
	if _, err := sm.fileSystem.ReadFile(destPath); err == nil {
		return nil // already exists
	}

	tmplPath := filepath.Join(sm.templatesPath, "nginx.conf.tmpl")
	tmplBytes, err := sm.fileSystem.ReadFile(tmplPath)
	if err != nil {
		return fmt.Errorf("read nginx.conf template: %w", err)
	}

	if err := sm.fileSystem.WriteFile(destPath, tmplBytes); err != nil {
		return fmt.Errorf("write nginx.conf: %w", err)
	}
	return nil
}

// upNginxContainer renders the nginx Docker Compose template and calls docker
// compose up for the nginx project.
func (sm *DockerServiceManager) upNginxContainer(ctx context.Context, confPath, confDPath, certsPath string) error {
	nginxProject, err := sm.buildNginxProject(confPath, confDPath, certsPath)
	if err != nil {
		return err
	}
	return sm.dockerHandler.Up(ctx, nginxProject)
}

// buildNginxProject renders nginx.tmpl and loads it as a compose Project.
func (sm *DockerServiceManager) buildNginxProject(confPath, confDPath, certsPath string) (*types.Project, error) {
	tmplPath := filepath.Join(sm.templatesPath, "nginx.tmpl")
	tmplBytes, err := sm.fileSystem.ReadFile(tmplPath)
	if err != nil {
		return nil, fmt.Errorf("read nginx compose template: %w", err)
	}

	tmpl, err := template.New("nginx").Parse(string(tmplBytes))
	if err != nil {
		return nil, fmt.Errorf("parse nginx compose template: %w", err)
	}

	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, map[string]string{
		"cluster_ip":   sm.clusterIP,
		"conf_path":    confPath,
		"conf_d_path":  confDPath,
		"certs_path":   certsPath,
		"network_name": NginxNetworkName,
	}); err != nil {
		return nil, fmt.Errorf("render nginx compose template: %w", err)
	}

	nginxComposeDir := filepath.Join(sm.storagePath, "nginx")
	renderedPath := filepath.Join(nginxComposeDir, "docker-compose.yml")
	if mkErr := sm.fileSystem.MkdirAll(nginxComposeDir); mkErr != nil {
		return nil, fmt.Errorf("create nginx compose dir: %w", mkErr)
	}
	if wErr := sm.fileSystem.WriteFile(renderedPath, buf.Bytes()); wErr != nil {
		return nil, fmt.Errorf("write nginx compose file: %w", wErr)
	}

	project, err := sm.dockerHandler.GetProject(nginxComposeDir)
	if err != nil {
		return nil, fmt.Errorf("load nginx compose project: %w", err)
	}
	return project, nil
}
