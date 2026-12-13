package docker

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"syscall"
	"testing"

	"github.com/tensorleap/helm-charts/pkg/local"
)

const podmanHost = "unix://" + PODMAN_ROOTFUL_SOCKET

// fakeEngine is what answers at one address: an engine, or a connection error.
type fakeEngine struct {
	engine   Engine
	rootless bool
	err      error
}

// stubEngines makes identify answer from engines, keyed by host ("" is Docker's
// own resolution); a host not in the map doesn't answer. It also isolates the
// process engine, the environment, the data dir and the OS.
func stubEngines(t *testing.T, engines map[string]fakeEngine) {
	t.Helper()
	prevIdentify, prevGoos, prevLookPath := identify, goos, lookPath
	lookPath = func(file string) (string, error) { return "", exec.ErrNotFound }
	identify = func(_ context.Context, host string) (identifiedEngine, error) {
		e, ok := engines[host]
		if !ok {
			return identifiedEngine{}, fmt.Errorf("dial %s: %w", host, syscall.ENOENT)
		}
		if e.err != nil {
			return identifiedEngine{}, e.err
		}
		daemonHost := host
		if daemonHost == "" {
			daemonHost = "unix:///var/run/docker.sock"
		}
		return identifiedEngine{engine: e.engine, host: daemonHost, rootless: e.rootless}, nil
	}
	goos = "linux"
	t.Setenv(DOCKER_HOST_ENV, "")
	t.Setenv(DOCKER_SOCK_ENV, "")
	t.Setenv(EXPERIMENTAL_PODMAN_ROOTLESS_ENV, "")
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	t.Setenv(local.DATA_DIR_ENV_NAME, t.TempDir())
	ResetEngine()
	t.Cleanup(func() {
		identify, goos, lookPath = prevIdentify, prevGoos, prevLookPath
		ResetEngine()
	})
}

