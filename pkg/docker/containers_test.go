package docker

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/docker/docker/client"
)

// Podman 4's Docker API has no container update: the CPU limit goes through podman update's endpoint.
func TestSetPodmanContainerCPUs(t *testing.T) {
	var gotPath string
	var gotBody map[string]map[string]int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()
	cli, err := client.NewClientWithOpts(client.WithHost("tcp://"+srv.Listener.Addr().String()), client.WithHTTPClient(srv.Client()))
	if err != nil {
		t.Fatal(err)
	}
	if err := setPodmanContainerCPUs(context.Background(), cli, "k3d-tensorleap-server-0", 2); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/v4.0.0/libpod/containers/k3d-tensorleap-server-0/update" {
		t.Errorf("path = %s", gotPath)
	}
	if cpu := gotBody["cpu"]; cpu["quota"] != 200_000 || cpu["period"] != 100_000 {
		t.Errorf("cpu = %v, want quota 200000 per period 100000", cpu)
	}
}
