package server

import (
	"context"
	"fmt"
	"strconv"

	"github.com/tensorleap/helm-charts/pkg/docker"
	"github.com/tensorleap/helm-charts/pkg/helm"
	"github.com/tensorleap/helm-charts/pkg/k3d"
	"github.com/tensorleap/helm-charts/pkg/local"
	"github.com/tensorleap/helm-charts/pkg/log"
	"github.com/tensorleap/helm-charts/pkg/server/manifest"
	"helm.sh/helm/v3/pkg/chart"
)

func Install(ctx context.Context, mnf *manifest.InstallationManifest, isAirgap bool, installationParams *InstallationParams, infraChart, serverChart *chart.Chart) (*InstallationResult, error) {

	prvInstallationParams, _ := LoadInstallationParamsFromPrevious()
	prvMnf, err := LoadPreviousManifest()
	if err != nil && err != manifest.ErrManifestNotFound {
		return nil, err
	}

	k3d.FixDockerDns()

	cluster, _, err := InitCluster(
		ctx,
		mnf,
		prvMnf,
		installationParams,
		prvInstallationParams,
	)
	if err != nil {
		return nil, err
	}

	regPortStr := strconv.FormatUint(uint64(installationParams.RegistryPort), 10)

	if isAirgap {
		if err := airgapBootstrap(ctx, mnf, installationParams, cluster, infraChart, regPortStr); err != nil {
			return nil, err
		}
	}

	if err := InstallCharts(ctx, mnf, installationParams, infraChart, serverChart); err != nil {
		return nil, err
	}

	if err := SaveInstallation(mnf, installationParams); err != nil {
		log.SendCloudReport("error", "Failed saving installation state", "Failed", &map[string]interface{}{"error": err.Error()})
		return nil, fmt.Errorf("tensorleap is installed, but recording the installation state under %s failed: %w", local.GetServerDataDir(), err)
	}
	err = cleanImagesFromContainerd(ctx, mnf, k3d.CONTAINER_NAME)
	if err != nil {
		log.SendCloudReport("error", "Failed cleaning images from containerd", "Failed", &map[string]interface{}{"error": err.Error()})
		log.Warnf("Failed cleaning images from containerd: %v", err)
	}

	if err := cleanImagesFromZot(installationParams.RegistryPort, mnf); err != nil {
		log.SendCloudReport("error", "Failed cleaning images from Zot", "Failed", &map[string]interface{}{"error": err.Error()})
		log.Warnf("Failed cleaning images from Zot registry: %v", err)
	}

	return installationParams.GetInstallationResult(), nil
}

// airgapBootstrap handles the two-phase airgap install:
// Phase 1: Import bootstrap images (k3s system + Zot) into containerd via k3d image import.
//
//	Install infra chart so Zot starts. Wait for Zot readiness.
//
// Phase 2: Push ALL application images from host Docker into Zot.
func airgapBootstrap(ctx context.Context, mnf *manifest.InstallationManifest, installationParams *InstallationParams, cluster *k3d.Cluster, infraChart *chart.Chart, regPortStr string) error {
	log.Info("Airgap mode: starting two-phase bootstrap...")

	// Phase 1: Import Zot + k3s system images into containerd
	bootstrapImages := getBootstrapImages(mnf, installationParams.IsUseGpu())
	if err := k3d.ImportImagesIntoCluster(ctx, cluster, bootstrapImages); err != nil {
		return fmt.Errorf("failed to import bootstrap images into containerd: %w", err)
	}

	// Install infra chart so Zot starts
	if err := installInfraChart(ctx, mnf, installationParams, infraChart); err != nil {
		return fmt.Errorf("failed to install infra chart during airgap bootstrap: %w", err)
	}

	// Wait for Zot to become ready
	log.Info("Waiting for in-cluster Zot registry to be ready...")
	if err := k3d.WaitForRegistry(ctx, regPortStr); err != nil {
		return fmt.Errorf("zot registry did not become ready: %w", err)
	}
	log.Info("Zot registry is ready")

	// Phase 2: Push all application images into Zot
	imagesToCache := CalcWhichImagesToCache(mnf, installationParams.IsUseGpu(), true)
	if len(imagesToCache) > 0 {
		log.Infof("Pushing %d images into Zot registry...", len(imagesToCache))
		if docker.IsPodman() {
			if err := local.EnsurePodmanInsecureRegistry(installationParams.RegistryPort); err != nil {
				return err
			}
		}
		if err := k3d.CacheImagesInParallel(ctx, imagesToCache, regPortStr, true, ""); err != nil {
			return fmt.Errorf("failed to push images into Zot: %w", err)
		}
	}

	log.Info("Airgap bootstrap complete")
	return nil
}

