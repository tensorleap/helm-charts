package server

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/tensorleap/helm-charts/pkg/docker"
	"github.com/tensorleap/helm-charts/pkg/local"
)

// The engine is saved in params.yaml next to the other settings, and read back by pkg/docker
// (which can't import this package) from the same file.
func TestEngineChoiceIsSavedWithTheInstall(t *testing.T) {
	t.Setenv(local.DATA_DIR_ENV_NAME, t.TempDir())
	require.NoError(t, os.MkdirAll(filepath.Dir(local.GetInstallationParamsPath()), 0o755))
	params := &InstallationParams{RegistryPort: 5699, Choice: docker.Choice{Engine: docker.EnginePodman, Host: "unix:///run/podman/podman.sock"}}
	require.NoError(t, params.Save())

	loaded, err := LoadInstallationParamsFromPrevious()
	require.NoError(t, err)
	assert.Equal(t, params.Choice, loaded.Choice)

	saved, found, err := docker.LoadSavedChoice()
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, params.Choice, saved)

	// an install from before Podman support has no engine saved: Docker
	require.NoError(t, (&InstallationParams{RegistryPort: 5699}).Save())
	saved, _, err = docker.LoadSavedChoice()
	require.NoError(t, err)
	assert.Equal(t, docker.Choice{Engine: docker.EngineDocker}, saved)
}

func TestSelectContainerEngine(t *testing.T) {
	podman := docker.Choice{Engine: docker.EnginePodman, Host: "unix:///run/podman/podman.sock"}
	dockerDefault := docker.Choice{Engine: docker.EngineDocker}
	cases := []struct {
		name         string
		requested    string
		saved        *docker.Choice
		savedHasNode bool
		detected     docker.Choice
		wantUsed     docker.Choice
		wantDetectOf docker.Engine
		wantErr      error
	}{
		{name: "new install detects", detected: dockerDefault, wantUsed: dockerDefault},
		{name: "new install with the flag", requested: "podman", detected: podman, wantUsed: podman, wantDetectOf: docker.EnginePodman},
		{name: "existing install keeps its engine", saved: &podman, wantUsed: podman},
		{name: "flag matching the install", requested: "podman", saved: &podman, wantUsed: podman},
		{name: "flag moving an install that is still there", requested: "podman", saved: &dockerDefault, savedHasNode: true, wantErr: ErrEngineInUse},
		{name: "flag moving an uninstalled install", requested: "podman", saved: &dockerDefault, detected: podman, wantUsed: podman, wantDetectOf: docker.EnginePodman},
		{name: "unknown flag value", requested: "lxc", wantErr: errors.New("unknown container runtime")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var used docker.Choice
			var detectedFor docker.Engine
			stubEngineSelection(t,
				func() (docker.Choice, bool, error) {
					if c.saved == nil {
						return docker.Choice{}, false, nil
					}
					return *c.saved, true, nil
				},
				func(_ context.Context, saved docker.Choice) error { used = saved; return nil },
				func(_ context.Context, requested docker.Engine) (docker.Choice, error) {
					detectedFor = requested
					return c.detected, nil
				},
				func(choice docker.Choice, err error) { used = choice },
				func(context.Context, docker.Choice) (bool, error) { return c.savedHasNode, nil },
			)
			err := SelectContainerEngine(context.Background(), c.requested)
			if c.wantErr != nil {
				require.Error(t, err)
				if !errors.Is(err, c.wantErr) {
					assert.Contains(t, err.Error(), c.wantErr.Error())
				}
				return
			}
			require.NoError(t, err)
			assert.Equal(t, c.wantUsed, used)
			assert.Equal(t, c.wantDetectOf, detectedFor)
		})
	}
}

