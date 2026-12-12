package local

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/tensorleap/helm-charts/pkg/log"
)

// Files the host needs to run Tensorleap on rootful Podman. Docker needs none
// of them: its daemon has a docker group, restarts containers at boot, keeps
// image loads off /tmp, and lets 127.0.0.1 registries use plain HTTP.
const (
	// podman.socket is root:root 0660 by default: let the tensorleap group use it.
	PODMAN_SOCKET_DROPIN = "/etc/systemd/system/podman.socket.d/tensorleap.conf"
	// podman.service buffers image loads and saves in TMPDIR: whole archives, as big as the images.
	PODMAN_SERVICE_DROPIN = "/etc/systemd/system/podman.service.d/tensorleap.conf"
	// Podman has no daemon to bring k3d's unless-stopped containers back after a reboot.
	PODMAN_RESTART_UNIT_NAME = "tensorleap-podman-restart.service"
	PODMAN_RESTART_UNIT      = "/etc/systemd/system/" + PODMAN_RESTART_UNIT_NAME
	// The API service keeps container logs and events in files, like Docker,
	// instead of journald: Podman 4's journald reader can fail ("unable to open a
	// handle to the library"), which ends the log stream k3d reads to see the node
	// start, and k3s floods the journal. The podman command keeps the host's settings.
	PODMAN_SERVICE_CONTAINERS_CONF = "/etc/containers/tensorleap-api-service.conf"
	// The airgap install pushes into the cluster's Zot over plain HTTP.
	PODMAN_REGISTRIES_DROPIN = "/etc/containers/registries.conf.d/tensorleap.conf"

	podmanRegistriesConf    = "/etc/containers/registries.conf"
	podmanRegistriesConfDir = "/etc/containers/registries.conf.d"
	podmanClusterLabel      = "k3d.cluster=tensorleap"
	// PODMAN_CPUS_LABEL on a cluster container holds its --cpu-limit: Podman 4
	// forgets an updated limit when the container restarts, so the restart unit
	// applies it again.
	PODMAN_CPUS_LABEL = "tensorleap_cpus"
	podmanSocketDir   = "/run/podman"
	// NVIDIA_CDI_KIND names NVIDIA GPUs in the CDI spec nvidia-ctk writes.
	NVIDIA_CDI_KIND = "nvidia.com/gpu"
	// PODMAN_DEFAULT_GRAPH_ROOT is rootful Podman's image store when storage.conf sets none.
	PODMAN_DEFAULT_GRAPH_ROOT = "/var/lib/containers/storage"
)

// hostFile is one root-owned file and the content it must have.
type hostFile struct {
	path    string
	content string
}

func podmanHostFiles(podmanPath, tmpDir string) []hostFile {
	return []hostFile{
		{PODMAN_SOCKET_DROPIN, "# Written by Tensorleap: lets the " + SHARED_GROUP_NAME + " group use Podman's API.\n" +
			"[Socket]\nSocketGroup=" + SHARED_GROUP_NAME + "\nSocketMode=0660\n" +
			// Podman's tmpfiles rule makes the socket's directory root-only (0700) at every boot
			"ExecStartPost=/usr/bin/chgrp " + SHARED_GROUP_NAME + " " + podmanSocketDir + "\n" +
			"ExecStartPost=/usr/bin/chmod 0750 " + podmanSocketDir + "\n"},
		{PODMAN_SERVICE_CONTAINERS_CONF, "# Written by Tensorleap: used only by the Podman API service (podman.service).\n" +
			"[containers]\nlog_driver = \"k8s-file\"\nlog_size_max = 104857600\n" +
			// a k3s node running Tensorleap's jobs starts more than Podman's default 2048 processes
			"pids_limit = 0\n\n" +
			"[engine]\nevents_logger = \"file\"\n"},
		{PODMAN_SERVICE_DROPIN, "# Written by Tensorleap: image loads and saves buffer whole archives in TMPDIR;\n" +
			"# keep them on the disk that holds Podman's images, not a small /tmp or root disk.\n" +
			"[Service]\nEnvironment=\"TMPDIR=" + tmpDir + "\"\n" +
			"ExecStartPre=/usr/bin/mkdir -p \"" + tmpDir + "\"\n" +
			"Environment=CONTAINERS_CONF_OVERRIDE=" + PODMAN_SERVICE_CONTAINERS_CONF + "\n"},
		{PODMAN_RESTART_UNIT, "# Written by Tensorleap: Podman has no daemon to restart the cluster after a reboot.\n" +
			"[Unit]\nDescription=Start Tensorleap's Podman containers\n" +
			"Wants=network-online.target\nAfter=network-online.target podman.socket\n\n" +
			"[Service]\nType=oneshot\nRemainAfterExit=yes\n" +
			// Docker creates a missing bind-mount source (e.g. a dataset under /tmp after a reboot); Podman refuses to start
			"ExecStartPre=-/bin/sh -c \"" + podmanPath + " ps -a -q --filter label=" + podmanClusterLabel + " | while read id; do " +
			podmanPath + " inspect --format '{{range .Mounts}}{{if eq .Type `bind`}}{{println .Source}}{{end}}{{end}}' $$id; done | " +
			"while read -r dir; do [ -e \\\"$$dir\\\" ] || mkdir -p \\\"$$dir\\\"; done\"\n" +
			"ExecStart=" + podmanPath + " start --all --filter label=" + podmanClusterLabel + "\n" +
			// systemd turns $$ into $; the Go template's raw string needs no quotes inside sh's
			"ExecStartPost=-/bin/sh -c \"" + podmanPath + " ps --filter label=" + podmanClusterLabel + " --filter label=" + PODMAN_CPUS_LABEL +
			" --format '{{.ID}} {{index .Labels `" + PODMAN_CPUS_LABEL + "`}}' | while read id cpus; do " +
			podmanPath + " update --cpus $$cpus $$id; done\"\n\n" +
			"[Install]\nWantedBy=multi-user.target\n"},
	}
}

