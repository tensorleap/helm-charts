package server

import (
	"context"
	"fmt"
	"os"

	"github.com/AlecAivazis/survey/v2"
	"github.com/tensorleap/helm-charts/pkg/containerd"
	"github.com/tensorleap/helm-charts/pkg/docker"
	"github.com/tensorleap/helm-charts/pkg/helm"
	"github.com/tensorleap/helm-charts/pkg/helm/chart"
	"github.com/tensorleap/helm-charts/pkg/k3d"
	"github.com/tensorleap/helm-charts/pkg/local"
	"github.com/tensorleap/helm-charts/pkg/log"
	"github.com/tensorleap/helm-charts/pkg/server/airgap"
	"github.com/tensorleap/helm-charts/pkg/server/manifest"
	"github.com/tensorleap/helm-charts/pkg/zot"
)

const (
	KUBE_CONTEXT   = "k3d-tensorleap"
	KUBE_NAMESPACE = "tensorleap"
)

// InitInstallationProcess resolves the manifest (tag/local/airgap) and loads
// the helm charts for it. forceLatestVersion, set by `upgrade`, skips the
// "use latest version?" prompt and always resolves to the latest tag (unless
// the caller passed an explicit --tag) — upgrade should never offer to stay
// on the current version. install/reinstall pass false to keep the prompt.
func InitInstallationProcess(ctx context.Context, flags *InstallationSourceFlags, previousMnf *manifest.InstallationManifest, forceLatestVersion bool) (mnf *manifest.InstallationManifest, isAirGap bool, infraHelmChart, serverHelmChart *chart.Chart, err error) {
	isAirGap = flags.IsAirGap()
	if isAirGap {
		log.DisableReporting()
		var file *os.File
		file, err = os.Open(flags.AirGapInstallationFilePath)
		if err != nil {
			return nil, false, nil, nil, err
		}
		mnf, infraHelmChart, serverHelmChart, err = airgap.Load(ctx, file)
		if err != nil {
			log.SendCloudReport("error", "Failed to load airgap installation file", "Failed",
				&map[string]interface{}{"error": err.Error()})
			return nil, false, nil, nil, err
		}
	} else {
		var err error
		if flags.IsLocal() {
			localDir := flags.GetLocalDir()
			if localDir != "" {
				log.Infof("Using local directory: %s", localDir)
			} else {
				log.Info("Using local directory: current working directory")
			}
			fileGetter := manifest.BuildLocalFileGetter(localDir)
			mnf, err = manifest.GenerateManifestFromLocal(fileGetter, localDir)
		} else {
			tag := flags.Tag
			// On upgrade (forceLatestVersion) we never offer to keep the
			// current version — leaving tag == "" resolves to latest below.
			if !forceLatestVersion && previousMnf != nil && tag == "" && previousMnf.Tag != "" {

				isInstallLatestVersion, err := AskUserForIsUseLatestVersion(previousMnf.Tag)
				if err != nil {
					log.SendCloudReport("error", "Failed to ask for using current version", "Failed",
						&map[string]interface{}{"error": err.Error()})
					return nil, false, nil, nil, err
				}
				if !isInstallLatestVersion {
					tag = previousMnf.Tag
					mnf = previousMnf
				}

			}
			if mnf == nil {
				mnf, err = manifest.GetByTag(tag)
				if err != nil {
					log.SendCloudReport("error", "Build manifest failed", "Failed",
						&map[string]interface{}{"error": err.Error()})
					return nil, false, nil, nil, err
				}
			}
			log.Info("Using tag: " + mnf.Tag)
		}
		if err != nil {
			log.SendCloudReport("error", "Build manifest failed", "Failed",
				&map[string]interface{}{"error": err.Error()})
			return nil, false, nil, nil, err
		}
		serverHelmChart, err = chart.Load(mnf.ServerHelmChart.RepoUrl, mnf.ServerHelmChart.ChartName, mnf.ServerHelmChart.Version)
		if err != nil {
			log.SendCloudReport("error", "Failed loading tensorleap helm chart", "Failed",
				&map[string]interface{}{"error": err.Error()})
			return nil, false, nil, nil, err
		}
		infraHelmChart, err = chart.Load(mnf.InfraHelmChart.RepoUrl, mnf.InfraHelmChart.ChartName, mnf.InfraHelmChart.Version)
		if err != nil {
			log.SendCloudReport("error", "Failed loading tensorleap infra helm chart", "Failed",
				&map[string]interface{}{"error": err.Error()})
			return nil, false, nil, nil, err
		}
	}
	airgap.SetupEnvForK3dToolsImage(mnf.Images.K3dTools)
	return
}

