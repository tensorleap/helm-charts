package server

import (
	"context"

	"github.com/tensorleap/helm-charts/pkg/docker"
	"github.com/tensorleap/helm-charts/pkg/helm/chart"
	"github.com/tensorleap/helm-charts/pkg/log"
	"github.com/tensorleap/helm-charts/pkg/server/manifest"
)

// uninstallForReinstall is Uninstall; tests replace it.
var uninstallForReinstall = Uninstall

func Reinstall(ctx context.Context, mnf *manifest.InstallationManifest, isAirgap bool, installationParams *InstallationParams, infraChart, serverChart *chart.Chart) (*InstallationResult, error) {
	// upgrade reaches here with the saved GPUs and no GPU check yet: a check
	// that stops the command must stop it while the cluster is still there.
	// An engine that doesn't answer is reported by the uninstall.
	if docker.EnsureEngine(ctx) == nil {
		if err := EnsurePodmanGpu(installationParams.Gpus, installationParams.GpuDevices); err != nil {
			return nil, err
		}
	}
	err := uninstallForReinstall(ctx, false, false, false)
	if err != nil {
		return nil, err
	}

	result, err := Install(ctx, mnf, isAirgap, installationParams, infraChart, serverChart)
	if err != nil {
		return nil, err
	}
	log.SendCloudReport("info", "Successfully completed reinstall", "Success", nil)
	return result, nil
}
