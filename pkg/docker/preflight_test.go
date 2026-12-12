package docker

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"syscall"
	"testing"

	"github.com/tensorleap/helm-charts/pkg/log"
)

func TestMain(m *testing.M) {
	log.DisableReporting() // no cloud reports from tests
	m.Run()
}

// G89: when the engine looks unusable the user gets one plain line, and the command goes on; a
// working engine prints nothing
func TestWarnIfNotReady(t *testing.T) {
	rawDaemonDown := errors.New("Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?")
	// what the client returns when the socket exists but this user may not open it
	rawNoPermission := fmt.Errorf("permission denied while trying to connect to the Docker daemon socket: %w", syscall.EACCES)

	cases := []struct {
		name    string
		engines map[string]fakeEngine
		want    error // nil: nothing printed
	}{
		{name: "docker works", engines: map[string]fakeEngine{"": {engine: EngineDocker}}},
		{name: "no engine", engines: map[string]fakeEngine{}, want: ErrNoEngine},
		{name: "docker not usable by this user", engines: map[string]fakeEngine{"": {err: rawNoPermission}}, want: ErrDockerNoPermission},
		{name: "podman socket not usable by this user", engines: map[string]fakeEngine{
			"":         {err: rawDaemonDown},
			podmanHost: {err: rawNoPermission},
		}, want: ErrPodmanNoPermission},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("DISABLE_DOCKER_CHECKS", "")
			stubEngines(t, c.engines)
			var printed []string
			prevWarn := warn
			warn = func(line string) { printed = append(printed, line) }
			t.Cleanup(func() { warn = prevWarn })

			warned := WarnIfNotReady(context.Background())
			if c.want == nil {
				if warned || len(printed) != 0 {
					t.Fatalf("a working engine printed %q", printed)
				}
				return
			}
			if !warned || len(printed) != 1 || printed[0] != c.want.Error() {
				t.Fatalf("printed %q, want the one line %q", printed, c.want.Error())
			}
			if strings.Contains(printed[0], "\n") || strings.Contains(printed[0], "Cannot connect") {
				t.Errorf("want one line without the raw error, got %q", printed[0])
			}
		})
	}
}

func TestCheckReadySkippedWhenDockerChecksAreDisabled(t *testing.T) {
	t.Setenv("DISABLE_DOCKER_CHECKS", "true")
	stubEngines(t, map[string]fakeEngine{})
	if err := CheckReady(context.Background()); err != nil {
		t.Fatalf("CheckReady with DISABLE_DOCKER_CHECKS=true = %v, want nil", err)
	}
}