// LoadManifestOnly loads only the manifest to enable lightweight decisions (e.g. reinstall prompt)
// before loading heavy assets (images/charts). For airgap installs, it reads the manifest from the
// tarball; for non-airgap it follows the same tag/local logic as a full install but skips chart loads.
func LoadManifestOnly(flags *InstallationSourceFlags, previousMnf *manifest.InstallationManifest) (mnf *manifest.InstallationManifest, isAirGap bool, err error) {
	isAirGap = flags.IsAirGap()
	if isAirGap {
		file, openErr := os.Open(flags.AirGapInstallationFilePath)
		if openErr != nil {
			return nil, false, openErr
		}
		defer file.Close()
		mnf, err = airgap.LoadManifestOnly(file)
		if err != nil {
			return nil, false, err
		}
		return mnf, true, nil
	}

	if flags.IsLocal() {
		localDir := flags.GetLocalDir()
		if localDir != "" {
			log.Infof("Using local directory: %s", localDir)
		} else {
			log.Info("Using local directory: current working directory")
		}
		fileGetter := manifest.BuildLocalFileGetter(localDir)
		mnf, err = manifest.GenerateManifestFromLocal(fileGetter, localDir)
	} else {
		tag := flags.Tag
		if previousMnf != nil && tag == "" && previousMnf.Tag != "" {

			isInstallLatestVersion, err := AskUserForIsUseLatestVersion(previousMnf.Tag)
			if err != nil {
				log.SendCloudReport("error", "Failed to ask for using current version", "Failed",
					&map[string]interface{}{"error": err.Error()})
				return nil, false, err
			}
			if !isInstallLatestVersion {
				tag = previousMnf.Tag
				mnf = previousMnf
			}

		}
		if mnf == nil {
			mnf, err = manifest.GetByTag(tag)
			if err != nil {
				log.SendCloudReport("error", "Build manifest failed", "Failed",
					&map[string]interface{}{"error": err.Error()})
				return nil, false, err
			}
		}
	}
	if err != nil {
		log.SendCloudReport("error", "Build manifest failed", "Failed",
			&map[string]interface{}{"error": err.Error()})
		return nil, false, err
	}
	return mnf, false, nil
}

// EnsureReinstallConsent checks whether reinstall is needed and, if so, prompts once and marks params
// to skip subsequent prompts in the flow. Returns true if reinstall is required (and confirmed).
// UseInstalledK3dToolsImage points k3d at the installed release's k3d-tools
// image. Commands like `run` start the cluster before any manifest is loaded,
// and k3d otherwise pulls ghcr.io/k3d-io/k3d-tools:latest.
func UseInstalledK3dToolsImage() {
	mnf, err := manifest.Load(local.GetInstallationManifestPath())
	if err != nil {
		return // nothing installed yet; k3d keeps its default
	}
	useK3dToolsImage(mnf)
}

func useK3dToolsImage(mnf *manifest.InstallationManifest) {
	if mnf != nil && mnf.Images.K3dTools != "" {
		airgap.SetupEnvForK3dToolsImage(mnf.Images.K3dTools)
	}
}

func EnsureReinstallConsent(ctx context.Context, mnfPreview, previousMnf *manifest.InstallationManifest, installationParams, previousParams *InstallationParams) (bool, error) {
	shouldReinstall, err := IsNeedsToReinstall(ctx, mnfPreview, previousMnf, installationParams, previousParams)
	if err != nil {
		return false, err
	}
	if !shouldReinstall {
		return false, nil
	}

	isContinue, err := AskForReinstall()
	if err != nil {
		return false, err
	}
	if !isContinue {
		return false, fmt.Errorf("reinstall aborted")
	}

	return true, nil
}

func GetCurrentInsalledHelmChartVersion(ctx context.Context) (string, error) {
	cluster, err := k3d.GetCluster(ctx)
	if err != nil {
		return "", nil
	}
	if cluster == nil {
		return "", nil
	}

	kubeConfigPath, clean, err := k3d.CreateTmpClusterKubeConfig(ctx, cluster)
	if err != nil {
		return "", nil
	}
	defer clean()

	helmConfig, err := helm.CreateHelmConfig(kubeConfigPath, KUBE_CONTEXT, KUBE_NAMESPACE)
	if err != nil {
		return "", nil
	}

	currentInfraVersion, err := helm.GetHelmReleaseVersion(helmConfig, KUBE_NAMESPACE)
	if err != nil {
		return "", nil
	}
	return currentInfraVersion, nil
}

func SaveInstallation(mnf *manifest.InstallationManifest, installationParams *InstallationParams) error {
	err := mnf.Save(local.GetInstallationManifestPath())
	if err != nil {
		return err
	}
	if choice, ok := docker.SelectedChoice(); ok {
		installationParams.Choice = choice
	}
	return installationParams.Save()
}

