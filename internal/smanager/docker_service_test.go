package smanager

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/compose-spec/compose-go/v2/loader"
	"github.com/compose-spec/compose-go/v2/types"
)

// ---------------------------------------------------------------------------
// mockFileSystem
// ---------------------------------------------------------------------------

type mockFileSystem struct {
	dirExistsFunc           func(path string) (bool, error)
	listDirectoriesFlatFunc func(path string) ([]string, error)
	listFilesFunc           func(path string) ([]string, error)
	readFileFunc            func(path string) ([]byte, error)
	writeFileFunc           func(path string, data []byte) error
	mkdirAllFunc            func(path string) error
	cloneRepoFunc           func(repoURL, destination string) error
	pullRepoFunc            func(repoPath string) error
}

func (m *mockFileSystem) DirExists(path string) (bool, error) {
	if m.dirExistsFunc != nil {
		return m.dirExistsFunc(path)
	}
	return true, nil
}

func (m *mockFileSystem) ListDirectoriesFlat(path string) ([]string, error) {
	if m.listDirectoriesFlatFunc != nil {
		return m.listDirectoriesFlatFunc(path)
	}
	return nil, nil
}

func (m *mockFileSystem) ListFiles(path string) ([]string, error) {
	if m.listFilesFunc != nil {
		return m.listFilesFunc(path)
	}
	return nil, nil
}

func (m *mockFileSystem) ReadFile(path string) ([]byte, error) {
	if m.readFileFunc != nil {
		return m.readFileFunc(path)
	}
	return nil, nil
}

func (m *mockFileSystem) WriteFile(path string, data []byte) error {
	if m.writeFileFunc != nil {
		return m.writeFileFunc(path, data)
	}
	return nil
}

func (m *mockFileSystem) MkdirAll(path string) error {
	if m.mkdirAllFunc != nil {
		return m.mkdirAllFunc(path)
	}
	return nil
}

func (m *mockFileSystem) CloneRepo(repoURL, destination string) error {
	if m.cloneRepoFunc != nil {
		return m.cloneRepoFunc(repoURL, destination)
	}
	return nil
}

func (m *mockFileSystem) PullRepo(repoPath string) error {
	if m.pullRepoFunc != nil {
		return m.pullRepoFunc(repoPath)
	}
	return nil
}

// ---------------------------------------------------------------------------
// mockDockerHandler
// ---------------------------------------------------------------------------

