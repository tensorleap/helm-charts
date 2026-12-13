package docker

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/tensorleap/helm-charts/pkg/log"
)

const (
	PREFLIGHT_PING_TIMEOUT = 10 * time.Second
	// DISABLE_DOCKER_CHECKS_ENV=true skips the engine checks, for a check that misreads a working engine.
	DISABLE_DOCKER_CHECKS_ENV = "DISABLE_DOCKER_CHECKS"
)

// NotReadyError is what the engine checks return when the container engine looks
// unusable. Its message is the whole line the user sees: what seems wrong, the
// next step, and where to read more. The raw error only goes to the verbose log.
type NotReadyError struct{ message string }

func (e *NotReadyError) Error() string { return e.message }

var (
	ErrNoEngine = &NotReadyError{"No container engine found. Install Docker (https://docs.docker.com/engine/install/) " +
		"or, on Linux, Podman 4+ (https://podman.io/docs/installation) and start it"}
	ErrDockerNotRunning   = &NotReadyError{dockerNotRunningMessage()}
	ErrDockerNoPermission = &NotReadyError{"Docker seems to be not usable by this user. Add yourself to the docker group (sudo usermod -aG docker $USER), then sign out and back in: https://docs.docker.com/engine/install/linux-postinstall/"}
	ErrPodmanNotRunning   = &NotReadyError{"Podman's socket seems to be not running. Start it: sudo systemctl enable --now podman.socket"}
	ErrPodmanNoPermission = &NotReadyError{"Podman's socket is not usable by this user. Run " + PrepareCommand() + " (it gives the tensorleap group access), then sign out and back in"}
)

// PrepareCommand is how an admin runs leap server prepare on this host. sudo's
// secure_path leaves out /usr/local/bin, where leap installs, on RHEL and
// others, so the command names leap's full path.
func PrepareCommand() string {
	if exe, err := os.Executable(); err == nil && filepath.Base(exe) == "leap" {
		return "sudo " + exe + " server prepare"
	}
	return "sudo $(command -v leap) server prepare"
}

func dockerNotRunningMessage() string {
	if runtime.GOOS == "linux" {
		return "Docker seems to be not running. Start it (sudo systemctl start docker): https://docs.docker.com/engine/daemon/start/"
	}
	return "Docker seems to be not running. Start Docker Desktop: https://docs.docker.com/desktop/"
}

// notReadyError turns an engine connection error into the line the user sees.
// engine is the engine that was expected ("" when none was).
func notReadyError(engine Engine, err error) error {
	log.VerboseLogger.Debugf("container engine preflight (%s): %v", engine, err)
	permission := errors.Is(err, fs.ErrPermission)
	switch {
	case engine == EnginePodman && permission:
		return ErrPodmanNoPermission
	case engine == EnginePodman:
		return ErrPodmanNotRunning
	case permission:
		return ErrDockerNoPermission
	case engine == EngineDocker:
		return ErrDockerNotRunning
	}
	return ErrNoEngine
}

// CheckReady tells whether this user can use the install's container engine:
// it answers, and the user may talk to it. DISABLE_DOCKER_CHECKS=true skips it,
// like the other engine checks.
func CheckReady(ctx context.Context) error {
	if os.Getenv(DISABLE_DOCKER_CHECKS_ENV) == "true" {
		return nil
	}
	return EnsureEngine(ctx)
}

// warn is log.Warn; tests replace it to see what the user is told
var warn = func(line string) { log.Warn(line) }

// WarnIfNotReady runs CheckReady and, when the engine looks unusable, prints its
// one line. It never stops the command: the later engine steps fail with the
// same message. It returns whether it warned.
func WarnIfNotReady(ctx context.Context) bool {
	err := CheckReady(ctx)
	if err == nil {
		return false
	}
	warn(err.Error())
	log.SendCloudReport("warning", "Container engine check: "+err.Error(), "Running", nil)
	return true
}