func TestDetect(t *testing.T) {
	noPermission := fmt.Errorf("connect: %w", syscall.EACCES)
	cases := []struct {
		name         string
		engines      map[string]fakeEngine
		dockerHost   string
		requested    Engine
		rootless     bool     // a rootless Podman socket exists for this user
		commands     []string // commands on PATH
		podmanDocker bool     // the docker command is podman-docker's script
		goos         string
		want         Choice
		wantErr      error
	}{
		{name: "docker only", engines: map[string]fakeEngine{"": {engine: EngineDocker}},
			want: Choice{Engine: EngineDocker}},
		{name: "both installed: docker wins", engines: map[string]fakeEngine{"": {engine: EngineDocker}, podmanHost: {engine: EnginePodman}},
			want: Choice{Engine: EngineDocker}},
		{name: "rootful podman only", engines: map[string]fakeEngine{podmanHost: {engine: EnginePodman}},
			want: Choice{Engine: EnginePodman, Host: podmanHost}},
		{name: "both installed, podman requested", engines: map[string]fakeEngine{"": {engine: EngineDocker}, podmanHost: {engine: EnginePodman}},
			requested: EnginePodman, want: Choice{Engine: EnginePodman, Host: podmanHost}},
		{name: "podman-docker answers the docker socket", engines: map[string]fakeEngine{"": {engine: EnginePodman}},
			want: Choice{Engine: EnginePodman, Host: "unix:///var/run/docker.sock"}},
		{name: "docker requested but the docker socket is podman", engines: map[string]fakeEngine{"": {engine: EnginePodman}},
			requested: EngineDocker, wantErr: ErrDockerSocketIsPodman},
		{name: "docker requested, not running", engines: map[string]fakeEngine{podmanHost: {engine: EnginePodman}},
			requested: EngineDocker, wantErr: ErrDockerNotRunning},
		{name: "DOCKER_HOST is followed", dockerHost: "tcp://10.0.0.1:2375", engines: map[string]fakeEngine{"tcp://10.0.0.1:2375": {engine: EnginePodman}},
			want: Choice{Engine: EnginePodman, Host: "tcp://10.0.0.1:2375"}},
		{name: "DOCKER_HOST is another engine than requested", dockerHost: "tcp://10.0.0.1:2375", engines: map[string]fakeEngine{"tcp://10.0.0.1:2375": {engine: EngineDocker}},
			requested: EnginePodman, wantErr: ErrEngineNotRequestedType},
		{name: "nothing answers", engines: map[string]fakeEngine{}, wantErr: ErrNoEngine},
		{name: "podman installed, its socket off", engines: map[string]fakeEngine{}, commands: []string{"podman"}, wantErr: ErrPodmanNotRunning},
		{name: "docker and podman installed, neither answers", engines: map[string]fakeEngine{}, commands: []string{"podman", "docker"}, wantErr: ErrDockerNotRunning},
		{name: "docker installed but stopped, podman answers: docker is reported", engines: map[string]fakeEngine{podmanHost: {engine: EnginePodman}},
			commands: []string{"docker", "podman"}, wantErr: ErrDockerNotRunning},
		{name: "docker not usable by this user", engines: map[string]fakeEngine{"": {err: noPermission}}, wantErr: ErrDockerNoPermission},
		{name: "docker and podman both closed to this user: docker is reported", engines: map[string]fakeEngine{"": {err: noPermission}, podmanHost: {err: noPermission}},
			commands: []string{"docker", "podman"}, wantErr: ErrDockerNoPermission},
		{name: "podman-docker's docker command, podman's socket off", engines: map[string]fakeEngine{}, commands: []string{"docker", "podman"}, podmanDocker: true,
			wantErr: ErrPodmanNotRunning},
		{name: "rootless podman only", engines: map[string]fakeEngine{}, rootless: true, wantErr: ErrPodmanRootless},
		{name: "rootless podman through DOCKER_HOST", dockerHost: "unix:///run/user/1000/podman/podman.sock",
			engines: map[string]fakeEngine{"unix:///run/user/1000/podman/podman.sock": {engine: EnginePodman, rootless: true}}, wantErr: ErrPodmanRootless},
		{name: "podman on macOS", goos: "darwin", engines: map[string]fakeEngine{podmanHost: {engine: EnginePodman}}, wantErr: ErrPodmanPlatform},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			stubEngines(t, c.engines)
			t.Setenv(DOCKER_HOST_ENV, c.dockerHost)
			dockerScript := filepath.Join(t.TempDir(), "docker")
			if err := os.WriteFile(dockerScript, []byte("#!/bin/sh\nexec /usr/bin/podman \"$@\"\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			lookPath = func(file string) (string, error) {
				switch {
				case !slices.Contains(c.commands, file):
					return "", exec.ErrNotFound
				case file == "docker" && c.podmanDocker:
					return dockerScript, nil
				}
				return "/usr/bin/" + file, nil
			}
			if c.goos != "" {
				goos = c.goos
			}
			if c.rootless {
				socket := filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), "podman", "podman.sock")
				if err := os.MkdirAll(filepath.Dir(socket), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(socket, nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			got, err := Detect(context.Background(), c.requested)
			if c.wantErr != nil {
				if !errors.Is(err, c.wantErr) {
					t.Fatalf("Detect = %+v, %v; want error %v", got, err, c.wantErr)
				}
				return
			}
			if err != nil || got != c.want {
				t.Fatalf("Detect = %+v, %v; want %+v", got, err, c.want)
			}
		})
	}
}