func podmanRegistriesFile(registryPort uint) hostFile {
	return hostFile{PODMAN_REGISTRIES_DROPIN, "# Written by Tensorleap: the cluster's local registry serves plain HTTP.\n" +
		"[[registry]]\nlocation = \"" + localRegistry(registryPort) + "\"\ninsecure = true\n"}
}

func localRegistry(registryPort uint) string {
	return "127.0.0.1:" + strconv.FormatUint(uint64(registryPort), 10)
}

// Swapped in tests.
var (
	createSharedGroup = ensureSharedGroupExists
	lookPodman        = func() (string, error) { return exec.LookPath("podman") }
	writeRootFile     = writeFileAsRoot
	runSystemctl      = func(args ...string) error { return runAsRoot(append([]string{"systemctl"}, args...)...) }
	// podmanSocketActive needs no root: an install after prepare must not ask for sudo
	podmanSocketActive = func() bool { return exec.Command("systemctl", "is-active", "--quiet", "podman.socket").Run() == nil }
	podmanGOOS         = runtime.GOOS
	hostRoot           = "" // tests read host files under a temp dir
)

// PreparePodmanHost sets up a Linux host for Tensorleap on rootful Podman: the
// tensorleap group may use Podman's socket, image loads buffer next to its images,
// the cluster starts again after a reboot, and Podman may push to the
// cluster's registry at 127.0.0.1:registryPort. It does nothing without Podman, and
// runs as root only for files that are missing or stale, so an install after
// `sudo leap server prepare` needs no sudo. A reboot also restarts a cluster
// that `leap server stop` stopped.
func PreparePodmanHost(registryPort uint) error {
	if podmanGOOS != "linux" {
		return nil
	}
	podmanPath, err := lookPodman()
	if err != nil {
		return nil
	}
	// the socket drop-in names the group; systemd won't start the socket without it
	if _, err := createSharedGroup(); err != nil {
		return err
	}
	changed := map[string]bool{}
	for _, f := range podmanHostFiles(podmanPath, PodmanTmpDir()) {
		wrote, err := ensureRootFile(f)
		if err != nil {
			return err
		}
		changed[f.path] = wrote
	}
	if insecure, _ := PodmanRegistryIsInsecure(registryPort); !insecure {
		if _, err := ensureRootFile(podmanRegistriesFile(registryPort)); err != nil {
			return err
		}
		// a running Podman service reads it on its next start
		changed[PODMAN_SERVICE_DROPIN] = true
	}
	if changed[PODMAN_SERVICE_CONTAINERS_CONF] {
		changed[PODMAN_SERVICE_DROPIN] = true
	}
	// Podman installs with its socket off; an admin may also have stopped it
	if !changed[PODMAN_SOCKET_DROPIN] && !changed[PODMAN_SERVICE_DROPIN] && !changed[PODMAN_RESTART_UNIT] && podmanSocketActive() {
		return nil
	}
	steps := [][]string{{"daemon-reload"}, {"enable", "--now", "podman.socket"}}
	if changed[PODMAN_SOCKET_DROPIN] {
		// the running socket keeps its old group until restarted; containers are unaffected
		steps = append(steps, []string{"restart", "podman.socket"})
	}
	if changed[PODMAN_SERVICE_DROPIN] {
		steps = append(steps, []string{"try-restart", "podman.service"})
	}
	steps = append(steps, []string{"enable", PODMAN_RESTART_UNIT_NAME})
	for _, step := range steps {
		if err := runSystemctl(step...); err != nil {
			return fmt.Errorf("preparing Podman: systemctl %v: %w", step, err)
		}
	}
	return nil
}

