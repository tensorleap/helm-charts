package local

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/tensorleap/helm-charts/pkg/log"
)

// GPU on rootful Podman: Podman gives a container a GPU from a CDI spec, which
// NVIDIA's Container Toolkit (nvidia-ctk) writes from the installed driver.
// Docker uses its NVIDIA runtime instead and needs none of this.
const (
	// NVIDIA_CDI_KIND names NVIDIA GPUs in the CDI spec nvidia-ctk writes.
	NVIDIA_CDI_KIND = "nvidia.com/gpu"
	// NVIDIA_CDI_SPEC is where the installer writes the spec.
	NVIDIA_CDI_SPEC = "/etc/cdi/nvidia.yaml"
	// NVIDIA_CDI_GENERATE writes it with every name --gpu-devices takes: "all", indexes and UUIDs.
	NVIDIA_CDI_GENERATE  = "nvidia-ctk cdi generate --output=" + NVIDIA_CDI_SPEC + " --device-name-strategy=index --device-name-strategy=uuid"
	NVIDIA_DRIVER_GUIDE  = "https://docs.nvidia.com/datacenter/tesla/driver-installation-guide/"
	NVIDIA_TOOLKIT_GUIDE = "https://docs.nvidia.com/datacenter/cloud-native/container-toolkit/latest/install-guide.html"

	nvidiaToolkitRepo    = "https://nvidia.github.io/libnvidia-container"
	nvidiaToolkitRpm     = "/etc/yum.repos.d/nvidia-container-toolkit.repo"
	nvidiaToolkitDeb     = "/etc/apt/sources.list.d/nvidia-container-toolkit.list"
	nvidiaToolkitKeyring = "/usr/share/keyrings/nvidia-container-toolkit-keyring.gpg"
	nvidiaPCIVendor      = "0x10de"
)

var cdiSpecDirs = []string{"/etc/cdi", "/var/run/cdi"}

// Host lookups; tests replace them.
var (
	lookNvidiaSMI = func() (string, error) { return exec.LookPath("nvidia-smi") }
	lookNvidiaCtk = func() (string, error) { return exec.LookPath("nvidia-ctk") }
	lookCommand   = exec.LookPath
	runNvidiaSMI  = func(args ...string) ([]byte, error) { return exec.Command("nvidia-smi", args...).Output() }
	runRoot       = runAsRoot
)

// HasNvidiaSMI says whether nvidia-smi, which the NVIDIA driver installs, is on the PATH.
func HasNvidiaSMI() bool {
	_, err := lookNvidiaSMI()
	return err == nil
}

// NvidiaPCIDevices says whether the machine has an NVIDIA GPU, with or without
// its driver, from the PCI devices Linux lists. known is false when there is no
// such list to read.
func NvidiaPCIDevices() (found, known bool) {
	devices, _ := filepath.Glob(filepath.Join(hostRoot, "/sys/bus/pci/devices/*"))
	if len(devices) == 0 {
		return false, false
	}
	for _, device := range devices {
		vendor, err := os.ReadFile(filepath.Join(device, "vendor"))
		if err != nil || strings.TrimSpace(string(vendor)) != nvidiaPCIVendor {
			continue
		}
		// class 0x03: a display or 3D controller; NVIDIA's audio and bridge functions are other classes
		class, err := os.ReadFile(filepath.Join(device, "class"))
		if err == nil && strings.HasPrefix(strings.TrimSpace(string(class)), "0x03") {
			return true, true
		}
	}
	return false, true
}

// NvidiaDriverVersion is the running NVIDIA driver's version, "" when nvidia-smi can't tell.
func NvidiaDriverVersion() string {
	out, err := runNvidiaSMI("--query-gpu=driver_version", "--format=csv,noheader")
	if err != nil {
		return ""
	}
	if fields := strings.Fields(string(out)); len(fields) > 0 {
		return fields[0]
	}
	return ""
}