// getBootstrapImages returns the set of images that must be imported directly
// into containerd via k3d image-import before any in-cluster registry exists.
// The cluster registries.yaml routes all docker.io (and other) pulls through
// the local Zot registry at 127.0.0.1:5000.  Zot runs as a k8s pod, and k8s
// needs the pause image to create pod sandboxes — but it tries to pull that
// image through Zot, which isn't up yet.  Breaking the deadlock requires that
// the k3s system images (including rancher/mirrored-pause) are pre-loaded
// directly into containerd before we wait for Zot to become ready.
func getBootstrapImages(mnf *manifest.InstallationManifest, useGpu bool) []string {
	images := []string{}
	if mnf.Images.Zot != "" {
		images = append(images, mnf.Images.Zot)
	}
	if useGpu {
		images = append(images, mnf.Images.K3sGpuImages...)
	} else {
		images = append(images, mnf.Images.K3sImages...)
	}
	return images
}

// installInfraChart installs the infrastructure Helm chart (which deploys Zot).
func installInfraChart(ctx context.Context, mnf *manifest.InstallationManifest, installationParams *InstallationParams, infraChart *chart.Chart) error {
	clusterObj, err := k3d.GetCluster(ctx)
	if err != nil {
		return err
	}

	kubeConfigPath, clean, err := k3d.CreateTmpClusterKubeConfig(ctx, clusterObj)
	if err != nil {
		return err
	}
	defer clean()

	helmConfig, err := helm.CreateHelmConfig(kubeConfigPath, KUBE_CONTEXT, KUBE_NAMESPACE)
	if err != nil {
		return err
	}

	infraChartMeta := mnf.InfraHelmChart
	isInfraReleaseExisted, err := helm.IsHelmReleaseExists(helmConfig, infraChartMeta.ReleaseName)
	if err != nil {
		return err
	}
	if !isInfraReleaseExisted {
		infraValues := helm.CreateInfraChartValues(installationParams.GetInfraHelmValuesParams(nil, mnf.Images.Zot))
		// Don't wait: ECK operator (also in this chart) needs its image pulled from
		// Zot, which isn't ready yet. WaitForRegistry polls for Zot specifically;
		// Phase 2 pushes all images so ECK operator can pull on retry.
		if err := helm.InstallChartNoWait(helmConfig, infraChartMeta.ReleaseName, infraChart, infraValues); err != nil {
			return err
		}
	}
	return nil
}

func InitCluster(ctx context.Context, mnf, previousMnf *manifest.InstallationManifest, installationParams, previousInstallationParams *InstallationParams) (cluster *k3d.Cluster, createNew bool, err error) {
	cluster, err = k3d.GetCluster(ctx)
	if err != nil {
		return
	}

	clusterNotExists := cluster == nil
	if clusterNotExists {
		// upgrade and reinstall reach here with the saved GPUs; a driver update may have outdated the CDI spec
		if err = EnsurePodmanGpu(installationParams.Gpus, installationParams.GpuDevices); err != nil {
			return nil, false, err
		}
		if err := local.RepairReownedImageCache(); err != nil {
			log.Warnf("Could not check the container image cache: %v", err)
		}
		cluster, err = k3d.CreateCluster(ctx, mnf, installationParams.GetCreateK3sClusterParams(), local.GetContainerdDataDir())
		if err != nil {
			createNew = true
		}
		return
	}

	log.Info("Cluster already exists, skipping creation")
	return
}

func detectClusterMemory(ctx context.Context, clusterMemoryGb uint) (memoryBytes int64, memorySource string) {
	if clusterMemoryGb > 0 {
		memoryBytes = int64(clusterMemoryGb) * 1024 * 1024 * 1024
		memorySource = "flag"
		log.Printf("Using cluster memory budget from --cluster-memory-gb: %d GiB\n", clusterMemoryGb)
		return
	}
	memorySource = "auto"
	dockerClient, err := docker.NewClient(ctx)
	if err == nil {
		info, infoErr := dockerClient.Info(ctx)
		if infoErr == nil {
			memoryBytes = info.MemTotal
		} else {
			log.Warnf("Failed detecting docker total memory: %v", infoErr)
		}
	} else {
		log.Warnf("Failed detecting docker total memory: %v", err)
	}
	log.Infof("Auto-detected cluster memory: %d bytes", memoryBytes)
	return
}

