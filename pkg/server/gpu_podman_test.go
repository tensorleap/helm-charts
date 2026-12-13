package server

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/tensorleap/helm-charts/pkg/docker"
	"github.com/tensorleap/helm-charts/pkg/local"
)

// podmanGpuStub is a Linux host on Podman: whether nvidia-smi is installed,
// what its PCI devices show, and whether the CDI spec is ready before and after
// the installer sets the host up.
type podmanGpuStub struct {
	hasSMI             bool
	pciFound, pciKnown bool
	specReady          bool
	prepareErr         error
	prepared           int
}

func stubPodmanGpuHost(t *testing.T, host *podmanGpuStub) {
	t.Helper()
	docker.SelectEngine(docker.Choice{Engine: docker.EnginePodman, Host: "unix:///run/podman/podman.sock"}, nil)
	prev := []any{goos, hasNvidiaSMI, nvidiaPCIDevices, nvidiaDriverVersion, nvidiaCDIProblem, preparePodmanGPU}
	t.Cleanup(func() {
		docker.ResetEngine()
		goos = prev[0].(string)
		hasNvidiaSMI = prev[1].(func() bool)
		nvidiaPCIDevices = prev[2].(func() (bool, bool))
		nvidiaDriverVersion = prev[3].(func() string)
		nvidiaCDIProblem = prev[4].(func([]string, string) string)
		preparePodmanGPU = prev[5].(func() error)
	})
	goos = "linux"
	hasNvidiaSMI = func() bool { return host.hasSMI }
	nvidiaPCIDevices = func() (bool, bool) { return host.pciFound, host.pciKnown }
	nvidiaDriverVersion = func() string { return "550.54.15" }
	nvidiaCDIProblem = func([]string, string) string {
		if host.specReady {
			return ""
		}
		return "no CDI spec names the NVIDIA GPUs"
	}
	preparePodmanGPU = func() error {
		host.prepared++
		if host.prepareErr == nil {
			host.specReady = true
		}
		return host.prepareErr
	}
}

func TestInitUseGPUOnPodman(t *testing.T) {
	tests := []struct {
		name           string
		gpus           uint
		useCpu         bool
		host           podmanGpuStub
		detected       []local.GPU
		detectErr      error
		useDefault     bool
		wantGpus       uint
		wantGpuDevices string
		wantPrepared   int
		wantErr        error
		wantErrText    string
	}{
		{name: "GPUs listed and the spec is ready: all GPUs, nothing set up",
			host: podmanGpuStub{hasSMI: true, specReady: true}, detected: testGpus, useDefault: true,
			wantGpuDevices: allGpuDevices},
		{name: "no CDI spec: --yes sets the host up and checks again",
			host: podmanGpuStub{hasSMI: true}, detected: testGpus, useDefault: true,
			wantGpuDevices: allGpuDevices, wantPrepared: 1},
		{name: "setting the host up fails: stop",
			host: podmanGpuStub{hasSMI: true, prepareErr: errors.New("no repo")}, detected: testGpus, useDefault: true,
			wantPrepared: 1, wantErr: ErrPodmanGpuNotReady},
		{name: "no CDI spec and no terminal to ask: stop before setting anything up",
			gpus: 1, host: podmanGpuStub{hasSMI: true}, detected: testGpus,
			wantErrText: "pass --yes (sets it up), or --cpu"},
		{name: "a GPU without its driver: --yes installs for CPU",
			host: podmanGpuStub{pciFound: true, pciKnown: true}, useDefault: true},
		{name: "a GPU without its driver and no terminal to ask: stop",
			host:        podmanGpuStub{pciFound: true, pciKnown: true},
			wantErrText: "no terminal to ask whether to install Tensorleap on the GPU"},
		{name: "no NVIDIA device: CPU without asking",
			host: podmanGpuStub{pciKnown: true}},
		{name: "a driver that doesn't answer: --yes installs for CPU",
			host: podmanGpuStub{hasSMI: true}, detectErr: errors.New("driver/library version mismatch"), useDefault: true},
		{name: "--cpu: nothing asked or set up",
			useCpu: true, host: podmanGpuStub{pciFound: true, pciKnown: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			host := tt.host
			stubPodmanGpuHost(t, &host)
			stubPromptEnv(t, tt.detected, tt.detectErr, tt.useDefault, false)

			gpus, devices := tt.gpus, ""
			err := InitUseGPU(&gpus, &devices, tt.useCpu, nil)
			assert.Equal(t, tt.wantPrepared, host.prepared, "times the host was set up")
			switch {
			case tt.wantErr != nil:
				require.ErrorIs(t, err, tt.wantErr)
				return
			case tt.wantErrText != "":
				require.ErrorContains(t, err, tt.wantErrText)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantGpus, gpus)
			assert.Equal(t, tt.wantGpuDevices, devices)
		})
	}
}

func TestCdiDeviceNames(t *testing.T) {
	assert.Equal(t, []string{"all"}, cdiDeviceNames(0, allGpuDevices))
	assert.Equal(t, []string{"0", "1"}, cdiDeviceNames(2, ""))
	assert.Equal(t, []string{"GPU-aaa", "GPU-bbb"}, cdiDeviceNames(0, "GPU-aaa, GPU-bbb"))
}