// NvidiaCDIProblem says why Podman can't give a container these NVIDIA devices
// yet, "" when it can. devices are CDI names: "all", an index or a GPU UUID.
// The spec names the driver's libraries by version, so a spec without
// driverVersion was written for another driver; "" skips that check.
func NvidiaCDIProblem(devices []string, driverVersion string) string {
	names := map[string]bool{}
	found, current := false, driverVersion == ""
	for _, dir := range cdiSpecDirs {
		specs, _ := filepath.Glob(filepath.Join(hostRoot, dir, "*"))
		for _, path := range specs {
			if ext := filepath.Ext(path); ext != ".yaml" && ext != ".json" {
				continue
			}
			content, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			var spec struct {
				Kind    string `yaml:"kind"`
				Devices []struct {
					Name string `yaml:"name"`
				} `yaml:"devices"`
			}
			if yaml.Unmarshal(content, &spec) != nil || spec.Kind != NVIDIA_CDI_KIND {
				continue
			}
			found = true
			for _, device := range spec.Devices {
				names[device.Name] = true
			}
			if driverVersion != "" && strings.Contains(string(content), driverVersion) {
				current = true
			}
		}
	}
	switch {
	case !found:
		return "no CDI spec names the NVIDIA GPUs"
	case !current:
		return "the NVIDIA CDI spec was written for another driver than the running " + driverVersion
	}
	for _, device := range devices {
		if !names[device] {
			return fmt.Sprintf("the NVIDIA CDI spec names no device %q", device)
		}
	}
	return ""
}

// PreparePodmanGPU sets this host up to give Podman's containers the NVIDIA
// GPUs, as root: it installs NVIDIA's Container Toolkit from NVIDIA's
// repository when nvidia-ctk is missing (dnf or apt), then writes the CDI spec
// from the installed driver.
func PreparePodmanGPU() error {
	if _, err := lookNvidiaCtk(); err != nil {
		if err := installNvidiaToolkit(); err != nil {
			return fmt.Errorf("installing NVIDIA Container Toolkit: %w; install it by hand (%s)", err, NVIDIA_TOOLKIT_GUIDE)
		}
	}
	ctk, err := lookNvidiaCtk()
	if err != nil {
		return fmt.Errorf("nvidia-ctk is not on the PATH after installing NVIDIA Container Toolkit: %w", err)
	}
	log.Infof("Writing the NVIDIA CDI spec Podman reads: %s", NVIDIA_CDI_SPEC)
	if err := runRoot(ctk, "--quiet", "cdi", "generate", "--output="+NVIDIA_CDI_SPEC,
		"--device-name-strategy=index", "--device-name-strategy=uuid"); err == nil {
		return nil
	}
	// older toolkits take one naming strategy, and may not know --quiet
	if err := runRoot(ctk, "cdi", "generate", "--output="+NVIDIA_CDI_SPEC); err != nil {
		return fmt.Errorf("writing %s: %w", NVIDIA_CDI_SPEC, err)
	}
	return nil
}

func installNvidiaToolkit() error {
	log.Info("Installing NVIDIA Container Toolkit, which lets Podman give containers the GPU")
	if _, err := lookCommand("dnf"); err == nil {
		return runRoot("sh", "-c", fmt.Sprintf("(test -f %[1]s || curl -fsSL %[2]s/stable/rpm/nvidia-container-toolkit.repo -o %[1]s) && dnf install -y -q nvidia-container-toolkit",
			nvidiaToolkitRpm, nvidiaToolkitRepo))
	}
	if _, err := lookCommand("apt-get"); err == nil {
		return runRoot("sh", "-c", fmt.Sprintf("(test -f %[1]s || (curl -fsSL %[2]s/gpgkey | gpg --dearmor --yes -o %[3]s && "+
			"curl -fsSL %[2]s/stable/deb/nvidia-container-toolkit.list | sed 's#deb https://#deb [signed-by=%[3]s] https://#g' > %[1]s)) && "+
			"apt-get update -qq && apt-get install -y -qq nvidia-container-toolkit",
			nvidiaToolkitDeb, nvidiaToolkitRepo, nvidiaToolkitKeyring))
	}
	return errors.New("this host has neither dnf nor apt-get")
}