func InstallCharts(ctx context.Context, mnf *manifest.InstallationManifest, installationParams *InstallationParams, infraChart, serverChart *chart.Chart) error {
	log.SendCloudReport("info", "Installing helm", "Running", nil)

	cluster, err := k3d.GetCluster(ctx)
	if err != nil {
		return err
	}

	kubeConfigPath, clean, err := k3d.CreateTmpClusterKubeConfig(ctx, cluster)
	if err != nil {
		return err
	}
	defer clean()

	helmConfig, err := helm.CreateHelmConfig(kubeConfigPath, KUBE_CONTEXT, KUBE_NAMESPACE)
	if err != nil {
		log.SendCloudReport("error", "Failed creating helm config", "Failed",
			&map[string]interface{}{"kubeContext": KUBE_CONTEXT, "kubeNamespace": KUBE_NAMESPACE, "error": err.Error()})
		return err
	}

	monitor, monitorErr := k3d.StartDiskPressureMonitor(kubeConfigPath, KUBE_CONTEXT)
	if monitorErr != nil {
		log.Warnf("Could not start disk-pressure monitor: %v", monitorErr)
	} else {
		defer monitor.Stop()
	}

	if err := k3d.PatchCoreDnsResources(ctx, kubeConfigPath, KUBE_CONTEXT); err != nil {
		log.Warnf("Could not patch coredns resources: %v", err)
	}

	infraChartMeta := mnf.InfraHelmChart
	isInfraReleaseExisted, err := helm.IsHelmReleaseExists(helmConfig, infraChartMeta.ReleaseName)
	if err != nil {
		log.SendCloudReport("error", "Failed checking if helm release exists", "Failed",
			&map[string]interface{}{"helmConfig": helmConfig, "error": err.Error()})
		return err
	}
	if !isInfraReleaseExisted {
		log.SendCloudReport("info", "Setting up infra helm repo", "Running", &map[string]interface{}{"version": infraChartMeta.Version})
		var syncRegistries []helm.ZotSyncRegistry
		if installationParams.IsAirgap {
			syncRegistries = k3d.BuildZotSyncRegistries(mnf)
		}
		infraValues := helm.CreateInfraChartValues(installationParams.GetInfraHelmValuesParams(syncRegistries, mnf.Images.Zot))
		if err := helm.InstallChart(
			helmConfig,
			infraChartMeta.ReleaseName,
			infraChart,
			infraValues,
		); err != nil {
			log.SendCloudReport("error", "Failed installing latest chart versions", "Failed",
				&map[string]interface{}{"version": infraChartMeta.Version, "error": err.Error()})
			return err
		}
	}

	serverChartMeta := mnf.ServerHelmChart
	isServerReleaseExisted, err := helm.IsHelmReleaseExists(helmConfig, serverChartMeta.ReleaseName)
	if err != nil {
		log.SendCloudReport("error", "Failed checking if helm release exists", "Failed",
			&map[string]interface{}{"version": serverChartMeta.Version, "error": err.Error()})
		return err
	}
	serverHelmParams := installationParams.GetServerHelmValuesParams(mnf.Tag)
	serverValues, err := helm.CreateTensorleapChartValues(serverHelmParams)
	if err != nil {
		log.SendCloudReport("error", "Failed to create chart values", "Failed",
			&map[string]interface{}{"version": serverChartMeta.Version, "error": err.Error()})
		return err
	}
	if isServerReleaseExisted {
		log.SendCloudReport("info", "Running helm upgrade", "Running", &map[string]interface{}{"version": serverChartMeta.Version})
		if err := helm.UpgradeChart(
			helmConfig,
			serverChartMeta.ReleaseName,
			serverChart,
			serverValues,
		); err != nil {
			log.SendCloudReport("error", "Failed upgrading helm latest charts versions", "Failed",
				&map[string]interface{}{"version": serverChartMeta.Version, "error": err.Error()})
			return err
		}
	} else {
		log.SendCloudReport("info", "Setting up server helm repo", "Running", &map[string]interface{}{"version": serverChartMeta.Version})
		if err := helm.InstallChart(
			helmConfig,
			serverChartMeta.ReleaseName,
			serverChart,
			serverValues,
		); err != nil {
			log.SendCloudReport("error", "Failed installing latest server chart versions", "Failed",
				&map[string]interface{}{"version": serverChartMeta.Version, "error": err.Error()})
			return err
		}
	}

	assertMemoryBudgetDeployed(helmConfig, serverChartMeta.ReleaseName)

	log.SendCloudReport("info", "Successfully installed helm charts", "Running", nil)
	log.Info("Tensorleap installed on local k3d cluster")
	return nil
}

// A silently inert memory-admission feature must not ship again: a stale caller or a
// failed detection leaves total_memory_bytes empty, the engine fails open, and nothing
// says so at install time. Read back what helm actually deployed and warn loudly.
func assertMemoryBudgetDeployed(helmConfig *helm.HelmConfig, releaseName string) {
	values, err := helm.GetValues(helmConfig, releaseName)
	if err != nil {
		log.Warnf("Could not verify deployed memory budget: %v", err)
		return
	}
	engineValues, _ := values["tensorleap-engine"].(map[string]interface{})
	total, _ := engineValues["total_memory_bytes"].(string)
	if total == "" || total == "0" {
		log.Warn("Memory budget was NOT deployed (total_memory_bytes is empty): " +
			"job memory admission will be disabled. Re-run with --cluster-memory-gb, " +
			"or check that docker memory detection works on this host.")
		log.SendCloudReport("warning", "Memory budget missing from deployed values", "Running", nil)
		return
	}
	log.Infof("Memory budget deployed: total_memory_bytes=%s", total)
}
