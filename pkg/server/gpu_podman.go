package server

import (
	"errors"
	"fmt"
	"runtime"
	"strings"

	"github.com/AlecAivazis/survey/v2"

	"github.com/tensorleap/helm-charts/pkg/docker"
	"github.com/tensorleap/helm-charts/pkg/local"
	"github.com/tensorleap/helm-charts/pkg/log"
)

// GPU on Podman. Podman gives the cluster the GPUs through a CDI spec that
// NVIDIA's Container Toolkit writes from the installed driver; the installer
// sets both up when the user agrees. What only a restart fixes (a driver that
// is missing or doesn't answer) stops the install with what to do, and the
// same command run again then installs on the GPU.
var (
	// ErrRestartForGpu stops an install the user wants on a GPU that isn't usable before a restart.
	ErrRestartForGpu = errors.New("the GPU needs a restart first")
	// ErrPodmanGpuNotReady stops an install on GPUs Podman can't give the cluster.
	ErrPodmanGpuNotReady = errors.New("podman can't give Tensorleap the GPU yet")
)

// Host lookups; tests replace them.
var (
	goos                = runtime.GOOS
	hasNvidiaSMI        = local.HasNvidiaSMI
	nvidiaPCIDevices    = local.NvidiaPCIDevices
	nvidiaDriverVersion = local.NvidiaDriverVersion
	nvidiaCDIProblem    = local.NvidiaCDIProblem
	preparePodmanGPU    = local.PreparePodmanGPU
)

// podmanGpuHost says whether the install runs on Podman on Linux, where GPUs go through CDI.
func podmanGpuHost() bool {
	return docker.IsPodman() && goos == "linux"
}

// askGpuWithoutDriver handles a Podman host where nvidia-smi listed no GPU
// because it isn't installed: the machine may have a GPU without its driver.
// It asks only when the PCI devices show an NVIDIA GPU, or can't be read.
func askGpuWithoutDriver(gpus *uint, gpuDevices *string) error {
	if !podmanGpuHost() || hasNvidiaSMI() {
		return nil
	}
	found, known := nvidiaPCIDevices()
	if known && !found {
		return nil
	}
	todo := "install the NVIDIA driver (" + local.NVIDIA_DRIVER_GUIDE + ") and restart the machine"
	if found {
		log.Warn("This machine has an NVIDIA GPU, but no NVIDIA driver: nvidia-smi isn't installed")
	} else {
		log.Warn("Can't tell whether this machine has an NVIDIA GPU: nvidia-smi isn't installed, and there is no PCI device list to read")
	}
	return askGpuAfterRestart(gpus, gpuDevices, found, todo)
}

// askGpuAfterRestart asks whether to install on a GPU that is usable only
// after todo, a restart among it. Yes stops the install with todo; no, and
// --yes, install for CPU.
func askGpuAfterRestart(gpus *uint, gpuDevices *string, defaultGpu bool, todo string) error {
	*gpus, *gpuDevices = 0, ""
	if IsUseDefaultPropOption() {
		log.Infof("Installing for CPU. To use the GPU later: %s, then run `leap server reinstall`", todo)
		return nil
	}
	if err := local.RequireTerminal("whether to install Tensorleap on the GPU", "pass --cpu, or --yes (installs for CPU)"); err != nil {
		return err
	}
	useGpu := defaultGpu
	prompt := survey.Confirm{
		Message: "Install Tensorleap on the GPU? The GPU is usable only after a restart, so this stops here until then",
		Default: defaultGpu,
	}
	if err := survey.AskOne(&prompt, &useGpu); err != nil {
		return err
	}
	if !useGpu {
		log.Info("Installing for CPU")
		return nil
	}
	return fmt.Errorf("%w: %s, then run the same command again to install on the GPU", ErrRestartForGpu, todo)
}

// EnsurePodmanGpu makes sure Podman can give the cluster the GPUs the install
// uses. When the CDI spec is missing, stale, or names none of them, it asks to
// set the host up (NVIDIA Container Toolkit and the spec, as root), does so,
// and checks again. Docker, and an install for CPU, need nothing.
func EnsurePodmanGpu(gpus uint, gpuDevices string) error {
	if !podmanGpuHost() || (gpus == 0 && gpuDevices == "") {
		return nil
	}
	devices := cdiDeviceNames(gpus, gpuDevices)
	problem := nvidiaCDIProblem(devices, nvidiaDriverVersion())
	if problem == "" {
		return nil
	}
	log.Infof("Podman can't give Tensorleap the GPU yet: %s", problem)
	byHand := fmt.Sprintf("install NVIDIA Container Toolkit (%s) and run: sudo %s", local.NVIDIA_TOOLKIT_GUIDE, local.NVIDIA_CDI_GENERATE)
	if !IsUseDefaultPropOption() {
		if err := local.RequireTerminal("whether to set this host up for GPU on Podman", "pass --yes (sets it up), or --cpu"); err != nil {
			return err
		}
		setUp := true
		prompt := survey.Confirm{
			Message: "Set this host up for GPU on Podman now? This installs NVIDIA Container Toolkit if it's missing and writes the GPUs' CDI spec (needs sudo)",
			Default: true,
		}
		if err := survey.AskOne(&prompt, &setUp); err != nil {
			return err
		}
		if !setUp {
			return fmt.Errorf("%w: %s. To set it up yourself, %s; then run the same command again, or install with --cpu",
				ErrPodmanGpuNotReady, problem, byHand)
		}
	}
	log.Info("Setting this host up for GPU on Podman (you may be asked to enter the root user password)")
	if err := preparePodmanGPU(); err != nil {
		return fmt.Errorf("%w: %v", ErrPodmanGpuNotReady, err)
	}
	if problem := nvidiaCDIProblem(devices, nvidiaDriverVersion()); problem != "" {
		return fmt.Errorf("%w after setting it up: %s. To set it up yourself, %s", ErrPodmanGpuNotReady, problem, byHand)
	}
	log.Info("Podman can give Tensorleap the GPU")
	return nil
}

// cdiDeviceNames are the CDI device names the cluster asks Podman for: "all",
// or the indexes or UUIDs of the chosen GPUs.
func cdiDeviceNames(gpus uint, gpuDevices string) []string {
	params := &InstallationParams{Gpus: gpus, GpuDevices: gpuDevices}
	names := strings.Split(params.nvidiaVisibleDevices(), ",")
	for i, name := range names {
		names[i] = strings.TrimSpace(name)
	}
	return names
}