func TestEnsureEngineUsesTheSavedEngine(t *testing.T) {
	both := map[string]fakeEngine{"": {engine: EngineDocker}, podmanHost: {engine: EnginePodman}}
	cases := []struct {
		name     string
		params   string // "" : no install
		engines  map[string]fakeEngine
		want     Choice
		wantErr  error
		wantHost string // DOCKER_HOST afterwards
	}{
		{name: "no install: detect", engines: both, want: Choice{Engine: EngineDocker}},
		{name: "install from before podman support is docker", params: "registryPort: 5699\n", engines: both,
			want: Choice{Engine: EngineDocker}},
		{name: "podman install stays on podman", params: "containerRuntime: podman\ncontainerHost: " + podmanHost + "\n", engines: both,
			want: Choice{Engine: EnginePodman, Host: podmanHost}, wantHost: podmanHost},
		{name: "saved podman, but docker answers there", params: "containerRuntime: podman\ncontainerHost: " + podmanHost + "\n",
			engines: map[string]fakeEngine{podmanHost: {engine: EngineDocker}}, wantErr: ErrEngineMismatch},
		{name: "saved docker, but podman-docker answers", params: "registryPort: 5699\n",
			engines: map[string]fakeEngine{"": {engine: EnginePodman}}, wantErr: ErrEngineMismatch},
		{name: "saved podman, socket down", params: "containerRuntime: podman\ncontainerHost: " + podmanHost + "\n",
			engines: map[string]fakeEngine{"": {engine: EngineDocker}}, wantErr: ErrPodmanNotRunning},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			stubEngines(t, c.engines)
			if c.params != "" {
				path := local.GetInstallationParamsPath()
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(c.params), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			err := EnsureEngine(context.Background())
			if c.wantErr != nil {
				if !errors.Is(err, c.wantErr) {
					t.Fatalf("EnsureEngine = %v, want %v", err, c.wantErr)
				}
				if again := EnsureEngine(context.Background()); !errors.Is(again, c.wantErr) {
					t.Fatalf("a second EnsureEngine = %v, want the first failure again", again)
				}
				return
			}
			got, ok := SelectedChoice()
			if err != nil || !ok || got != c.want {
				t.Fatalf("EnsureEngine = %v, chose %+v; want %+v", err, got, c.want)
			}
			if host := os.Getenv(DOCKER_HOST_ENV); host != c.wantHost {
				t.Errorf("DOCKER_HOST = %q, want %q", host, c.wantHost)
			}
			if c.wantHost != "" && os.Getenv(DOCKER_SOCK_ENV) != PODMAN_ROOTFUL_SOCKET {
				t.Errorf("DOCKER_SOCK = %q, want %q for k3d's tools container", os.Getenv(DOCKER_SOCK_ENV), PODMAN_ROOTFUL_SOCKET)
			}
		})
	}
}

// Docker Desktop may still be starting when the install checks it: a later engine call checks again.
func TestEngineNotReadyIsCheckedAgain(t *testing.T) {
	engines := map[string]fakeEngine{}
	stubEngines(t, engines)
	if err := EnsureEngine(context.Background()); !errors.Is(err, ErrNoEngine) {
		t.Fatalf("EnsureEngine = %v, want %v", err, ErrNoEngine)
	}
	engines[""] = fakeEngine{engine: EngineDocker}
	if err := EnsureEngine(context.Background()); err != nil {
		t.Fatalf("EnsureEngine after Docker started = %v", err)
	}

	ResetEngine()
	delete(engines, "")
	t.Setenv(DISABLE_DOCKER_CHECKS_ENV, "true")
	if err := EnsureEngine(context.Background()); err != nil {
		t.Fatalf("EnsureEngine with the checks off = %v, want Docker's own resolution", err)
	}
	if got, _ := SelectedChoice(); got != (Choice{Engine: EngineDocker}) {
		t.Errorf("chose %+v with the checks off, want Docker's own resolution", got)
	}
}

// leap-cli reads the installed version (on the saved Podman install) before it
// installs; moving to Docker must not see that Podman socket as the user's DOCKER_HOST.
func TestDockerChosenAfterPodmanUsesTheUsersDockerHost(t *testing.T) {
	stubEngines(t, map[string]fakeEngine{"": {engine: EngineDocker}, podmanHost: {engine: EnginePodman}})
	SelectEngine(Choice{Engine: EnginePodman, Host: podmanHost}, nil)
	if os.Getenv(DOCKER_HOST_ENV) != podmanHost {
		t.Fatalf("DOCKER_HOST = %q after choosing Podman", os.Getenv(DOCKER_HOST_ENV))
	}
	got, err := SelectDetected(context.Background(), EngineDocker)
	if err != nil || got != (Choice{Engine: EngineDocker}) {
		t.Fatalf("SelectDetected(docker) = %+v, %v", got, err)
	}
	if host, sock := os.Getenv(DOCKER_HOST_ENV), os.Getenv(DOCKER_SOCK_ENV); host != "" || sock != "" {
		t.Errorf("DOCKER_HOST = %q, DOCKER_SOCK = %q; want the user's (unset)", host, sock)
	}
}

func TestParseEngine(t *testing.T) {
	for in, want := range map[string]Engine{"": "", "docker": EngineDocker, " Podman ": EnginePodman} {
		if got, err := ParseEngine(in); err != nil || got != want {
			t.Errorf("ParseEngine(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := ParseEngine("containerd"); err == nil {
		t.Error("ParseEngine(containerd) succeeded, want an error")
	}
}
