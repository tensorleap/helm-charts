package docker

import (
	"context"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const tlsChildEnv = "TL_TEST_DOCKER_HOST_TLS_CHILD"

// A DOCKER_HOST that only takes TLS, as `minikube docker-env` sets up, is
// checked with the user's DOCKER_TLS_VERIFY and DOCKER_CERT_PATH. Docker reads
// those when the process starts, so the check runs in a child process.
func TestDetectUsesTheTLSSettingsOfDockerHost(t *testing.T) {
	if os.Getenv(tlsChildEnv) != "" {
		ResetEngine()
		t.Cleanup(ResetEngine)
		host := os.Getenv(DOCKER_HOST_ENV)
		choice, err := Detect(context.Background(), "")
		if err != nil {
			t.Fatalf("Detect: %v", err)
		}
		if choice != (Choice{Engine: EngineDocker, Host: host}) {
			t.Fatalf("Detect = %+v, want Docker at %s", choice, host)
		}
		return
	}

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Api-Version", "1.43")
		if strings.HasSuffix(r.URL.Path, "/version") {
			_, _ = fmt.Fprint(w, `{"Version":"24.0.0","ApiVersion":"1.43","Components":[{"Name":"Engine"}]}`)
		}
	}))
	defer srv.Close()
	certs := t.TempDir()
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	if err := os.WriteFile(filepath.Join(certs, "ca.pem"), ca, 0o600); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(os.Args[0], "-test.run=^TestDetectUsesTheTLSSettingsOfDockerHost$")
	cmd.Env = append(os.Environ(),
		tlsChildEnv+"=1",
		DOCKER_HOST_ENV+"=tcp://"+srv.Listener.Addr().String(),
		DOCKER_SOCK_ENV+"=",
		"DOCKER_TLS_VERIFY=1",
		"DOCKER_CERT_PATH="+certs,
		"DOCKER_CONFIG="+t.TempDir(),
		"DOCKER_CONTEXT=",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}
