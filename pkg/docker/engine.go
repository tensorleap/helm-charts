package docker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/filters"
	"github.com/docker/docker/client"
	"github.com/tensorleap/helm-charts/pkg/local"
	"github.com/tensorleap/helm-charts/pkg/log"
	"gopkg.in/yaml.v3"
)

// Engine is the container engine Tensorleap's cluster runs on. Both are driven
// through the Docker API: k3d only speaks it, and Podman serves a compatible one.
type Engine string

const (
	EngineDocker Engine = "docker"
	EnginePodman Engine = "podman"
)

const (
	DOCKER_HOST_ENV = "DOCKER_HOST"
	// DOCKER_SOCK_ENV is the socket k3d mounts into its tools container (image
	// import); it falls back to /var/run/docker.sock, which Podman may not have.
	DOCKER_SOCK_ENV = "DOCKER_SOCK"
	// PODMAN_ROOTFUL_SOCKET is where podman.socket listens when Podman runs as root.
	PODMAN_ROOTFUL_SOCKET = "/run/podman/podman.sock"
	// EXPERIMENTAL_PODMAN_ROOTLESS_ENV lets the M0 feasibility test run rootless
	// Podman, which is not supported yet.
	EXPERIMENTAL_PODMAN_ROOTLESS_ENV = "TL_EXPERIMENTAL_PODMAN_ROOTLESS"
)

// DisplayName is the engine's name for messages.
func (e Engine) DisplayName() string {
	if e == EnginePodman {
		return "Podman"
	}
	return "Docker"
}

// ParseEngine reads a --container-runtime value; "" means no preference.
func ParseEngine(value string) (Engine, error) {
	switch Engine(strings.ToLower(strings.TrimSpace(value))) {
	case "":
		return "", nil
	case EngineDocker:
		return EngineDocker, nil
	case EnginePodman:
		return EnginePodman, nil
	}
	return "", fmt.Errorf("unknown container runtime %q: use docker or podman", value)
}

// Choice is the engine an install runs on, saved in the install's params.yaml so
// every later command (upgrade, run, stop, uninstall, tools) uses the same one.
type Choice struct {
	Engine Engine `json:"containerRuntime,omitempty" yaml:"containerRuntime,omitempty"`
	// Host is the engine's API address. Empty means Docker's own resolution
	// ($DOCKER_HOST, then the current docker context), as before Podman support.
	Host string `json:"containerHost,omitempty" yaml:"containerHost,omitempty"`
}

var (
	ErrEngineMismatch         = errors.New("container engine does not match the install")
	ErrPodmanRootless         = errors.New("rootless Podman is not supported yet")
	ErrPodmanPlatform         = errors.New("podman is supported on Linux only")
	ErrDockerSocketIsPodman   = errors.New("the Docker socket is served by Podman")
	ErrEngineNotRequestedType = errors.New("DOCKER_HOST points to a different container engine")
)

// state is the engine this process uses. It is set by SelectDetected at the
// start of install and reinstall, or lazily by EnsureEngine from the saved choice.
var state struct {
	mu     sync.Mutex
	choice *Choice
	err    error
	// again makes the same choice once more after a *NotReadyError, so an
	// engine that starts while the command runs (Docker Desktop still starting)
	// is used by the next engine call. nil keeps err for good.
	again func(context.Context) (Choice, error)
}

// userEnv is DOCKER_HOST and DOCKER_SOCK as the user set them, kept from before
// use first changes them. Every new choice starts again from them, so a Docker
// choice made after a Podman one doesn't keep talking to Podman's socket.
var userEnv struct {
	mu               sync.Mutex
	saved            bool
	host, sock       string
	hostSet, sockSet bool
}