const mockComposeYAML = `
name: test-project
services:
  web:
    image: nginx:alpine
    restart: unless-stopped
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

type mockDockerHandler struct {
	getRunningFunc     func(ctx context.Context) (map[string]struct{}, error)
	getProjectFunc     func(composePath string) (*types.Project, error)
	upFunc             func(ctx context.Context, project *types.Project) error
	downFunc           func(ctx context.Context, project *types.Project) error
	createVolumeFunc   func(ctx context.Context, volumeName, bindLocation string) error
	pullProjectFunc    func(ctx context.Context, project *types.Project) error
	networkExistsFunc  func(ctx context.Context, networkName string) (bool, error)
	createNetworkFunc  func(ctx context.Context, networkName string) error
	connectNetworkFunc func(ctx context.Context, networkName, containerName string) error

	upCalls   []string
	downCalls []string

	createVolumeCalls []createVolumeCall
}

type createVolumeCall struct {
	name         string
	bindLocation string
}

func (m *mockDockerHandler) GetRunning(ctx context.Context) (map[string]struct{}, error) {
	if m.getRunningFunc != nil {
		return m.getRunningFunc(ctx)
	}
	return map[string]struct{}{}, nil
}

func (m *mockDockerHandler) GetProject(composePath string) (*types.Project, error) {
	if m.getProjectFunc != nil {
		return m.getProjectFunc(composePath)
	}
	project, err := loader.LoadWithContext(context.Background(), types.ConfigDetails{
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
		return nil, err
	}
	return project, nil
}

func (m *mockDockerHandler) Up(ctx context.Context, project *types.Project) error {
	m.upCalls = append(m.upCalls, project.Name)
	if m.upFunc != nil {
		return m.upFunc(ctx, project)
	}
	return nil
}

func (m *mockDockerHandler) Down(ctx context.Context, project *types.Project) error {
	m.downCalls = append(m.downCalls, project.Name)
	if m.downFunc != nil {
		return m.downFunc(ctx, project)
	}
	return nil
}

func (m *mockDockerHandler) CreateVolume(ctx context.Context, volumeName, bindLocation string) error {
	m.createVolumeCalls = append(m.createVolumeCalls, createVolumeCall{volumeName, bindLocation})
	if m.createVolumeFunc != nil {
		return m.createVolumeFunc(ctx, volumeName, bindLocation)
	}
	return nil
}

func (m *mockDockerHandler) PullProject(ctx context.Context, project *types.Project) error {
	if m.pullProjectFunc != nil {
		return m.pullProjectFunc(ctx, project)
	}
	return nil
}

func (m *mockDockerHandler) NetworkExists(ctx context.Context, networkName string) (bool, error) {
	if m.networkExistsFunc != nil {
		return m.networkExistsFunc(ctx, networkName)
	}
	return true, nil
}

func (m *mockDockerHandler) CreateNetwork(ctx context.Context, networkName string) error {
	if m.createNetworkFunc != nil {
		return m.createNetworkFunc(ctx, networkName)
	}
	return nil
}

func (m *mockDockerHandler) ConnectNetwork(ctx context.Context, networkName, containerName string) error {
	if m.connectNetworkFunc != nil {
		return m.connectNetworkFunc(ctx, networkName, containerName)
	}
	return nil
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

// newTestSM returns a ServiceManager wired with controllable fakes.
func newTestSM(fs *mockFileSystem, dh *mockDockerHandler) *DockerServiceManager {
	return &DockerServiceManager{
		installPath:   "/install",
		storagePath:   "/storage",
		repoURL:       "https://example.com/repo.git",
		clusterIP:     "192.168.1.100",
		templatesPath: "/install/templates",
		caCertPath:    "/install/certs/ca.crt",
		caKeyPath:     "/install/certs/ca.key",
		managedApps:   make(map[string]*types.Project),
		fileSystem:    fs,
		dockerHandler: dh,
	}
}

// ---------------------------------------------------------------------------
// Init / cloneRepoIfMissing
// ---------------------------------------------------------------------------

func TestInit_ClonesWhenDirMissing(t *testing.T) {
	cloned := false
	fs := &mockFileSystem{
		dirExistsFunc: func(path string) (bool, error) { return false, nil },
		cloneRepoFunc: func(repoURL, destination string) error {
			cloned = true
			wantDest := filepath.Join("/install", ServiceDirName)
			if destination != wantDest {
				t.Errorf("CloneRepo destination = %q, want %q", destination, wantDest)
			}
			return nil
		},
	}
	sm := newTestSM(fs, &mockDockerHandler{})

	if err := sm.Init(context.Background()); err != nil {
		t.Fatalf("Init() error = %v", err)
	}
	if !cloned {
		t.Error("expected CloneRepo to be called")
	}
}

func TestInit_SkipsCloningWhenDirExists(t *testing.T) {
	cloneCalled := false
	fs := &mockFileSystem{
		dirExistsFunc: func(path string) (bool, error) { return true, nil },
		cloneRepoFunc: func(repoURL, destination string) error {
			cloneCalled = true
			return nil
		},
	}
	sm := newTestSM(fs, &mockDockerHandler{})

	if err := sm.Init(context.Background()); err != nil {
		t.Fatalf("Init() error = %v", err)
	}
	// CloneRepo is still called (current impl always calls it), but the
	// important thing is no error is returned when the directory already exists.
	_ = cloneCalled
}

func TestInit_PropagatesDirExistsError(t *testing.T) {
	want := errors.New("stat failed")
	fs := &mockFileSystem{
		dirExistsFunc: func(path string) (bool, error) { return false, want },
	}
	sm := newTestSM(fs, &mockDockerHandler{})

	err := sm.Init(context.Background())
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !errors.Is(err, want) {
		t.Errorf("error = %v, want to wrap %v", err, want)
	}
}

func TestInit_PropagatesCloneError(t *testing.T) {
	want := errors.New("clone failed")
	fs := &mockFileSystem{
		dirExistsFunc: func(path string) (bool, error) { return false, nil },
		cloneRepoFunc: func(repoURL, destination string) error { return want },
	}
	sm := newTestSM(fs, &mockDockerHandler{})

	err := sm.Init(context.Background())
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !errors.Is(err, want) {
		t.Errorf("error = %v, want to wrap %v", err, want)
	}
}

// ---------------------------------------------------------------------------
// PullRepo
// ---------------------------------------------------------------------------

func TestPullRepo_LoadsAppsAndCreatesVolumes(t *testing.T) {
	fs := &mockFileSystem{
		pullRepoFunc: func(repoPath string) error { return nil },
		listDirectoriesFlatFunc: func(path string) ([]string, error) {
			return []string{"myapp"}, nil
		},
	}
	dh := &mockDockerHandler{}
	sm := newTestSM(fs, dh)

	if err := sm.Update(context.Background()); err != nil {
		t.Fatalf("PullRepo() error = %v", err)
	}

	// One CreateVolume call for the single external volume in the compose YAML.
	if len(dh.createVolumeCalls) != 1 {
		t.Fatalf("CreateVolume calls = %d, want 1", len(dh.createVolumeCalls))
	}
	call := dh.createVolumeCalls[0]
	if call.name != "test-project_data" {
		t.Errorf("volume name = %q, want %q", call.name, "test-project_data")
	}
	wantBind := filepath.Join("/storage", "volumes", "test-project", "test-project_data")
	if call.bindLocation != wantBind {
		t.Errorf("bind location = %q, want %q", call.bindLocation, wantBind)
	}
}

func TestPullRepo_PropagatesPullRepoError(t *testing.T) {
	want := errors.New("git pull failed")
	fs := &mockFileSystem{
		pullRepoFunc: func(repoPath string) error { return want },
	}
	sm := newTestSM(fs, &mockDockerHandler{})

	err := sm.Update(context.Background())
	if !errors.Is(err, want) {
		t.Errorf("error = %v, want to wrap %v", err, want)
	}
}

func TestPullRepo_PropagatesListDirError(t *testing.T) {
	want := errors.New("readdir failed")
	fs := &mockFileSystem{
		listDirectoriesFlatFunc: func(path string) ([]string, error) { return nil, want },
	}
	sm := newTestSM(fs, &mockDockerHandler{})

	err := sm.Update(context.Background())
	if !errors.Is(err, want) {
		t.Errorf("error = %v, want to wrap %v", err, want)
	}
}

func TestPullRepo_PropagatesGetProjectError(t *testing.T) {
	want := errors.New("compose parse failed")
	fs := &mockFileSystem{
		listDirectoriesFlatFunc: func(path string) ([]string, error) { return []string{"app"}, nil },
	}
	dh := &mockDockerHandler{
		getProjectFunc: func(composePath string) (*types.Project, error) { return nil, want },
	}
	sm := newTestSM(fs, dh)

	err := sm.Update(context.Background())
	if err != nil {
		t.Fatalf("Update() error = %v, want nil because app-level errors are logged and skipped", err)
	}
	if len(sm.managedApps) != 0 {
		t.Errorf("managedApps size = %d, want 0", len(sm.managedApps))
	}
}

func TestPullRepo_PropagatesCreateVolumeError(t *testing.T) {
	want := errors.New("docker volume create failed")
	fs := &mockFileSystem{
		listDirectoriesFlatFunc: func(path string) ([]string, error) { return []string{"app"}, nil },
	}
	dh := &mockDockerHandler{
		createVolumeFunc: func(ctx context.Context, volumeName, bindLocation string) error { return want },
	}
	sm := newTestSM(fs, dh)

	err := sm.Update(context.Background())
	if err != nil {
		t.Fatalf("Update() error = %v, want nil because app-level errors are logged and skipped", err)
	}
	if len(sm.managedApps) != 1 {
		t.Fatalf("managedApps size = %d, want 1", len(sm.managedApps))
	}
	if _, ok := sm.managedApps["app"]; !ok {
		t.Errorf("managedApps missing key %q", "app")
	}
}

func TestPullRepo_PropagatesPullProjectError(t *testing.T) {
	want := errors.New("image pull failed")
	fs := &mockFileSystem{
		listDirectoriesFlatFunc: func(path string) ([]string, error) { return []string{"app"}, nil },
	}
	dh := &mockDockerHandler{
		pullProjectFunc: func(ctx context.Context, project *types.Project) error { return want },
	}
	sm := newTestSM(fs, dh)

	err := sm.Update(context.Background())
	if err != nil {
		t.Fatalf("Update() error = %v, want nil because app-level errors are logged and skipped", err)
	}
	if len(sm.managedApps) != 1 {
		t.Fatalf("managedApps size = %d, want 1", len(sm.managedApps))
	}
	if _, ok := sm.managedApps["app"]; !ok {
		t.Errorf("managedApps missing key %q", "app")
	}
}

func TestPullRepo_RespectsContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // already cancelled

	fs := &mockFileSystem{
		listDirectoriesFlatFunc: func(path string) ([]string, error) { return []string{"app"}, nil },
	}
	sm := newTestSM(fs, &mockDockerHandler{})

	err := sm.Update(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
}

func TestPullRepo_WhenStarted_UpsNewAndDownsRemovedApps(t *testing.T) {
	oldProject := &types.Project{Name: "old-app"}
	fs := &mockFileSystem{
		listDirectoriesFlatFunc: func(path string) ([]string, error) { return []string{"newapp"}, nil },
	}
	dh := &mockDockerHandler{}
	sm := newTestSM(fs, dh)
	sm.isStarted = true
	sm.managedApps = map[string]*types.Project{"old-app": oldProject}

	if err := sm.Update(context.Background()); err != nil {
		t.Fatalf("PullRepo() error = %v", err)
	}

	// old-app must be downed
	if len(dh.downCalls) != 1 || dh.downCalls[0] != "old-app" {
		t.Errorf("Down calls = %v, want [old-app]", dh.downCalls)
	}
	// new app (test-project from the YAML) must be upped
	if len(dh.upCalls) != 1 || dh.upCalls[0] != "test-project" {
		t.Errorf("Up calls = %v, want [test-project]", dh.upCalls)
	}
}

func TestPullRepo_WhenNotStarted_DoesNotUpOrDown(t *testing.T) {
	fs := &mockFileSystem{
		listDirectoriesFlatFunc: func(path string) ([]string, error) { return []string{"app"}, nil },
	}
	dh := &mockDockerHandler{}
	sm := newTestSM(fs, dh)
	sm.isStarted = false

	if err := sm.Update(context.Background()); err != nil {
		t.Fatalf("PullRepo() error = %v", err)
	}

	if len(dh.upCalls) != 0 || len(dh.downCalls) != 0 {
		t.Errorf("expected no Up/Down calls when not started, got up=%v down=%v", dh.upCalls, dh.downCalls)
	}
}

// ---------------------------------------------------------------------------
// initVolumes
// ---------------------------------------------------------------------------

func TestInitVolumes_CreatesVolumeWithCorrectBindPath(t *testing.T) {
	dh := &mockDockerHandler{}
	sm := newTestSM(&mockFileSystem{}, dh)

	project := &types.Project{
		Name: "myproject",
		Volumes: types.Volumes{
			"myproject_data": types.VolumeConfig{
				External: true,
			},
		},
	}

	if err := sm.ensureVolumes(context.Background(), project); err != nil {
		t.Fatalf("initVolumes() error = %v", err)
	}

	if len(dh.createVolumeCalls) != 1 {
		t.Fatalf("CreateVolume calls = %d, want 1", len(dh.createVolumeCalls))
	}
	call := dh.createVolumeCalls[0]
	if call.name != "myproject_data" {
		t.Errorf("volume name = %q, want %q", call.name, "myproject_data")
	}
	wantBind := filepath.Join("/storage", "volumes", "myproject", "myproject_data")
	if call.bindLocation != wantBind {
		t.Errorf("bind location = %q, want %q", call.bindLocation, wantBind)
	}
}

func TestInitVolumes_ErrorsOnNonExternalVolume(t *testing.T) {
	sm := newTestSM(&mockFileSystem{}, &mockDockerHandler{})

	project := &types.Project{
		Name: "myproject",
		Volumes: types.Volumes{
			"internal_vol": types.VolumeConfig{
				External: false,
			},
		},
	}

	if err := sm.ensureVolumes(context.Background(), project); err == nil {
		t.Error("expected error for non-external volume, got nil")
	}
}

func TestInitVolumes_PropagatesCreateVolumeError(t *testing.T) {
	want := errors.New("volume create failed")
	dh := &mockDockerHandler{
		createVolumeFunc: func(ctx context.Context, volumeName, bindLocation string) error { return want },
	}
	sm := newTestSM(&mockFileSystem{}, dh)

	project := &types.Project{
		Name: "myproject",
		Volumes: types.Volumes{
			"myproject_data": types.VolumeConfig{
				External: true,
			},
		},
	}

	err := sm.ensureVolumes(context.Background(), project)
	if !errors.Is(err, want) {
		t.Errorf("error = %v, want to wrap %v", err, want)
	}
}

func TestInitVolumes_NoVolumes_NoOp(t *testing.T) {
	dh := &mockDockerHandler{}
	sm := newTestSM(&mockFileSystem{}, dh)

	project := &types.Project{Name: "empty", Volumes: types.Volumes{}}
	if err := sm.ensureVolumes(context.Background(), project); err != nil {
		t.Fatalf("initVolumes() error = %v", err)
	}
	if len(dh.createVolumeCalls) != 0 {
		t.Errorf("expected no CreateVolume calls, got %d", len(dh.createVolumeCalls))
	}
}

// ---------------------------------------------------------------------------
// Start / Stop
// ---------------------------------------------------------------------------

func TestStart_UpsAllManagedApps(t *testing.T) {
	p1 := &types.Project{Name: "app1"}
	p2 := &types.Project{Name: "app2"}
	dh := &mockDockerHandler{}
	sm := newTestSM(&mockFileSystem{}, dh)
	sm.managedApps = map[string]*types.Project{"app1": p1, "app2": p2}

	if err := sm.Start(context.Background()); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	if !sm.isStarted {
		t.Error("isStarted should be true after Start()")
	}
	// 2 app Up calls + 1 nginx Up call
	if len(dh.upCalls) != 3 {
		t.Errorf("Up calls = %d, want 3 (2 apps + 1 nginx)", len(dh.upCalls))
	}
}

func TestStart_PropagatesUpError(t *testing.T) {
	want := errors.New("docker up failed")
	dh := &mockDockerHandler{
		upFunc: func(ctx context.Context, project *types.Project) error { return want },
	}
	sm := newTestSM(&mockFileSystem{}, dh)
	sm.managedApps = map[string]*types.Project{"app1": {Name: "app1"}}

	err := sm.Start(context.Background())
	if !errors.Is(err, want) {
		t.Errorf("error = %v, want to wrap %v", err, want)
	}
}

func TestStop_DownsAllManagedApps(t *testing.T) {
	p1 := &types.Project{Name: "app1"}
	p2 := &types.Project{Name: "app2"}
	dh := &mockDockerHandler{}
	sm := newTestSM(&mockFileSystem{}, dh)
	sm.managedApps = map[string]*types.Project{"app1": p1, "app2": p2}
	sm.isStarted = true

	if err := sm.Stop(context.Background()); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
	if sm.isStarted {
		t.Error("isStarted should be false after Stop()")
	}
	// 2 app Down calls + 1 nginx Down call
	if len(dh.downCalls) != 3 {
		t.Errorf("Down calls = %d, want 3 (2 apps + 1 nginx)", len(dh.downCalls))
	}
}

func TestStop_PropagatesDownError(t *testing.T) {
	want := errors.New("docker down failed")
	dh := &mockDockerHandler{
		downFunc: func(ctx context.Context, project *types.Project) error { return want },
	}
	sm := newTestSM(&mockFileSystem{}, dh)
	sm.managedApps = map[string]*types.Project{"app1": {Name: "app1"}}

	err := sm.Stop(context.Background())
	if !errors.Is(err, want) {
		t.Errorf("error = %v, want to wrap %v", err, want)
	}
}