// EnsurePodmanInsecureRegistry lets Podman push to the cluster's registry at
// 127.0.0.1:registryPort over plain HTTP, as Docker does for 127.0.0.1 by
// itself. It leaves an admin's own registries.conf entry alone.
func EnsurePodmanInsecureRegistry(registryPort uint) error {
	ok, err := PodmanRegistryIsInsecure(registryPort)
	if err != nil {
		log.Warnf("Could not read Podman's registry settings: %v", err)
	}
	if ok {
		return nil
	}
	log.Printf("Allowing Podman to push to the local registry %s (you may be asked to enter the root user password)", localRegistry(registryPort))
	if _, err := ensureRootFile(podmanRegistriesFile(registryPort)); err != nil {
		return err
	}
	// a running Podman service may hold the old settings
	if err := runSystemctl("try-restart", "podman.service"); err != nil {
		return fmt.Errorf("restarting Podman to read %s: %w", PODMAN_REGISTRIES_DROPIN, err)
	}
	return nil
}

// registriesConf is the part of registries.conf (v1 and v2) that says which
// registries may use plain HTTP.
type registriesConf struct {
	Registry []struct {
		Location string `toml:"location"`
		Prefix   string `toml:"prefix"`
		Insecure bool   `toml:"insecure"`
	} `toml:"registry"`
	Registries struct {
		Insecure struct {
			Registries []string `toml:"registries"`
		} `toml:"insecure"`
	} `toml:"registries"`
}

// PodmanRegistryIsInsecure reports whether Podman's registries.conf (and its
// .d directory) lets 127.0.0.1:registryPort use plain HTTP.
func PodmanRegistryIsInsecure(registryPort uint) (bool, error) {
	want := localRegistry(registryPort)
	files := []string{filepath.Join(hostRoot, podmanRegistriesConf)}
	dropins, err := filepath.Glob(filepath.Join(hostRoot, podmanRegistriesConfDir, "*.conf"))
	if err != nil {
		return false, err
	}
	sort.Strings(dropins)
	files = append(files, dropins...)

	// later files override earlier ones, entry by entry
	insecure := map[string]bool{}
	var errs []error
	for _, path := range files {
		b, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		var conf registriesConf
		if err := toml.Unmarshal(b, &conf); err != nil {
			errs = append(errs, fmt.Errorf("parsing %s: %w", path, err))
			continue
		}
		for _, r := range conf.Registry {
			location := r.Location
			if r.Prefix != "" {
				location = r.Prefix
			}
			insecure[location] = r.Insecure
		}
		for _, r := range conf.Registries.Insecure.Registries {
			insecure[r] = true
		}
	}
	return insecure[want], errors.Join(errs...)
}

// ensureRootFile writes f as root when its content differs, and reports
// whether it wrote.
func ensureRootFile(f hostFile) (bool, error) {
	if got, err := os.ReadFile(filepath.Join(hostRoot, f.path)); err == nil && string(got) == f.content {
		return false, nil
	}
	if err := writeRootFile(f.path, f.content); err != nil {
		return false, fmt.Errorf("writing %s: %w", f.path, err)
	}
	return true, nil
}

// writeFileAsRoot writes content to path (mode 0644, parents created) as root.
func writeFileAsRoot(path, content string) error {
	tmp, err := os.CreateTemp("", "tensorleap-host-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.WriteString(content); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return runAsRoot("install", "-D", "-m", "0644", tmp.Name(), path)
}

// PodmanTmpDir is where rootful Podman's API service buffers image archives:
// the tmp directory of its image store, as image_copy_tmp_dir = "storage" uses.
func PodmanTmpDir() string {
	return filepath.Join(podmanGraphRoot(), "tmp")
}

// podmanGraphRoot is rootful Podman's image store, from storage.conf.
func podmanGraphRoot() string {
	for _, path := range []string{"/etc/containers/storage.conf", "/usr/share/containers/storage.conf"} {
		var conf struct {
			Storage struct {
				Graphroot string `toml:"graphroot"`
			} `toml:"storage"`
		}
		if _, err := toml.DecodeFile(filepath.Join(hostRoot, path), &conf); err != nil {
			continue
		}
		if root := conf.Storage.Graphroot; root != "" && filepath.IsAbs(root) {
			return filepath.Clean(root)
		}
	}
	return PODMAN_DEFAULT_GRAPH_ROOT
}

// HasNvidiaCDISpec says whether a CDI spec names NVIDIA GPUs, which Podman
// needs to give a container a GPU: nvidia-ctk writes it (nvidia-ctk cdi
// generate, or the toolkit's nvidia-cdi-refresh service).
func HasNvidiaCDISpec() bool {
	for _, dir := range []string{"/etc/cdi", "/var/run/cdi"} {
		specs, _ := filepath.Glob(filepath.Join(hostRoot, dir, "*"))
		for _, spec := range specs {
			if ext := filepath.Ext(spec); ext != ".yaml" && ext != ".json" {
				continue
			}
			content, err := os.ReadFile(spec)
			if err == nil && strings.Contains(string(content), NVIDIA_CDI_KIND) {
				return true
			}
		}
	}
	return false
}
