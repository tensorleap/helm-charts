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
	detectEngine    = docker.Detect
	selectEngine    = docker.SelectEngine
	engineHasNode   = func(ctx context.Context, choice docker.Choice) (bool, error) {
		return docker.HasContainer(ctx, choice, k3d.CONTAINER_NAME)
	}
	preparePodmanHost   = local.PreparePodmanHost
	activateSharedGroup = local.EnsureSharedGroup
)

// SelectContainerEngine picks the container engine for install and reinstall,
// and makes every later engine call in this process use it. The order is:
//  1. requested (--container-runtime), which may differ from the existing
//     install's engine only when no cluster is left on that engine;
//  2. the engine the existing install was made with (Docker for installs made
//     before the choice was saved);
//  3. $DOCKER_HOST, then Docker, then rootful Podman, so Docker wins when both
//     are installed.
//
// It never quietly switches engines. Errors other than *docker.NotReadyError
// must stop the command; a NotReadyError may be shown as advice, and every
// later engine call returns it again.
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
		case err != nil:
			log.Warnf("Could not reach %s, which the existing install runs on (%v); installing on %s",
				saved.Engine.DisplayName(), err, requestedEngine.DisplayName())
		case inUse:
			return fmt.Errorf("%w: it runs on %s; run `leap server uninstall` first to move it to %s",
				ErrEngineInUse, saved.Engine.DisplayName(), requestedEngine.DisplayName())
		}
	}
	choice, err := detectEngine(ctx, requestedEngine)
	selectEngine(choice, err)
	if err == nil {
		log.Infof("Using %s", choice.Engine.DisplayName())
	}
	return err
}

// PrepareEngineHost sets up the host for the chosen engine. Docker needs
// nothing; Podman needs root-owned files (see local.PreparePodmanHost).
func PrepareEngineHost() error {
	if !docker.IsPodman() {
		return nil
	}
	if err := preparePodmanHost(DefaultRegistryPort); err != nil {
		return fmt.Errorf("preparing this host for Podman (or run `sudo leap server prepare`): %w", err)
	}
	return nil
}

// ReapplyCPULimit limits the cluster to the install's --cpu-limit again after
// it starts. Docker keeps an updated limit across restarts; Podman 4 does not.
func ReapplyCPULimit(ctx context.Context) error {
	if !docker.IsPodman() {
		return nil
	}
	params, err := LoadInstallationParamsFromPrevious()
	if err != nil || params.CpuLimit == "" {
		return nil
	}
	return k3d.ApplyCpuLimit(ctx, params.CpuLimit)
}

// KeepPodmanCPULimitAtBoot makes the restart-at-boot service apply the
// install's CPU limit after it starts the cluster (Podman only).
func KeepPodmanCPULimitAtBoot(params *InstallationParams) {
	if !docker.IsPodman() {
		return
	}
	if err := local.SetPodmanBootCPULimit(k3d.EffectiveCpuLimit(params.CpuLimit), k3d.CONTAINER_NAME); err != nil {
		log.Warnf("The CPU limit may not be applied after a reboot: %v", err)
	}
}

// CheckContainerEngine makes this process use the existing install's engine
// (upgrade). Like SelectContainerEngine, a *docker.NotReadyError is advice.
func CheckContainerEngine(ctx context.Context) error {
	return withPodmanAccess(func() error {
		docker.ResetEngine()
		return docker.EnsureEngine(ctx)
	})
}

// withPodmanAccess runs choose, and when it fails only because this user may
// not open Podman's socket (a fresh host, no `leap server prepare`), gives the
// tensorleap group the socket, activates the group (re-running this command
// under sg when the user just joined it, as for the data dir), and runs choose
// again.
func withPodmanAccess(choose func() error) error {
	err := choose()
	if !errors.Is(err, docker.ErrPodmanNoPermission) {
		return err
	}
	log.Info("Giving the tensorleap group access to Podman (you may be asked to enter the root user password)")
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