// restoreUserEnv puts DOCKER_HOST and DOCKER_SOCK back as the user set them.
func restoreUserEnv() {
	userEnv.mu.Lock()
	defer userEnv.mu.Unlock()
	if !userEnv.saved {
		userEnv.host, userEnv.hostSet = os.LookupEnv(DOCKER_HOST_ENV)
		userEnv.sock, userEnv.sockSet = os.LookupEnv(DOCKER_SOCK_ENV)
		userEnv.saved = true
		return
	}
	setOrUnsetEnv(DOCKER_HOST_ENV, userEnv.host, userEnv.hostSet)
	setOrUnsetEnv(DOCKER_SOCK_ENV, userEnv.sock, userEnv.sockSet)
}

// forgetUserEnv restores the user's values and forgets them, so the next choice reads them afresh.
func forgetUserEnv() {
	userEnv.mu.Lock()
	defer userEnv.mu.Unlock()
	if userEnv.saved {
		setOrUnsetEnv(DOCKER_HOST_ENV, userEnv.host, userEnv.hostSet)
		setOrUnsetEnv(DOCKER_SOCK_ENV, userEnv.sock, userEnv.sockSet)
	}
	userEnv.saved = false
}

func setOrUnsetEnv(name, value string, set bool) {
	if set {
		_ = os.Setenv(name, value)
		return
	}
	_ = os.Unsetenv(name)
}

// SelectedEngine returns the engine this process uses, if one was chosen.
func SelectedEngine() (Engine, bool) {
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.choice == nil {
		return "", false
	}
	return state.choice.Engine, true
}

// SelectedChoice returns the choice to save with the install, if one was made.
func SelectedChoice() (Choice, bool) {
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.choice == nil {
		return Choice{}, false
	}
	return *state.choice, true
}

// IsPodman reports whether this process runs against Podman.
func IsPodman() bool {
	engine, ok := SelectedEngine()
	return ok && engine == EnginePodman
}

// EnsureEngine makes this process use the install's engine: the saved choice
// when there is an install, Docker for installs made before the choice was
// saved, and otherwise the engine found on this machine. Once chosen, later
// calls keep it. An engine that isn't ready (*NotReadyError) is checked again on
// the next call; any other failure is returned again.
func EnsureEngine(ctx context.Context) error {
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.choice != nil {
		return nil
	}
	if state.err != nil && state.again == nil {
		return state.err
	}
	choose := state.again
	if choose == nil {
		saved, found, err := LoadSavedChoice()
		if err != nil {
			state.err = err
			return err
		}
		choose = func(ctx context.Context) (Choice, error) {
			if found {
				return verifySaved(ctx, saved)
			}
			return Detect(ctx, "")
		}
	}
	choice, err := choose(ctx)
	return settle(choice, err, choose)
}

// SelectDetected detects the engine for requested ("" for no preference) and
// makes this process use it (install, reinstall). After a *NotReadyError, the
// next engine call detects again for the same request.
func SelectDetected(ctx context.Context, requested Engine) (Choice, error) {
	choose := func(ctx context.Context) (Choice, error) { return Detect(ctx, requested) }
	choice, err := choose(ctx)
	state.mu.Lock()
	defer state.mu.Unlock()
	if err := settle(choice, err, choose); err != nil {
		return Choice{}, err
	}
	return *state.choice, nil
}

// SelectEngine sets the engine for this process explicitly. A failure is kept,
// so later engine calls report it rather than choose again.
func SelectEngine(choice Choice, err error) {
	state.mu.Lock()
	defer state.mu.Unlock()
	_ = settle(choice, err, nil)
}

// settle records how a choice came out. With DISABLE_DOCKER_CHECKS=true an
// engine that looks not ready is used anyway through Docker's own resolution,
// as before Podman support: the checks may misread a working engine. Callers
// hold state.mu.
func settle(choice Choice, err error, again func(context.Context) (Choice, error)) error {
	var notReady *NotReadyError
	switch {
	case err == nil:
	case errors.As(err, &notReady) && os.Getenv(DISABLE_DOCKER_CHECKS_ENV) == "true":
		log.VerboseLogger.Debugf("container engine checks are off; using Docker's own resolution despite: %v", err)
		choice = Choice{Engine: EngineDocker}
	case errors.As(err, &notReady):
		state.choice, state.err, state.again = nil, err, again
		return err
	default:
		state.choice, state.err, state.again = nil, err, nil
		return err
	}
	state.err, state.again = nil, nil
	use(choice)
	return nil
}

