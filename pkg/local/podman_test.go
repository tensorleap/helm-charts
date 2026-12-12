package local

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

// stubPodmanHost makes host files live under a temp dir and records systemctl calls.
func stubPodmanHost(t *testing.T, podmanInstalled bool) (root string, systemctl *[][]string) {
	t.Helper()
	root = t.TempDir()
	calls := [][]string{}
	prev := []any{lookPodman, writeRootFile, runSystemctl, podmanGOOS, hostRoot, createSharedGroup, podmanSocketActive}
	socketActive := false
	lookPodman = func() (string, error) {
		if !podmanInstalled {
			return "", errors.New("not found")
		}
		return "/usr/bin/podman", nil
	}
	writeRootFile = func(path, content string) error {
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return err
		}
		return os.WriteFile(full, []byte(content), 0o644)
	}
	runSystemctl = func(args ...string) error {
		calls = append(calls, args)
		if slices.Equal(args, []string{"enable", "--now", "podman.socket"}) {
			socketActive = true
		}
		return nil
	}
	podmanSocketActive = func() bool { return socketActive }
	podmanGOOS, hostRoot = "linux", root
	createSharedGroup = func() (int, error) { return 990, nil }
	t.Cleanup(func() {
		lookPodman = prev[0].(func() (string, error))
		writeRootFile = prev[1].(func(string, string) error)
		runSystemctl = prev[2].(func(...string) error)
		podmanGOOS, hostRoot = prev[3].(string), prev[4].(string)
		createSharedGroup = prev[5].(func() (int, error))
		podmanSocketActive = prev[6].(func() bool)
	})
	return root, &calls
}

func TestPreparePodmanHost(t *testing.T) {
	t.Run("without podman it does nothing", func(t *testing.T) {
		root, calls := stubPodmanHost(t, false)
		if err := PreparePodmanHost(5699); err != nil {
			t.Fatal(err)
		}
		if entries, _ := os.ReadDir(root); len(entries) != 0 || len(*calls) != 0 {
			t.Fatalf("wrote %v, ran systemctl %v", entries, *calls)
		}
	})

	t.Run("writes the files once, then needs no root", func(t *testing.T) {
		root, calls := stubPodmanHost(t, true)
		if err := PreparePodmanHost(5699); err != nil {
			t.Fatal(err)
		}
		socket, err := os.ReadFile(filepath.Join(root, PODMAN_SOCKET_DROPIN))
		if err != nil || !strings.Contains(string(socket), "SocketGroup="+SHARED_GROUP_NAME) || !strings.Contains(string(socket), "SocketMode=0660") ||
			!strings.Contains(string(socket), "ExecStartPost=/usr/bin/chmod 0750 /run/podman") {
			t.Errorf("socket drop-in = %q, %v", socket, err)
		}
		if ok, _ := PodmanRegistryIsInsecure(5699); !ok {
			t.Error("the cluster's registry is not insecure for Podman")
		}
		unit, err := os.ReadFile(filepath.Join(root, PODMAN_RESTART_UNIT))
		if err != nil || !strings.Contains(string(unit), "ExecStart=/usr/bin/podman start --all --filter label=k3d.cluster=tensorleap") ||
			!strings.Contains(string(unit), "--filter label="+PODMAN_CPUS_LABEL) || !strings.Contains(string(unit), "update --cpus $$cpus $$id") || !strings.Contains(string(unit), "ExecStartPre=-/bin/sh") {
			t.Errorf("restart unit = %q, %v", unit, err)
		}
		// Podman 4's journald log reader can fail, and k3d reads the node's logs to see it start
		var conf struct {
			Containers struct{ Log_driver string }
			Engine     struct{ Events_logger string }
		}
		if _, err := toml.DecodeFile(filepath.Join(root, PODMAN_SERVICE_CONTAINERS_CONF), &conf); err != nil ||
			conf.Containers.Log_driver != "k8s-file" || conf.Engine.Events_logger != "file" {
			t.Errorf("API service containers.conf: %+v, %v", conf, err)
		}
		service, err := os.ReadFile(filepath.Join(root, PODMAN_SERVICE_DROPIN))
		if err != nil || !strings.Contains(string(service), "Environment=CONTAINERS_CONF_OVERRIDE="+PODMAN_SERVICE_CONTAINERS_CONF) ||
			!strings.Contains(string(service), `Environment="TMPDIR=/var/lib/containers/storage/tmp"`) {
			t.Errorf("service drop-in = %q, %v", service, err)
		}
		for _, want := range [][]string{{"daemon-reload"}, {"enable", "--now", "podman.socket"}, {"restart", "podman.socket"}, {"try-restart", "podman.service"}, {"enable", PODMAN_RESTART_UNIT_NAME}} {
			if !slices.ContainsFunc(*calls, func(c []string) bool { return slices.Equal(c, want) }) {
				t.Errorf("systemctl %v not run; ran %v", want, *calls)
			}
		}

		*calls = nil
		writeRootFile = func(path, _ string) error { t.Errorf("rewrote %s with nothing changed", path); return nil }
		if err := PreparePodmanHost(5699); err != nil {
			t.Fatal(err)
		}
		if len(*calls) != 0 {
			t.Errorf("ran systemctl %v with nothing changed", *calls)
		}

		// an admin stopped the socket: start it again, rewriting nothing
		podmanSocketActive = func() bool { return false }
		if err := PreparePodmanHost(5699); err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(*calls, func(c []string) bool { return slices.Equal(c, []string{"enable", "--now", "podman.socket"}) }) {
			t.Errorf("socket not started; ran systemctl %v", *calls)
		}
	})
}

