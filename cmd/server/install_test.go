package server

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/spf13/cobra"
	"github.com/tensorleap/helm-charts/pkg/docker"
	"github.com/tensorleap/helm-charts/pkg/local"
	"github.com/tensorleap/helm-charts/pkg/log"
)

// G89: install, reinstall and upgrade check the container engine first, before they ask or touch
// anything; an engine that doesn't answer is advice, never a stop, but a wrong engine stops
func TestEngineCheckRunsFirst(t *testing.T) {
	log.DisableReporting() // no cloud report from a test
	commands := map[string]func() error{
		"install": func() error {
			_, err := RunInstallCmd(NewInstallCmd(), &InstallFlags{})
			return err
		},
		"reinstall": func() error {
			_, err := RunReinstallCmd(NewReinstallCmd(), &ReinstallFlags{}, false)
			return err
		},
		"upgrade": func() error {
			_, err := RunUpgradeCmd(&cobra.Command{}, &UpgradeFlags{})
			return err
		},
	}
	wrongEngine := errors.New("wrong engine")
	cases := map[string]struct {
		check   error
		wantErr error // nil: the command goes on past the check
	}{
		"engine not ready is advice": {check: docker.ErrNoEngine},
		"wrong engine stops":         {check: wrongEngine, wantErr: wrongEngine},
	}
	for name, run := range commands {
		for caseName, c := range cases {
			t.Run(name+"/"+caseName, func(t *testing.T) {
				dataDir := t.TempDir()
				t.Setenv(local.DATA_DIR_ENV_NAME, dataDir)
				// no mkdir: the step after the check, the data dir setup, fails
				t.Setenv("PATH", t.TempDir())
				t.Setenv("DISABLE_DOCKER_CHECKS", "")

				checked := false
				check := func() error {
					checked = true
					if entries, _ := os.ReadDir(dataDir); len(entries) != 0 {
						t.Errorf("the data dir was set up before the engine check: %v", entries)
					}
					return engineAdvice(c.check)
				}
				prevSelect, prevInstalled := checkContainerEngine, checkInstalledContainerEngine
				checkContainerEngine = func(context.Context, string) error { return check() }
				checkInstalledContainerEngine = func(context.Context) error { return check() }
				t.Cleanup(func() { checkContainerEngine, checkInstalledContainerEngine = prevSelect, prevInstalled })

				err := run()
				if !checked {
					t.Fatal("the engine check did not run")
				}
				if c.wantErr != nil {
					if !errors.Is(err, c.wantErr) {
						t.Fatalf("got %v, want the check's error %v", err, c.wantErr)
					}
					return
				}
				var notReady *docker.NotReadyError
				if err == nil || errors.As(err, &notReady) {
					t.Fatalf("the command must go on past the check (and fail later here, without mkdir); got %v", err)
				}
			})
		}
	}
}