// CalcWhichImagesToCache determines which images should be pushed into the
// in-cluster Zot registry.
//
// For airgap installs: returns ALL images (k3s system + server) because they
// must be pre-loaded into Zot before pods can start.
//
// For online installs: returns an empty list. Zot's sync extension handles
// on-demand pulling from upstream registries, so no pre-warming is needed.
func CalcWhichImagesToCache(mnf *manifest.InstallationManifest, useGpu bool, isAirgap bool) (necessaryImages []string) {
	if !isAirgap {
		return []string{}
	}

	allImages := []string{}
	allImages = append(allImages, mnf.Images.ServerImages...)
	if useGpu {
		allImages = append(allImages, mnf.Images.K3sGpuImages...)
	} else {
		allImages = append(allImages, mnf.Images.K3sImages...)
	}

	necessaryImages = []string{}
	for _, img := range allImages {
		if len(img) > 0 {
			necessaryImages = append(necessaryImages, img)
		}
	}
	return
}

func IsUseDefaultPropOption() bool {
	return os.Getenv("TL_USE_DEFAULT_OPTION") == "true"
}

func AskUserForIsUseLatestVersion(previousTag string) (bool, error) {
	isInstallLatestVersion := false

	if IsUseDefaultPropOption() {
		return isInstallLatestVersion, nil
	}

	latestTag, err := manifest.GetLatestManifestTag()
	if err != nil {
		log.Warnf("Failed to get latest manifest tag: %v", err)
		return false, nil
	}
	if latestTag == previousTag {
		return false, nil
	}
	if err := local.RequireTerminal(fmt.Sprintf("whether to use the latest version (latest: %s, current: %s)", latestTag, previousTag),
		"pass --tag <version>, or --yes (keeps the current version)"); err != nil {
		return false, err
	}

	prompt := survey.Confirm{
		Message: fmt.Sprintf("Do you want to use latest version (latest: %s, current: %s)?", latestTag, previousTag),
		Default: isInstallLatestVersion,
	}
	err = survey.AskOne(&prompt, &isInstallLatestVersion)

	if err != nil {
		return false, err
	}
	if isInstallLatestVersion {
		log.SendCloudReport("info", "User chose to upgrade to latest version", "Running",
			&map[string]interface{}{"version": latestTag})
	} else {
		log.SendCloudReport("info", "User confirmed using current version", "Running",
			&map[string]interface{}{"version": previousTag})
	}
	return isInstallLatestVersion, nil
}

func AskForReinstall() (bool, error) {
	if IsUseDefaultPropOption() {
		// In non-interactive mode, proceed with reinstall
		return true, nil
	}
	if err := local.RequireTerminal("whether to reinstall (required to complete the upgrade; stops all running jobs)",
		"pass --yes to reinstall"); err != nil {
		return false, err
	}
	prompt := survey.Confirm{
		Message: "Reinstall is required to complete the upgrade, It will stop all running jobs, are you sure you want to continue?",
		Default: true,
	}
	confirm := false
	err := survey.AskOne(&prompt, &confirm)
	if err != nil {
		return false, err
	}
	if !confirm {
		log.SendCloudReport("info", "User aborted reinstall", "Failed", nil)
	} else {
		log.SendCloudReport("info", "User confirmed reinstall", "Running", nil)
	}
	return confirm, nil
}

func LoadPreviousManifest() (mnf *manifest.InstallationManifest, err error) {
	mnf, err = manifest.Load(local.GetInstallationManifestPath())
	if err == manifest.ErrManifestNotFound {
		return nil, err
	}
	if err != nil {
		log.SendCloudReport("error", "Failed loading manifest", "Failed",
			&map[string]interface{}{"error": err.Error()})
		return nil, err
	}
	return
}

func getHomePath() string {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		panic(fmt.Errorf("failed to get home directory: %w", err))
	}

	return homeDir
}

func cleanImagesFromContainerd(ctx context.Context, currentMnf *manifest.InstallationManifest, dockerName string) error {

	err := containerd.PruneContainerdExceptImageList(ctx, dockerName, "k8s.io", currentMnf.GetAllImages(), false)
	if err != nil {
		return err
	}
	return nil
}

func cleanImagesFromZot(registryPort uint, currentMnf *manifest.InstallationManifest) error {
	registryURL := fmt.Sprintf("http://localhost:%d", registryPort)
	preserveRepos := zot.DnDPreserveRepos(currentMnf.GetAllImages())
	return zot.PruneExceptImageList(registryURL, currentMnf.GetAllImages(), preserveRepos)
}