// ResetEngine forgets the process engine and gives the user's DOCKER_HOST and
// DOCKER_SOCK back, so the next engine call chooses again.
func ResetEngine() {
	state.mu.Lock()
	defer state.mu.Unlock()
	state.choice, state.err, state.again = nil, nil, nil
	forgetUserEnv()
}

// use points the Docker client and k3d at the choice. Callers hold state.mu.
func use(choice Choice) {
	restoreUserEnv()
	if choice.Host != "" {
		_ = os.Setenv(DOCKER_HOST_ENV, choice.Host)
		if path, ok := unixSocketPath(choice.Host); ok && os.Getenv(DOCKER_SOCK_ENV) == "" {
			_ = os.Setenv(DOCKER_SOCK_ENV, path)
		}
	}
	c := choice
	state.choice = &c
	log.VerboseLogger.Debugf("container engine: %s (host %q)", choice.Engine, choice.Host)
}

func unixSocketPath(host string) (string, bool) {
	if !strings.HasPrefix(host, "unix://") {
		return "", false
	}
	return strings.TrimPrefix(host, "unix://"), true
}

// LoadSavedChoice reads the engine from the install's params.yaml. found is
// false when there is no install. An install made before the choice was saved
// is Docker. A params.yaml this user can't read or parse counts as no install,
// with a warning: the install steps have always gone on without it, and
// detection still prefers Docker.
func LoadSavedChoice() (choice Choice, found bool, err error) {
	paramsPath := local.GetInstallationParamsPath()
	b, err := os.ReadFile(paramsPath)
	if errors.Is(err, fs.ErrNotExist) {
		return Choice{}, false, nil
	}
	if err != nil {
		log.Warnf("Could not read the install's container engine from %s (%v); detecting it", paramsPath, err)
		return Choice{}, false, nil
	}
	if err := yaml.Unmarshal(b, &choice); err != nil {
		log.Warnf("Could not parse the install's container engine in %s (%v); detecting it", paramsPath, err)
		return Choice{}, false, nil
	}
	if choice.Engine == "" {
		choice.Engine = EngineDocker
	}
	return choice, true, nil
}

// UseSaved makes this process use a saved choice, after checking the engine
// behind it is the one the install was made with.
func UseSaved(ctx context.Context, saved Choice) error {
	choose := func(ctx context.Context) (Choice, error) { return verifySaved(ctx, saved) }
	choice, err := choose(ctx)
	state.mu.Lock()
	defer state.mu.Unlock()
	return settle(choice, err, choose)
}

func verifySaved(ctx context.Context, saved Choice) (Choice, error) {
	// a Docker install follows the user's DOCKER_HOST, not one this process set
	restoreUserEnv()
	identified, err := identify(ctx, saved.Host)
	if err != nil {
		return Choice{}, notReadyError(saved.Engine, err)
	}
	if identified.engine != saved.Engine {
		return Choice{}, fmt.Errorf("%w: Tensorleap was installed with %s, but %s answers at %s; point DOCKER_HOST at %s (or unset it) and retry",
			ErrEngineMismatch, saved.Engine.DisplayName(), identified.engine.DisplayName(), describeHost(saved.Host), saved.Engine.DisplayName())
	}
	return saved, nil
}