func stubEngineSelection(t *testing.T,
	load func() (docker.Choice, bool, error),
	useSaved func(context.Context, docker.Choice) error,
	detect func(context.Context, docker.Engine) (docker.Choice, error),
	sel func(docker.Choice, error),
	hasNode func(context.Context, docker.Choice) (bool, error),
) {
	t.Helper()
	prev := []any{loadSavedEngine, useSavedEngine, detectEngine, selectEngine, engineHasNode}
	loadSavedEngine, useSavedEngine, detectEngine, selectEngine, engineHasNode = load, useSaved, detect, sel, hasNode
	t.Cleanup(func() {
		loadSavedEngine = prev[0].(func() (docker.Choice, bool, error))
		useSavedEngine = prev[1].(func(context.Context, docker.Choice) error)
		detectEngine = prev[2].(func(context.Context, docker.Engine) (docker.Choice, error))
		selectEngine = prev[3].(func(docker.Choice, error))
		engineHasNode = prev[4].(func(context.Context, docker.Choice) (bool, error))
	})
}

// Until M0 decides GPU on Podman, a Podman install is CPU: GPU flags are refused, nothing is asked.
func TestInitUseGPUOnPodman(t *testing.T) {
	docker.SelectEngine(docker.Choice{Engine: docker.EnginePodman, Host: "unix:///run/podman/podman.sock"}, nil)
	t.Cleanup(func() { docker.ResetEngine() })
	stubPromptEnv(t, testGpus, nil, false, false)
	t.Setenv(EXPERIMENTAL_PODMAN_GPU_ENV, "")

	var gpus uint
	var devices string
	require.NoError(t, InitUseGPU(&gpus, &devices, false, &InstallationParams{Gpus: 2}))
	assert.Equal(t, uint(0), gpus)
	assert.Empty(t, devices)

	gpus = 1
	assert.ErrorIs(t, InitUseGPU(&gpus, &devices, false, nil), ErrPodmanGpu)
}

// A fresh Podman host: this user may not open root's socket until the tensorleap group has it.
func TestWithPodmanAccess(t *testing.T) {
	prevPrep, prevGroup := preparePodmanHost, activateSharedGroup
	t.Cleanup(func() { preparePodmanHost, activateSharedGroup = prevPrep, prevGroup })

	t.Run("repairs and retries", func(t *testing.T) {
		prepared, activated, tries := false, false, 0
		preparePodmanHost = func(uint) error { prepared = true; return nil }
		activateSharedGroup = func() error { activated = true; return nil }
		err := withPodmanAccess(func() error {
			tries++
			if tries == 1 {
				return docker.ErrPodmanNoPermission
			}
			return nil
		})
		require.NoError(t, err)
		assert.True(t, prepared && activated)
		assert.Equal(t, 2, tries)
	})

	t.Run("starts a socket that is off", func(t *testing.T) {
		prepared, tries := false, 0
		preparePodmanHost = func(uint) error { prepared = true; return nil }
		activateSharedGroup = func() error { return nil }
		err := withPodmanAccess(func() error {
			if tries++; tries == 1 {
				return docker.ErrPodmanNotRunning
			}
			return nil
		})
		require.NoError(t, err)
		assert.True(t, prepared)
	})

	t.Run("other errors are not repaired", func(t *testing.T) {
		preparePodmanHost = func(uint) error { t.Error("prepared the host for a non-permission error"); return nil }
		assert.ErrorIs(t, withPodmanAccess(func() error { return docker.ErrNoEngine }), docker.ErrNoEngine)
	})

	t.Run("a failed repair reports the original problem", func(t *testing.T) {
		preparePodmanHost = func(uint) error { return errors.New("no sudo") }
		assert.ErrorIs(t, withPodmanAccess(func() error { return docker.ErrPodmanNoPermission }), docker.ErrPodmanNoPermission)
	})
}

// A newer leap may change Podman's root-owned files; a user without sudo keeps
// installing while Podman works for them.
func TestPrepareEngineHostWithoutSudo(t *testing.T) {
	prevPrep := preparePodmanHost
	t.Cleanup(func() { preparePodmanHost = prevPrep; docker.ResetEngine() })
	prepared := false
	preparePodmanHost = func(uint) error { prepared = true; return local.ErrSudoNeedsTerminal }
	docker.SelectEngine(docker.Choice{Engine: docker.EnginePodman, Host: "unix:///run/podman/podman.sock"}, nil)
	PrepareEngineHost()
	assert.True(t, prepared)
}