func TestPodmanRegistryIsInsecure(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		want  bool
	}{
		{name: "nothing configured", want: false},
		{name: "our drop-in", files: map[string]string{PODMAN_REGISTRIES_DROPIN: podmanRegistriesFile(5699).content}, want: true},
		{name: "drop-in for another port", files: map[string]string{PODMAN_REGISTRIES_DROPIN: podmanRegistriesFile(5000).content}, want: false},
		{name: "admin's v1 list", files: map[string]string{podmanRegistriesConf: "[registries.insecure]\nregistries = ['127.0.0.1:5699']\n"}, want: true},
		{name: "later drop-in turns it off", files: map[string]string{
			PODMAN_REGISTRIES_DROPIN:                       podmanRegistriesFile(5699).content,
			podmanRegistriesConfDir + "/zz-hardening.conf": "[[registry]]\nlocation = \"127.0.0.1:5699\"\ninsecure = false\n",
		}, want: false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root, _ := stubPodmanHost(t, true)
			for path, content := range c.files {
				full := filepath.Join(root, path)
				if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			got, err := PodmanRegistryIsInsecure(5699)
			if err != nil || got != c.want {
				t.Fatalf("PodmanRegistryIsInsecure = %v, %v; want %v", got, err, c.want)
			}
		})
	}
}

func TestEnsurePodmanInsecureRegistry(t *testing.T) {
	root, calls := stubPodmanHost(t, true)
	if err := EnsurePodmanInsecureRegistry(5699); err != nil {
		t.Fatal(err)
	}
	if ok, _ := PodmanRegistryIsInsecure(5699); !ok {
		t.Fatalf("127.0.0.1:5699 still not insecure; files under %s", root)
	}
	if !slices.ContainsFunc(*calls, func(c []string) bool { return slices.Equal(c, []string{"try-restart", "podman.service"}) }) {
		t.Errorf("Podman was not restarted to read the new setting; ran %v", *calls)
	}
}

func TestPodmanTmpDir(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{name: "no storage.conf", want: "/var/lib/containers/storage/tmp"},
		{name: "the admin's graphroot", files: map[string]string{
			"/etc/containers/storage.conf":       "[storage]\ndriver = \"overlay\"\ngraphroot = \"/mnt/containers\"\n",
			"/usr/share/containers/storage.conf": "[storage]\ngraphroot = \"/var/lib/containers/storage\"\n"}, want: "/mnt/containers/tmp"},
		{name: "the distribution's graphroot", files: map[string]string{
			"/usr/share/containers/storage.conf": "[storage]\ngraphroot = \"/data/containers/\"\n"}, want: "/data/containers/tmp"},
		{name: "unreadable storage.conf", files: map[string]string{"/etc/containers/storage.conf": "not toml ["}, want: "/var/lib/containers/storage/tmp"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root, _ := stubPodmanHost(t, true)
			for path, content := range c.files {
				full := filepath.Join(root, path)
				if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if got := PodmanTmpDir(); got != c.want {
				t.Errorf("PodmanTmpDir() = %q, want %q", got, c.want)
			}
		})
	}
}

func TestHasNvidiaCDISpec(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		want  bool
	}{
		{name: "no spec"},
		{name: "nvidia-ctk cdi generate", files: map[string]string{"/etc/cdi/nvidia.yaml": "cdiVersion: 0.7.0\nkind: nvidia.com/gpu\n"}, want: true},
		{name: "nvidia-cdi-refresh", files: map[string]string{"/var/run/cdi/nvidia.json": `{"kind":"nvidia.com/gpu"}`}, want: true},
		{name: "another vendor", files: map[string]string{"/etc/cdi/intel.yaml": "kind: intel.com/gpu\n"}},
		{name: "not a spec", files: map[string]string{"/etc/cdi/nvidia.yaml.bak": "kind: nvidia.com/gpu\n"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root, _ := stubPodmanHost(t, true)
			for path, content := range c.files {
				full := filepath.Join(root, path)
				if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if got := HasNvidiaCDISpec(); got != c.want {
				t.Errorf("HasNvidiaCDISpec() = %v, want %v", got, c.want)
			}
		})
	}
}