// Detect finds the engine to install on. requested is the --container-runtime
// value ("" for none). Order: $DOCKER_HOST, then Docker's own resolution, then
// rootful Podman's socket. When both Docker and Podman answer, Docker wins, so
// machines that ran Docker keep it.
func Detect(ctx context.Context, requested Engine) (Choice, error) {
	// a choice this process made earlier is not the user's DOCKER_HOST
	restoreUserEnv()
	if host := os.Getenv(DOCKER_HOST_ENV); host != "" {
		identified, err := identify(ctx, host)
		if err != nil {
			return Choice{}, notReadyError(requested, err)
		}
		if requested != "" && identified.engine != requested {
			return Choice{}, fmt.Errorf("%w: DOCKER_HOST=%s is %s, but --container-runtime %s was given; unset DOCKER_HOST or change the flag",
				ErrEngineNotRequestedType, host, identified.engine.DisplayName(), requested)
		}
		return identified.choice(host)
	}

	var dockerErr error
	if requested == "" || requested == EngineDocker {
		identified, err := identify(ctx, "")
		if err == nil {
			if requested == EngineDocker && identified.engine == EnginePodman {
				return Choice{}, fmt.Errorf("%w (podman-docker?); install Docker, or use --container-runtime podman", ErrDockerSocketIsPodman)
			}
			return identified.choice("")
		}
		if requested == EngineDocker {
			return Choice{}, notReadyError(EngineDocker, err)
		}
		// Docker wins when both are installed, also when it doesn't answer: say
		// why, rather than move this machine to Podman
		if dockerInstalled() {
			return Choice{}, dockerNotReady(err)
		}
		dockerErr = err
	}

	podmanHost := "unix://" + PODMAN_ROOTFUL_SOCKET
	identified, err := identify(ctx, podmanHost)
	if err == nil {
		return identified.choice(podmanHost)
	}
	if rootless := rootlessPodmanSocket(); rootless != "" && os.Getenv(EXPERIMENTAL_PODMAN_ROOTLESS_ENV) != "true" {
		return Choice{}, fmt.Errorf("%w: found rootless Podman's socket at %s; run Podman as root (sudo systemctl enable --now podman.socket)", ErrPodmanRootless, rootless)
	}
	if requested == EnginePodman || errors.Is(err, fs.ErrPermission) {
		return Choice{}, notReadyError(EnginePodman, err)
	}
	log.VerboseLogger.Debugf("container engine detection: docker: %v; podman: %v", dockerErr, err)
	if errors.Is(dockerErr, fs.ErrPermission) {
		return Choice{}, notReadyError(EngineDocker, dockerErr)
	}
	// Podman installed with its socket off (the default) is not "no engine"
	if podmanInstalled() {
		return Choice{}, ErrPodmanNotRunning
	}
	return Choice{}, ErrNoEngine
}

var lookPath = exec.LookPath

// EngineInstalled tells whether engine's program is on this machine. Podman's
// docker program (the podman-docker package) doesn't count as Docker.
func EngineInstalled(engine Engine) bool {
	if engine == EnginePodman {
		_, err := lookPath("podman")
		return err == nil
	}
	return dockerInstalled()
}

func dockerInstalled() bool {
	path, err := lookPath("docker")
	return err == nil && !isPodmanDockerScript(path)
}

func podmanInstalled() bool {
	return goos == "linux" && EngineInstalled(EnginePodman)
}

// isPodmanDockerScript tells whether the docker program at path is the script
// podman-docker installs, which runs podman. Docker's own is a binary.
func isPodmanDockerScript(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	head := make([]byte, 512)
	n, _ := io.ReadFull(f, head)
	return bytes.HasPrefix(head[:n], []byte("#!")) && bytes.Contains(head[:n], []byte("podman"))
}

// dockerNotReady says why an installed Docker doesn't answer, and points to
// Podman when this machine has it too.
func dockerNotReady(err error) error {
	notReady := notReadyError(EngineDocker, err)
	if podmanInstalled() {
		return fmt.Errorf("%w (Podman is installed too: to install on it, pass --container-runtime podman)", notReady)
	}
	return notReady
}

type identifiedEngine struct {
	engine   Engine
	host     string // the address the client used
	rootless bool
}

