package server

import (
	"context"
	"errors"
	"os"

	"github.com/spf13/cobra"
	"github.com/tensorleap/helm-charts/pkg/docker"
	"github.com/tensorleap/helm-charts/pkg/k3d"
	"github.com/tensorleap/helm-charts/pkg/local"
	"github.com/tensorleap/helm-charts/pkg/log"
	"github.com/tensorleap/helm-charts/pkg/server"
	"github.com/tensorleap/helm-charts/pkg/server/manifest"
)

const InstallCmdDescription = "Installs tensorleap on the local machine, running in a Docker or Podman container"

type InstallFlags struct {
	server.InstallationSourceFlags `json:",inline"`
	server.InstallFlags            `json:",inline"`
}

func NewInstallCmd() *cobra.Command {
	flags := &InstallFlags{}
	var nonInteractive bool

	cmd := &cobra.Command{
		Use:   "install",
		Short: InstallCmdDescription,
		Long:  InstallCmdDescription,
		RunE: func(cmd *cobra.Command, args []string) error {
			// Set non-interactive mode via environment variable
			// This signals to use defaults and skip prompts
			if nonInteractive {
				os.Setenv("TL_USE_DEFAULT_OPTION", "true")
			}

			_, err := server.InitDataDirFunc(cmd.Context(), flags.DataDir)
			if err != nil {
				return err
			}
			_, err = RunInstallCmd(cmd, flags)
			return err
		},
	}

	flags.SetFlags(cmd)
	cmd.Flags().BoolVarP(&nonInteractive, "yes", "y", false, "Run in non-interactive mode (skip prompts)")

	return cmd
}

// RunInstallCmd runs the install command and returns the installation result.
// Wrapper CLIs can use this to get server info for post-install actions like login.
func RunInstallCmd(cmd *cobra.Command, flags *InstallFlags) (*server.InstallationResult, error) {
	flags.BeforeRun(cmd)
	ctx := cmd.Context()
	log.SetCommandName("install")
	// before any question (data volumes, GPUs, reinstall consent), so a user without a working
	// container engine learns it first; an engine that doesn't answer is advice, the install goes on
	if err := checkContainerEngine(ctx, flags.ContainerRuntime); err != nil {
		return nil, err
	}
	if err := server.CheckDatasetVolumesAccess(flags.DatasetVolumes); err != nil {
		return nil, err
	}
	close, err := local.SetupInfra("install")
	if err != nil {
		return nil, err
	}
	defer close()

	previousMnf, err := manifest.Load(local.GetInstallationManifestPath())
	if err != nil && err != manifest.ErrManifestNotFound {
		return nil, err
	}

	isAirgap := flags.IsAirGap()
	if isAirgap {
		log.DisableReporting()
	}

	installationParams, err := server.InitInstallationParamsFromFlags(&flags.InstallFlags, isAirgap)
	if err != nil {
		return nil, err
	}

	// Pre-check reinstall before loading heavy assets (airgap images / chart downloads)
	mnf, _, err := server.LoadManifestOnly(&flags.InstallationSourceFlags, previousMnf)
	if err != nil {
		return nil, err
	}
	// Persist the resolved tag so InitInstallationProcess won't prompt again
	if mnf != nil && mnf.Tag != "" {
		flags.InstallationSourceFlags.Tag = mnf.Tag
	}
	previousParams, _ := server.LoadInstallationParamsFromPrevious() // best effort
	needsReinstall, err := server.EnsureReinstallConsent(ctx, mnf, previousMnf, installationParams, previousParams)
	if err != nil {
		return nil, err
	}

	mnf, isAirgap, infraChart, serverChart, err := server.InitInstallationProcess(ctx, &flags.InstallationSourceFlags, previousMnf, false)
	if err != nil {
		return nil, err
	}

	if err := server.ValidateInstallerVersion(mnf.InstallerVersion); err != nil {
		return nil, err
	}

	log.SendCloudReport("info", "Starting install", "Starting", &map[string]interface{}{"manifest": mnf})

	err = k3d.CheckEngineRequirements(ctx, mnf.Images.CheckDockerRequirement, isAirgap, installationParams.ImageCachingMethod)
	if err != nil {
		log.SendCloudReport("error", "Container engine requirements not met", "Failed",
			&map[string]interface{}{"error": err.Error()})
		return nil, err
	}

	log.SendCloudReport("info", "Starting installation", "Starting",
		&map[string]interface{}{"flags": flags, "manifest": mnf})

	var result *server.InstallationResult
	if needsReinstall {
		result, err = server.Reinstall(ctx, mnf, isAirgap, installationParams, infraChart, serverChart)
		if err != nil {
			log.SendCloudReport("error", "Failed reinstall", "Failed",
				&map[string]interface{}{"error": err.Error()})
			return nil, err
		}
	} else {
		result, err = server.Install(ctx, mnf, isAirgap, installationParams, infraChart, serverChart)
		if err != nil {
			log.SendCloudReport("error", "Failed installation", "Failed",
				&map[string]interface{}{"error": err.Error()})
			return nil, err
		}
	}

	log.SendCloudReport("info", "Successfully completed installation", "Success", nil)
	log.Info("Successfully completed installation")

	log.Infof("You can now access Tensorleap at %s", result.ServerURL)

	return result, nil
}

// checkContainerEngine picks the container engine (Docker or Podman) before
// anything else. An engine that doesn't answer is only a warning: later engine
// steps fail with the same message. Tests replace it to see when it runs.
var checkContainerEngine = func(ctx context.Context, requested string) error {
	if err := engineAdvice(server.SelectContainerEngine(ctx, requested)); err != nil {
		return err
	}
	server.PrepareEngineHost()
	return nil
}

// checkInstalledContainerEngine makes upgrade use the install's engine.
var checkInstalledContainerEngine = func(ctx context.Context) error {
	if err := engineAdvice(server.CheckContainerEngine(ctx)); err != nil {
		return err
	}
	server.PrepareEngineHost()
	return nil
}

// engineAdvice prints a *docker.NotReadyError as a warning and drops it; any
// other error stops the command.
func engineAdvice(err error) error {
	var notReady *docker.NotReadyError
	if !errors.As(err, &notReady) {
		return err
	}
	if os.Getenv("DISABLE_DOCKER_CHECKS") != "true" {
		log.Warn(err.Error())
		log.SendCloudReport("warning", "Container engine check: "+err.Error(), "Running", nil)
	}
	return nil
}

func (flags *InstallFlags) SetFlags(cmd *cobra.Command) {
	flags.InstallFlags.SetFlags(cmd)
	flags.InstallationSourceFlags.SetFlags(cmd)
}

func init() {
	RootCommand.AddCommand(NewInstallCmd())
}
