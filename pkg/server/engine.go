package server

import (
	"context"
	"errors"
	"fmt"

	"github.com/tensorleap/helm-charts/pkg/docker"
	"github.com/tensorleap/helm-charts/pkg/k3d"
	"github.com/tensorleap/helm-charts/pkg/local"
	"github.com/tensorleap/helm-charts/pkg/log"
)

// ErrEngineInUse is returned when --container-runtime names an engine other
// than the one the existing install still runs on.
var ErrEngineInUse = errors.New("tensorleap is installed on a different container engine")

// Engine lookups; tests replace them.
var (
	loadSavedEngine = docker.LoadSavedChoice
	useSavedEngine  = docker.UseSaved
	selectDetected  = docker.SelectDetected
	engineInstalled = docker.EngineInstalled
	engineHasNode   = func(ctx context.Context, choice docker.Choice) (bool, error) {
		return docker.HasContainer(ctx, choice, k3d.CONTAINER_NAME)
	}
	preparePodmanHost   = local.PreparePodmanHost
	activateSharedGroup = local.EnsureSharedGroup
)

// SelectContainerEngine picks the container engine for install and reinstall,
// and makes every later engine call in this process use it. The order is:
//  1. requested (--container-runtime), which may differ from the existing
//     install's engine only when no cluster is left on that engine, or that
//     engine was removed from the machine;
//  2. the engine the existing install was made with (Docker for installs made
//     before the choice was saved);
//  3. $DOCKER_HOST, then Docker, then rootful Podman, so Docker wins when both
//     are installed.
//
// It never quietly switches engines. Errors other than *docker.NotReadyError
// must stop the command; a NotReadyError may be shown as advice, and every
// later engine call checks the engine again.
func SelectContainerEngine(ctx context.Context, requested string) error {
	return withPodmanAccess(func() error { return selectContainerEngine(ctx, requested) })
}

func selectContainerEngine(ctx context.Context, requested string) error {
	requestedEngine, err := docker.ParseEngine(requested)
	if err != nil {
		return err
	}
	saved, found, err := loadSavedEngine()
	if err != nil {
		return err
	}
	if found && (requestedEngine == "" || requestedEngine == saved.Engine) {
		return useSavedEngine(ctx, saved)
	}
	if found {
		inUse, err := engineHasNode(ctx, saved)
		switch {
		case err != nil && engineInstalled(saved.Engine):
			// its cluster comes back with it: a second cluster on the same ports and data
			return fmt.Errorf("%w: could not reach %s to check whether it still runs there (%v); start %s and retry, or run `leap server uninstall` first to move it to %s",
				ErrEngineInUse, saved.Engine.DisplayName(), err, saved.Engine.DisplayName(), requestedEngine.DisplayName())
		case err != nil:
			log.Warnf("%s, which the existing install ran on, is no longer installed; installing on %s",
				saved.Engine.DisplayName(), requestedEngine.DisplayName())
		case inUse:
			return fmt.Errorf("%w: it runs on %s; run `leap server uninstall` first to move it to %s",
				ErrEngineInUse, saved.Engine.DisplayName(), requestedEngine.DisplayName())
		}
	}
	choice, err := selectDetected(ctx, requestedEngine)
	if err == nil {
		log.Infof("Using %s", choice.Engine.DisplayName())
	}
	return err
}

// PrepareEngineHost sets up the host for the chosen engine. Docker needs
// nothing; Podman needs root-owned files (see local.PreparePodmanHost). Podman
// was chosen only if this user reached its socket, so failing to update those
// files (no sudo, after a newer leap changed them) is a warning.
func PrepareEngineHost() {
	if !docker.IsPodman() {
		return
	}
	if err := preparePodmanHost(DefaultRegistryPort); err != nil {
		log.Warnf("Could not update this host's Podman setup (%v). Podman works, so this goes on; "+
			"an admin can apply the update with: %s", err, docker.PrepareCommand())
	}
}

// ReapplyNodeLimits sets the cluster's container limits again after it starts:
// the install's --cpu-limit, and no process limit. Docker keeps an updated
// limit across restarts; Podman 4 does not.
func ReapplyNodeLimits(ctx context.Context) error {
	if !docker.IsPodman() {
		return nil
	}
	if err := k3d.RemovePidsLimits(ctx); err != nil {
		log.Warnf("Could not lift Podman's process limit on the cluster (%v); large jobs may restart the cluster", err)
	}
	params, err := LoadInstallationParamsFromPrevious()
	if err != nil || params.CpuLimit == "" {
		return nil
	}
	return k3d.ApplyCpuLimit(ctx, params.CpuLimit)
}

// CheckContainerEngine makes this process use the existing install's engine
// (upgrade). Like SelectContainerEngine, a *docker.NotReadyError is advice.
func CheckContainerEngine(ctx context.Context) error {
	return withPodmanAccess(func() error {
		docker.ResetEngine()
		return docker.EnsureEngine(ctx)
	})
}

// withPodmanAccess runs choose, and when it fails only because Podman's socket
// is off (as Podman installs) or this user may not open it (a fresh host, no
// `leap server prepare`), starts the socket, gives the tensorleap group access,
// activates the group (re-running this command under sg when the user just
// joined it, as for the data dir), and runs choose again.
func withPodmanAccess(choose func() error) error {
	err := choose()
	switch {
	case errors.Is(err, docker.ErrPodmanNoPermission):
		log.Info("Giving the tensorleap group access to Podman (you may be asked to enter the root user password)")
	case errors.Is(err, docker.ErrPodmanNotRunning):
		log.Info("Starting Podman's socket (you may be asked to enter the root user password)")
	default:
		return err
	}
	if prepErr := preparePodmanHost(DefaultRegistryPort); prepErr != nil {
		log.Warnf("Could not prepare this host for Podman: %v", prepErr)
		return err
	}
	if groupErr := activateSharedGroup(); groupErr != nil {
		log.Warnf("%v", groupErr)
		return err
	}
	return choose()
}