// choice turns what answered at host into the choice to save. Docker reached
// through its own resolution keeps an empty host, so it goes on following
// $DOCKER_HOST and docker contexts as before; Podman is pinned to its socket.
func (id identifiedEngine) choice(host string) (Choice, error) {
	if id.engine == EnginePodman {
		if goos != "linux" {
			return Choice{}, fmt.Errorf("%w; on macOS use Docker Desktop", ErrPodmanPlatform)
		}
		if id.rootless && os.Getenv(EXPERIMENTAL_PODMAN_ROOTLESS_ENV) != "true" {
			return Choice{}, fmt.Errorf("%w; run Podman as root (sudo systemctl enable --now podman.socket)", ErrPodmanRootless)
		}
		if host == "" {
			host = id.host
		}
		return Choice{Engine: EnginePodman, Host: host}, nil
	}
	return Choice{Engine: EngineDocker, Host: host}, nil
}

// goos is runtime.GOOS; tests replace it.
var goos = runtime.GOOS

// identify asks the engine at host ("" for Docker's own resolution) what it is.
var identify = func(ctx context.Context, host string) (identifiedEngine, error) {
	cli, err := newClientFor(host)
	if err != nil {
		return identifiedEngine{}, err
	}
	defer func() { _ = cli.Close() }()
	ctx, cancel := context.WithTimeout(ctx, PREFLIGHT_PING_TIMEOUT)
	defer cancel()
	version, err := cli.ServerVersion(ctx)
	if err != nil {
		return identifiedEngine{}, err
	}
	id := identifiedEngine{engine: EngineDocker, host: cli.DaemonHost()}
	for _, component := range version.Components {
		if strings.Contains(strings.ToLower(component.Name), "podman") {
			id.engine = EnginePodman
		}
	}
	if id.engine == EnginePodman {
		info, err := cli.Info(ctx)
		if err != nil {
			return identifiedEngine{}, fmt.Errorf("reading Podman info at %s: %w", id.host, err)
		}
		for _, option := range info.SecurityOptions {
			if strings.Contains(option, "rootless") {
				id.rootless = true
			}
		}
	}
	return id, nil
}

// rootlessPodmanSocket returns the current user's rootless Podman socket, if any.
func rootlessPodmanSocket() string {
	runtimeDir := os.Getenv("XDG_RUNTIME_DIR")
	if runtimeDir == "" {
		runtimeDir = fmt.Sprintf("/run/user/%d", os.Getuid())
	}
	socket := filepath.Join(runtimeDir, "podman", "podman.sock")
	if _, err := os.Stat(socket); err == nil {
		return socket
	}
	return ""
}

func describeHost(host string) string {
	if host == "" {
		if env := os.Getenv(DOCKER_HOST_ENV); env != "" {
			return env
		}
		return "the default Docker socket"
	}
	return host
}

// HasContainer reports whether a container named name exists on the engine
// behind choice, without making choice the process engine.
func HasContainer(ctx context.Context, choice Choice, name string) (bool, error) {
	cli, err := newClientFor(choice.Host)
	if err != nil {
		return false, err
	}
	defer func() { _ = cli.Close() }()
	ids, err := listContainerIDs(ctx, cli, name)
	if err != nil {
		return false, err
	}
	return len(ids) > 0, nil
}

func listContainerIDs(ctx context.Context, cli Client, name string) ([]string, error) {
	containers, err := cli.ContainerList(ctx, container.ListOptions{
		All:     true,
		Filters: filters.NewArgs(filters.Arg("name", name)),
	})
	if err != nil {
		return nil, fmt.Errorf("listing containers named %s: %w", name, err)
	}
	ids := make([]string, 0, len(containers))
	for _, c := range containers {
		ids = append(ids, c.ID)
	}
	return ids, nil
}

// newClientFor builds a client for host. When host is "" or $DOCKER_HOST, it
// connects the way docker does, so DOCKER_TLS_VERIFY and DOCKER_CERT_PATH
// apply. It does not select an engine.
func newClientFor(host string) (Client, error) {
	if host == "" || host == os.Getenv(DOCKER_HOST_ENV) {
		return newDefaultClient()
	}
	cli, err := client.NewClientWithOpts(client.WithHost(host), client.WithAPIVersionNegotiation())
	if err != nil {
		return nil, fmt.Errorf("creating a client for %s: %w", host, err)
	}
	return cli, nil
}
