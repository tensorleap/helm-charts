package docker

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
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

// Podman caps a container at 2048 processes; a node running Tensorleap's jobs needs more.
// A node created on a prepared host has no limit, and a GPU node can't be updated.
func TestRemovePodmanPidsLimit(t *testing.T) {
	for name, tc := range map[string]struct {
		limit      string
		wantUpdate bool
	}{
		"podman's default limit": {limit: "2048", wantUpdate: true},
		"no limit":               {limit: "-1"},
		"limit not reported":     {limit: "null"},
	} {
		t.Run(name, func(t *testing.T) {
			var gotPath string
			var gotBody map[string]map[string]int64
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/json") {
					_, _ = w.Write([]byte(`{"Id":"abc","HostConfig":{"PidsLimit":` + tc.limit + `}}`))
					return
				}
				gotPath = r.URL.Path
				_ = json.NewDecoder(r.Body).Decode(&gotBody)
				w.WriteHeader(http.StatusCreated)
			}))
			defer srv.Close()
			cli, err := client.NewClientWithOpts(client.WithHost("tcp://"+srv.Listener.Addr().String()), client.WithHTTPClient(srv.Client()))
			if err != nil {
				t.Fatal(err)
			}
			if err := removePodmanPidsLimit(context.Background(), cli, "k3d-tensorleap-server-0"); err != nil {
				t.Fatal(err)
			}
			if !tc.wantUpdate {
				if gotPath != "" {
					t.Errorf("updated %s, want no update", gotPath)
				}
				return
			}
			if gotPath != "/v4.0.0/libpod/containers/k3d-tensorleap-server-0/update" {
				t.Errorf("path = %s", gotPath)
			}
			if limit, ok := gotBody["pids"]["limit"]; !ok || limit != -1 {
				t.Errorf("pids = %v, want limit -1", gotBody["pids"])
			}
		})
	}
}

// Docker's client sends rancher/x for docker.io/rancher/x; Podman 4 answers 201 to that without tagging.
func TestTagImageOnPodmanSendsTheFullName(t *testing.T) {
	var gotPath, gotRepo, gotTag string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotRepo, gotTag = r.URL.Path, r.URL.Query().Get("repo"), r.URL.Query().Get("tag")
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()
	cli, err := client.NewClientWithOpts(client.WithHost("tcp://"+srv.Listener.Addr().String()), client.WithHTTPClient(srv.Client()))
	if err != nil {
		t.Fatal(err)
	}
	SelectEngine(Choice{Engine: EnginePodman, Host: "tcp://" + srv.Listener.Addr().String()}, nil)
	t.Cleanup(ResetEngine)

	source := "public.ecr.aws/tensorleap/mirror/docker.io/rancher/mirrored-pause:3.6"
	if err := TagImage(context.Background(), cli, source, "rancher/mirrored-pause:3.6"); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/v4.0.0/libpod/images/"+source+"/tag" || gotRepo != "docker.io/rancher/mirrored-pause" || gotTag != "3.6" {
		t.Errorf("POST %s repo=%s tag=%s", gotPath, gotRepo, gotTag)
	}
}

// Public ECR answers bursts of anonymous pulls with "toomanyrequests", in the pull's stream.
func TestPullImageTriesAgain(t *testing.T) {
	prevDelay := retryDelay
	retryDelay = 0
	t.Cleanup(func() { retryDelay = prevDelay })
	pulls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/images/create") {
			if pulls++; pulls == 1 {
				_, _ = w.Write([]byte(`{"error":"toomanyrequests: Rate exceeded"}`))
				return
			}
			_, _ = w.Write([]byte(`{"status":"Downloaded newer image"}`))
		}
	}))
	t.Cleanup(srv.Close)
	SelectEngine(Choice{Engine: EngineDocker, Host: "tcp://" + strings.TrimPrefix(srv.URL, "http://")}, nil)
	t.Cleanup(ResetEngine)

	if err := PullImage(context.Background(), "public.ecr.aws/docker/library/alpine:3.18.3"); err != nil || pulls != 2 {
		t.Errorf("PullImage: %v after %d pulls", err, pulls)
	}
}
