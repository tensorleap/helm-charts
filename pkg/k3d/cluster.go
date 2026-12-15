package k3d

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	cliutil "github.com/k3d-io/k3d/v5/cmd/util"
	k3dCluster "github.com/k3d-io/k3d/v5/pkg/client"
	"github.com/k3d-io/k3d/v5/pkg/config"
	k3dConfTypes "github.com/k3d-io/k3d/v5/pkg/config/types"
	conf "github.com/k3d-io/k3d/v5/pkg/config/v1alpha5"
	"github.com/k3d-io/k3d/v5/pkg/runtimes"
	k3d "github.com/k3d-io/k3d/v5/pkg/types"
	"github.com/tensorleap/helm-charts/pkg/docker"
	"github.com/tensorleap/helm-charts/pkg/local"
	"github.com/tensorleap/helm-charts/pkg/log"
	"github.com/tensorleap/helm-charts/pkg/server/manifest"
)

type Cluster = k3d.Cluster

const CLUSTER_NAME = "tensorleap"
const CONTAINERD_VOLUME_NAME = "tensorleap-containerd-volume"
const STORAGE_EVICTION_THRESHOLD_GB int64 = 30
const ESTIMATED_INSTALLATION_SIZE_GB int64 = 30

// K3S_IPTABLES_MODE_ENV picks k3s's iptables mode (legacy or nft) over its detection.
const K3S_IPTABLES_MODE_ENV = "IPTABLES_MODE"
const INSTALLATION_STORAGE_BUFFER_GB int64 = 5
const INSTALLATION_STORAGE_REQUIRED_GB = ESTIMATED_INSTALLATION_SIZE_GB + STORAGE_EVICTION_THRESHOLD_GB + INSTALLATION_STORAGE_BUFFER_GB

// ZotInternalPort is the Zot registry's container/hostPort inside the k3s node.
// containerd uses this via 127.0.0.1 to reach the registry. This is distinct from
// the Docker-host-mapped port (RegistryPort, default 5699) used for external access.
const ZotInternalPort = 5000

func GetCluster(ctx context.Context) (*Cluster, error) {
	if err := docker.EnsureEngine(ctx); err != nil {
		return nil, err
	}
	clusters, err := k3dCluster.ClusterList(ctx, runtimes.SelectedRuntime)
	if err != nil {
		return nil, err
	}

	for _, cluster := range clusters {
		if cluster.Name == CLUSTER_NAME {
			return cluster, nil
		}
	}

	return nil, nil
}

type CreateK3sClusterParams struct {
	WithGpu            bool               `json:"gpu"`
	GpuDevices         string             `json:"gpuDevices,omitempty"`
	Port               uint               `json:"port"`
	RegistryPort       uint               `json:"registryPort"`
	Volumes            []string           `json:"volumes"`
	ImageCachingMethod ImageCachingMethod `json:"imageCachingMethod"`
	CpuLimit           string             `json:"cpuLimit,omitempty"`
	TLSPort            *uint              `json:"tlsPort,omitempty"`
	IsAirgap           bool               `json:"isAirgap"`
}

func RemoveImageCachingVolume(ctx context.Context) error {
	return docker.RemoveVolume(ctx, CONTAINERD_VOLUME_NAME, true)
}

func CreateCluster(ctx context.Context, manifest *manifest.InstallationManifest, params *CreateK3sClusterParams, localContainerdDir string) (cluster *Cluster, err error) {
	log.SendCloudReport("info", "Creating cluster", "Running", &map[string]interface{}{"params": params})
	if err := docker.EnsureEngine(ctx); err != nil {
		return nil, err
	}
	clusterConfig := createClusterConfig(ctx, manifest, params, localContainerdDir)

	if params.ImageCachingMethod == ImageCachingDockerVolume {
		_, err = docker.CreateVolumeIfNotExists(ctx, CONTAINERD_VOLUME_NAME, nil)
		if err != nil {
			return nil, err
		}
	}

	cluster, err = GetCluster(ctx)
	if cluster != nil {
		log.Println("Found existing tensorleap cluster!")
		log.SendCloudReport("info", "Cluster already exists", "Running", &map[string]interface{}{"params": params})
		return
	} else if err != nil {
		log.SendCloudReport("error", "Failed getting cluster", "Failed", &map[string]interface{}{"error": err.Error()})
		return
	}

	log.Infof("Starting k3d cluster creation ...")
	restoreTmpfs := useNodeTmpfs(nodeTmpfsMounts(params.WithGpu, docker.IsPodman()))
	err = k3dCluster.ClusterRun(ctx, runtimes.SelectedRuntime, clusterConfig)
	restoreTmpfs()
	if err != nil {
		log.Println(err)
		log.Println("Failed to create cluster >>> Rolling Back")
		log.SendCloudReport("error", "Failed creating cluster", "Failed",
			&map[string]interface{}{"selectedRuntime": runtimes.SelectedRuntime, "error": err.Error()})
		if err := k3dCluster.ClusterDelete(ctx, runtimes.SelectedRuntime, &clusterConfig.Cluster, k3d.ClusterDeleteOpts{SkipRegistryCheck: true}); err != nil {
			log.Println(err)
			log.Fatalln("Cluster creation FAILED, also FAILED to rollback changes!")
			log.SendCloudReport("error", "Failed rolling back cluster changes", "Failed",
				&map[string]interface{}{"error": err.Error()})
		}
		log.SendCloudReport("error", "Successfully rolled back cluster changes", "Failed", nil)
		log.Fatalln("Cluster creation FAILED, all changes have been rolled back!")
	}
	log.Printf("Cluster '%s' created successfully!\n", clusterConfig.Cluster.Name)
	log.SendCloudReport("info", "Created cluster successfully", "Running", nil)

	// Update the installing user's ~/.kube/config (original behavior).
	if _, err := k3dCluster.KubeconfigGetWrite(ctx, runtimes.SelectedRuntime, &clusterConfig.Cluster, "", &k3dCluster.WriteKubeConfigOptions{
		UpdateExisting:       true,
		OverwriteExisting:    false,
		UpdateCurrentContext: true,
	}); err != nil {
		log.Println(err)
	}

	// Additionally write a shared copy in the data dir and export it system-wide,
	// so kubectl/helm work for every local user, not just the one who installed.
	if err := writeSharedKubeConfig(ctx, &clusterConfig.Cluster); err != nil {
		log.Printf("failed writing shared kubeconfig: %v", err)
	}

	if err := RemovePidsLimits(ctx); err != nil {
		log.Warnf("Could not lift Podman's process limit on the cluster (%v); large jobs may restart the cluster", err)
	}

	if params.CpuLimit != "" {
		cpuLimit := getCPUsLimit(params.CpuLimit)
		if err := applyCpuLimit(ctx, cpuLimit); err != nil {
			log.Fatalf("Failed to apply CPU limit: %v", err)
		}

		log.Infof("CPU limit applied to all k3d containers: %d\n", cpuLimit)
	}

	cluster, err = GetCluster(ctx)
	return
}

// ApplyCpuLimit limits the cluster's containers to the --cpu-limit value (capped
// at this machine's CPUs). Podman 4 forgets a limit when a container restarts,
// so on Podman it is applied again after every start.
// EffectiveCpuLimit is the CPU count a --cpu-limit value applies: the value,
// capped at this machine's CPUs; "" when there is no limit.
func EffectiveCpuLimit(paramsCpuLimit string) string {
	if paramsCpuLimit == "" {
		return ""
	}
	return strconv.Itoa(getCPUsLimit(paramsCpuLimit))
}

func ApplyCpuLimit(ctx context.Context, paramsCpuLimit string) error {
	if paramsCpuLimit == "" {
		return nil
	}
	return applyCpuLimit(ctx, getCPUsLimit(paramsCpuLimit))
}

// RemovePidsLimits lifts Podman's process limit on the cluster's containers.
// Podman 4 does not keep an updated limit across restarts, so run calls it again.
func RemovePidsLimits(ctx context.Context) error {
	if !docker.IsPodman() {
		return nil
	}
	containers, err := docker.ListContainerIDs(ctx, "k3d-"+CLUSTER_NAME)
	if err != nil {
		return fmt.Errorf("failed to get k3d containers: %w", err)
	}
	for _, container := range containers {
		if err := docker.RemovePidsLimit(ctx, container); err != nil {
			return err
		}
	}
	return nil
}

func applyCpuLimit(ctx context.Context, cpuLimit int) error {
	containers, err := docker.ListContainerIDs(ctx, "k3d-"+CLUSTER_NAME)
	if err != nil {
		return fmt.Errorf("failed to get k3d containers: %w", err)
	}

	log.Infof("K3DContainers to update cpu limit: %v\n", containers)
	for _, container := range containers {
		if err := docker.SetContainerCPUs(ctx, container, cpuLimit); err != nil {
			log.Printf("Failed to update CPU limit for container %s: %v", container, err)
		} else {
			log.Printf("CPU limit applied to container %s\n", container)
		}
	}

	return nil
}

// writeSharedKubeConfig writes the cluster kubeconfig to a stable path in the
// data dir so every member of the tensorleap group can point kubectl/helm at
// it via $KUBECONFIG (both tools honor it). On Linux it also drops a
// /etc/profile.d entry exporting KUBECONFIG so login shells pick it up
// automatically; macOS has no equivalent drop-in, so mac users export it from
// their shell rc (see MULTI-USER.md).
func writeSharedKubeConfig(ctx context.Context, cluster *Cluster) error {
	if _, err := writeSharedKubeConfigFile(ctx, cluster); err != nil {
		return err
	}
	return local.WriteShellProfile()
}

// writeSharedKubeConfigFile writes the cluster kubeconfig to the stable shared
// path in the data dir, returning that path. The file carries cluster-admin
// credentials, so it is readable by the tensorleap group only (0660). It is
// written next to its final path and renamed into place, which replaces a file
// another member created instead of failing to open it for writing. Unlike
// writeSharedKubeConfig it does NOT touch shell profiles — that login-shell
// wiring is install-only, whereas this file write is also used to self-heal a
// missing shared kubeconfig at kubectl time (see ResolveSharedKubeConfig).
func writeSharedKubeConfigFile(ctx context.Context, cluster *Cluster) (string, error) {
	if err := docker.EnsureEngine(ctx); err != nil {
		return "", err
	}
	sharedPath := local.GetKubeConfigPath()
	kubeConfig, err := k3dCluster.KubeconfigGet(ctx, runtimes.SelectedRuntime, cluster)
	if err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(filepath.Dir(sharedPath), "."+filepath.Base(sharedPath)+".*.tmp")
	if err != nil {
		return "", fmt.Errorf("creating temp kubeconfig next to %s: %w", sharedPath, err)
	}
	tmpPath := tmp.Name()
	_ = tmp.Close()
	defer func() { _ = os.Remove(tmpPath) }()

	if err := k3dCluster.KubeconfigWriteToPath(ctx, kubeConfig, tmpPath); err != nil {
		return "", err
	}
	if err := local.SetSharedFilePerms(tmpPath, 0o660); err != nil {
		return "", err
	}
	if err := os.Rename(tmpPath, sharedPath); err != nil {
		return "", fmt.Errorf("replacing %s: %w", sharedPath, err)
	}
	return sharedPath, nil
}

// ResolveSharedKubeConfig returns the path to the shared standalone kubeconfig
// used by `leap server tools kubectl`, or "" (with no error) when it cannot be
// resolved and the caller should fall back to kubectl's default resolution
// (~/.kube/config).
//
// Fast path: if the shared file already exists it is returned as-is, with no
// Docker interaction — the common case, since the installer writes and keeps it
// current (with the live API port) on every (re)install.
//
// Self-heal path: if the file is missing but the tensorleap cluster is running,
// it is regenerated from the live cluster so it reflects the current API port.
// Docker is only touched in that rare case, keeping the hot path cheap.
func ResolveSharedKubeConfig(ctx context.Context) (string, error) {
	sharedPath := local.GetKubeConfigPath()
	if _, err := os.Stat(sharedPath); err == nil {
		return sharedPath, nil
	}

	cluster, err := GetCluster(ctx)
	if err != nil {
		return "", fmt.Errorf("detecting running cluster to regenerate kubeconfig: %w", err)
	}
	if cluster == nil {
		return "", nil
	}
	return writeSharedKubeConfigFile(ctx, cluster)
}

func CreateTmpClusterKubeConfig(ctx context.Context, cluster *Cluster) (string, func(), error) {
	if cluster == nil {
		return "", nil, fmt.Errorf("cluster is nil, cannot get kubeconfig")
	}
	if err := docker.EnsureEngine(ctx); err != nil {
		return "", nil, err
	}
	kubeConfig, err := k3dCluster.KubeconfigGet(ctx, runtimes.SelectedRuntime, cluster)

	if err != nil {
		log.SendCloudReport("error", "Failed getting cluster kubeconfig", "Failed",
			&map[string]interface{}{"cluster": cluster, "error": err.Error()})
		return "", nil, err
	}
	tmpConfigFile, err := os.CreateTemp("", "kubeconfig")
	if err != nil {
		return "", nil, err
	}
	tmpPath := tmpConfigFile.Name()
	tmpConfigFile.Close()
	cleanup := func() { os.Remove(tmpPath) }

	err = k3dCluster.KubeconfigWriteToPath(ctx, kubeConfig, tmpPath)
	if err != nil {
		log.SendCloudReport("error", "Failed writing cluster kubeconfig", "Failed",
			&map[string]interface{}{"kubeConfig": kubeConfig, "tmpPath": tmpPath, "error": err.Error()})
		cleanup()
		return "", nil, err
	}

	return tmpPath, cleanup, nil
}

// StopCluster stops a cluster if it exists, copy from pkg/k3d/cmd/cluster/stop.go
func StopCluster(ctx context.Context) error {
	cluster, err := GetCluster(ctx)
	if err != nil {
		log.SendCloudReport("error", "Failed getting cluster", "Failed", &map[string]interface{}{"error": err.Error()})
		return err
	}
	if cluster == nil {
		log.SendCloudReport("info", "Cluster not found", "Running", nil)
		log.Infof("Cluster '%s' not found", CLUSTER_NAME)
		return nil
	}
	log.Infof("Stopping cluster '%s'", CLUSTER_NAME)
	err = k3dCluster.ClusterStop(ctx, runtimes.SelectedRuntime, cluster)
	if err != nil {
		log.SendCloudReport("error", "Failed stopping cluster", "Failed",
			&map[string]interface{}{"cluster": cluster, "error": err.Error()})
	}
	return err
}

// RunCluster starts a cluster if it exists, copy from pkg/k3d/cmd/cluster/start.go
func RunCluster(ctx context.Context) error {
	cluster, err := GetCluster(ctx)
	if err != nil {
		log.SendCloudReport("error", "Failed getting cluster", "Failed", &map[string]interface{}{"error": err.Error()})
		return err
	}
	if cluster == nil {
		log.SendCloudReport("info", "Cluster not found", "Running", nil)
		log.Infof("Cluster '%s' not found", CLUSTER_NAME)
		return nil
	}
	log.Infof("Running cluster '%s'", CLUSTER_NAME)

	startClusterOpts := k3d.ClusterStartOpts{}
	envInfo, err := k3dCluster.GatherEnvironmentInfo(ctx, runtimes.SelectedRuntime, cluster)
	if err != nil {
		return fmt.Errorf("failed to gather info about cluster environment: %v", err)
	}
	startClusterOpts.EnvironmentInfo = envInfo

	// Get pre-defined clusterStartOpts from cluster
	fetchedClusterStartOpts, err := k3dCluster.GetClusterStartOptsFromLabels(cluster)
	if err != nil {
		return fmt.Errorf("failed to get cluster start opts from cluster labels: %v", err)
	}

	// override only a few clusterStartOpts from fetched opts
	startClusterOpts.HostAliases = fetchedClusterStartOpts.HostAliases

	if err != nil {
		log.SendCloudReport("error", "Failed getting cluster start options", "Failed",
			&map[string]interface{}{"error": err.Error()})
		return err
	}
	err = k3dCluster.ClusterStart(ctx, runtimes.SelectedRuntime, cluster, startClusterOpts)
	if err != nil {
		log.SendCloudReport("error", "Failed running cluster", "Failed",
			&map[string]interface{}{"error": err.Error()})
	}
	return err
}

func AddToNoProxy(existing string, add []string) string {
	// Split existing no_proxy into a set (unique map)
	entries := map[string]struct{}{}

	for _, item := range strings.Split(existing, ",") {
		item = strings.TrimSpace(item)
		if item != "" {
			entries[item] = struct{}{}
		}
	}

	// Add new items
	for _, item := range add {
		item = strings.TrimSpace(item)
		if item != "" {
			entries[item] = struct{}{}
		}
	}

	// Rebuild the no_proxy string
	out := make([]string, 0, len(entries))
	for k := range entries {
		out = append(out, k)
	}

	return strings.Join(out, ",")
}

var NO_PROXY_ADDITIONAL_ENTRIES = []string{
	"localhost",
	"127.0.0.1",
	"*.svc",           // kubernetes service domain
	"*.cluster.local", // kubernetes internal domain
	"10.42.0.0/16",
	"10.43.0.0/16",
	"10.0.0.0/8",
	"172.16.0.0/12",
	"192.168.0.0/16",
	"172.18.0.0/16",
}

func buildEnvVars() []conf.EnvVarWithNodeFilters {

	envVars := []conf.EnvVarWithNodeFilters{
		{
			EnvVar:      fmt.Sprintf("all_proxy=%s", os.Getenv("all_proxy")),
			NodeFilters: []string{"server:*"},
		},
		{
			EnvVar:      fmt.Sprintf("ALL_PROXY=%s", os.Getenv("ALL_PROXY")),
			NodeFilters: []string{"server:*"},
		},
		{
			EnvVar:      fmt.Sprintf("http_proxy=%s", os.Getenv("http_proxy")),
			NodeFilters: []string{"server:*"},
		},
		{
			EnvVar:      fmt.Sprintf("HTTP_PROXY=%s", os.Getenv("HTTP_PROXY")),
			NodeFilters: []string{"server:*"},
		},
		{
			EnvVar:      fmt.Sprintf("https_proxy=%s", os.Getenv("https_proxy")),
			NodeFilters: []string{"server:*"},
		},
		{
			EnvVar:      fmt.Sprintf("HTTPS_PROXY=%s", os.Getenv("HTTPS_PROXY")),
			NodeFilters: []string{"server:*"},
		},
		{
			EnvVar:      fmt.Sprintf("no_proxy=%s", AddToNoProxy(os.Getenv("no_proxy"), NO_PROXY_ADDITIONAL_ENTRIES)),
			NodeFilters: []string{"server:*"},
		},
		{
			EnvVar:      fmt.Sprintf("NO_PROXY=%s", AddToNoProxy(os.Getenv("NO_PROXY"), NO_PROXY_ADDITIONAL_ENTRIES)),
			NodeFilters: []string{"server:*"},
		},
	}

	return envVars
}

// buildK3sExtraArgs returns the k3s extra args for the cluster.
// By default the eviction-hard kubelet arg is set to 50G.
// Set TL_DISABLE_KUBE_STORAGE_TAINT=true to set eviction thresholds to 0%,
// preventing the false disk-pressure taint (kubelet inside Docker can report 0 available storage).
func buildK3sExtraArgs() []conf.K3sArgWithNodeFilters {
	evictionThreshold := fmt.Sprintf("%dG", STORAGE_EVICTION_THRESHOLD_GB)
	if os.Getenv("TL_DISABLE_KUBE_STORAGE_TAINT") == "true" {
		evictionThreshold = "0%"
	}
	return []conf.K3sArgWithNodeFilters{
		{
			Arg:         "--disable=traefik",
			NodeFilters: []string{"server:*"},
		},
		{
			Arg:         fmt.Sprintf("--kubelet-arg=eviction-hard=nodefs.available<%s,imagefs.available<%s", evictionThreshold, evictionThreshold),
			NodeFilters: []string{"server:*"},
		},
	}
}

func createClusterConfig(ctx context.Context, manifest *manifest.InstallationManifest, params *CreateK3sClusterParams, localContainerdDir string) *conf.ClusterConfig {
	freePort, err := cliutil.GetFreePort()
	if err != nil {
		log.Fatalln(err)
	}

	image := manifest.Images.K3s
	if params.WithGpu {
		image = manifest.Images.K3sGpu
	}

	registryPort := params.RegistryPort
	if registryPort == 0 {
		registryPort = ZotInternalPort
	}
	mirrorConfig, err := CreateMirrorFromManifest(manifest, ZotInternalPort, params.IsAirgap)
	if err != nil {
		log.Fatalln(err)
	}

	var containerdDir string
	switch params.ImageCachingMethod {
	case ImageCachingDockerVolume:
		containerdDir = CONTAINERD_VOLUME_NAME
	case ImageCachingLocalVolume:
		containerdDir = localContainerdDir
	}

	volumes := params.Volumes
	if containerdDir != "" {
		volumes = append(volumes, fmt.Sprintf("%v:%v", containerdDir, "/var/lib/rancher/k3s/agent/containerd"))
	}

	simpleK3dConfig := conf.SimpleConfig{
		TypeMeta: k3dConfTypes.TypeMeta{
			Kind:       "Simple",
			APIVersion: "k3d.io/v1alpha5",
		},
		ObjectMeta: k3dConfTypes.ObjectMeta{
			Name: CLUSTER_NAME,
		},
		Servers: 1,
		ExposeAPI: conf.SimpleExposureOpts{
			HostIP:   "127.0.0.1",
			HostPort: strconv.Itoa(freePort),
		},
		Image:   image,
		Volumes: make([]conf.VolumeWithNodeFilters, len(volumes)),
		Ports: []conf.PortWithNodeFilters{
			{
				Port:        fmt.Sprintf("%v:80", params.Port),
				NodeFilters: []string{"server:*:direct"},
			},
			{
				Port:        fmt.Sprintf("%v:5000", registryPort),
				NodeFilters: []string{"server:*:direct"},
			},
		},
		Env: buildEnvVars(),
		Registries: conf.SimpleConfigRegistries{
			Config: mirrorConfig,
		},
		Options: conf.SimpleConfigOptions{
			K3dOptions: conf.SimpleConfigOptionsK3d{
				Wait:                true,
				DisableLoadbalancer: true,
			},
			K3sOptions: conf.SimpleConfigOptionsK3s{
				ExtraArgs: buildK3sExtraArgs(),
			},
			// Just for convenience to use kubectl, on install and upgrade we take the kubeconfig from the cluster
			KubeconfigOptions: conf.SimpleConfigOptionsKubeconfig{
				UpdateDefaultKubeconfig: true,
				SwitchCurrentContext:    true,
			},
		},
	}
	if params.WithGpu {
		// "all" for a count of GPUs or old-style indexes; specific devices only by UUID
		nvidiaVisibleDevices := "all"
		if params.GpuDevices != "" && params.GpuDevices != "all" && isGpuDevicesUUIDs(params.GpuDevices) {
			nvidiaVisibleDevices = params.GpuDevices
		}
		simpleK3dConfig.Options.Runtime.GPURequest = gpuRequest(nvidiaVisibleDevices, docker.IsPodman())
		// Set NVIDIA_VISIBLE_DEVICES env var inside the k3d node container
		simpleK3dConfig.Env = append(simpleK3dConfig.Env, conf.EnvVarWithNodeFilters{
			EnvVar:      fmt.Sprintf("NVIDIA_VISIBLE_DEVICES=%s", nvidiaVisibleDevices),
			NodeFilters: []string{"server:*"},
		})
		log.Infof("GPU request: %s, NVIDIA_VISIBLE_DEVICES: %s", simpleK3dConfig.Options.Runtime.GPURequest, nvidiaVisibleDevices)
	}

	if docker.IsPodman() {
		simpleK3dConfig.Env = append(simpleK3dConfig.Env, podmanNodeEnv()...)
	}

	if cpus := EffectiveCpuLimit(params.CpuLimit); cpus != "" && docker.IsPodman() {
		// the restart unit applies it again after a reboot (local.PODMAN_CPUS_LABEL)
		simpleK3dConfig.Options.Runtime.Labels = append(simpleK3dConfig.Options.Runtime.Labels, conf.LabelWithNodeFilters{
			Label: local.PODMAN_CPUS_LABEL + "=" + cpus, NodeFilters: []string{"server:*"},
		})
	}

	if params.TLSPort != nil {
		simpleK3dConfig.Ports = append(simpleK3dConfig.Ports, conf.PortWithNodeFilters{
			Port:        fmt.Sprintf("%v:443", *params.TLSPort),
			NodeFilters: []string{"server:*:direct"},
		})
	}

	for i, v := range volumes {
		simpleK3dConfig.Volumes[i] = conf.VolumeWithNodeFilters{
			Volume:      v,
			NodeFilters: []string{"server:*"},
		}
	}

	k3dClusterConfig, err := config.TransformSimpleToClusterConfig(ctx, runtimes.SelectedRuntime, simpleK3dConfig, "")
	if err != nil {
		log.Fatalln(err)
	}

	k3dClusterConfig, err = config.ProcessClusterConfig(*k3dClusterConfig)
	if err != nil {
		log.Fatalln(err)
	}

	return k3dClusterConfig
}

func getCPUsLimit(paramsCpuLimit string) int {
	maxCPUs := runtime.NumCPU()
	log.Infof("Maximum CPUs available: %d\n", maxCPUs)

	if paramsCpuLimit == "" {
		return maxCPUs
	}

	cpuLimit, err := strconv.Atoi(paramsCpuLimit)
	if err != nil {
		log.Fatalf("Invalid CPU limit: %s. Must be a valid integer.", paramsCpuLimit)
	}

	if cpuLimit < maxCPUs {
		return cpuLimit
	}
	return maxCPUs
}

func UninstallCluster(ctx context.Context) error {
	cluster, err := GetCluster(ctx)
	if err != nil {
		log.SendCloudReport("error", "Failed getting cluster", "Failed", &map[string]interface{}{"error": err.Error()})
		return err
	}
	if cluster == nil {
		log.SendCloudReport("info", "Cluster not found", "Running", nil)
		log.Infof("Cluster '%s' not found", CLUSTER_NAME)
		return nil
	}
	log.Infof("Uninstalling cluster '%s'", CLUSTER_NAME)
	return DeleteCluster(ctx, cluster)
}

func DeleteCluster(ctx context.Context, cluster *Cluster) (err error) {
	log.Infof("Deleting cluster '%s'", CLUSTER_NAME)
	if err := docker.EnsureEngine(ctx); err != nil {
		return err
	}
	opt := k3d.ClusterDeleteOpts{
		SkipRegistryCheck: true,
	}
	err = k3dCluster.ClusterDelete(ctx, runtimes.SelectedRuntime, cluster, opt)
	if err != nil {
		log.SendCloudReport("error", "Failed deleting cluster", "Failed",
			&map[string]interface{}{"opt": opt, "cluster": cluster, "runtime": runtimes.SelectedRuntime, "error": err.Error()})
	}
	return err
}

func FixDockerDns() {
	os.Setenv(k3d.K3dEnvFixDNS, "true")
}

// ImportImagesIntoCluster imports images from the host Docker daemon into the
// k3s containerd store. Used during airgap bootstrap to load the Zot registry
// image and k3s system images before any in-cluster registry is available.
func ImportImagesIntoCluster(ctx context.Context, cluster *Cluster, images []string) error {
	if len(images) == 0 {
		return nil
	}
	log.Infof("Importing %d images into cluster containerd...", len(images))
	if err := docker.EnsureEngine(ctx); err != nil {
		return err
	}
	importErr := k3dCluster.ImageImportIntoClusterMulti(ctx, runtimes.SelectedRuntime, images, cluster, k3d.ImageImportOpts{})
	// k3d's own multi-image tools-node import can surface a spurious "content
	// digest ... not found" error for an internal aggregate manifest artifact
	// even when every requested image imported successfully — verified: the
	// plain `k3d image import` CLI hits the identical error on the same image
	// set yet exits 0, and every image lands correctly in containerd
	// afterward. Don't trust the aggregate error blindly: verify each
	// requested image actually exists in containerd before failing the whole
	// airgap bootstrap over it.
	if importErr != nil {
		if !strings.Contains(importErr.Error(), "content digest") || !strings.Contains(importErr.Error(), "not found") {
			return importErr
		}
		log.Warnf("k3d image import reported an error; verifying actual image presence in containerd before failing: %v", importErr)
	}
	// A successful import is checked too: k3d skips, with only a warning, an
	// image the engine doesn't hold under the requested name (Podman loads a
	// short name from a Docker-built pack as localhost/...), and the install
	// then waits for a registry that can't start.
	missing, verifyErr := findMissingImagesInContainerd(ctx, cluster.Name, images)
	if verifyErr != nil {
		if importErr != nil {
			// Verification itself failed; don't mask the original problem.
			return importErr
		}
		log.Warnf("Could not check the imported images: %v", verifyErr)
		return nil
	}
	if len(missing) > 0 {
		if importErr != nil {
			return fmt.Errorf("%w (confirmed missing after verification: %v)", importErr, missing)
		}
		return fmt.Errorf("%d image(s) the cluster needs before its registry starts are missing: %v. The container engine doesn't hold them under these names; check that the airgap pack was loaded and has them", len(missing), missing)
	}
	if importErr != nil {
		log.Infof("All %d bootstrap image(s) confirmed present in containerd despite import warning; continuing", len(images))
	}
	return nil
}

// findMissingImagesInContainerd lists images in the cluster's server-0 node containerd
// store and returns which of the requested images are NOT actually present there.
func findMissingImagesInContainerd(ctx context.Context, clusterName string, images []string) ([]string, error) {
	serverContainer := fmt.Sprintf("k3d-%s-server-0", clusterName)
	out, err := docker.ExecInContainer(ctx, serverContainer, []string{"ctr", "-n", "k8s.io", "images", "ls"})
	if err != nil {
		return nil, fmt.Errorf("failed to list containerd images for verification: %w (output: %s)", err, out)
	}
	return filterMissingImages(out, images), nil
}

// filterMissingImages returns the subset of images not present in a `ctr images ls`
// listing. Compares the listing's REF column (first whitespace-separated field per
// row) against each requested image by exact reference, not substring containment —
// a substring check would false-positive e.g. requested "rancher/mirrored-pause:3.6"
// against a listed "rancher/mirrored-pause:3.60". Split out from
// findMissingImagesInContainerd for unit testing.
func filterMissingImages(listing string, images []string) []string {
	present := make(map[string]bool)
	for _, line := range strings.Split(listing, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		ref := fields[0]
		if ref == "REF" { // header row
			continue
		}
		present[ref] = true
		present[strings.TrimPrefix(ref, "docker.io/")] = true
	}

	var missing []string
	for _, image := range images {
		if present[image] || present["docker.io/"+image] {
			continue
		}
		missing = append(missing, image)
	}
	return missing
}

// isGpuDevicesUUIDs checks if gpuDevices contains GPU UUIDs (vs old-style indexes).
// GPU UUIDs start with "GPU-" prefix.
func isGpuDevicesUUIDs(gpuDevices string) bool {
	if gpuDevices == "" {
		return false
	}
	for _, device := range strings.Split(gpuDevices, ",") {
		if !strings.HasPrefix(strings.TrimSpace(device), "GPU-") {
			return false
		}
	}
	return true
}

// gpuRequest is k3d's --gpus value for devices ("all" or GPU UUIDs, comma
// separated). Podman's Docker API ignores the NVIDIA request Docker's --gpus
// makes, and honors a CDI request (Docker 25's form) for the CDI spec that
// nvidia-ctk writes. A device list is quoted: --gpus is a CSV line.
func gpuRequest(devices string, podman bool) string {
	if !podman {
		if devices == "all" {
			return "all"
		}
		return `"device=` + devices + `"`
	}
	ids := strings.Split(devices, ",")
	for i, id := range ids {
		ids[i] = local.NVIDIA_CDI_KIND + "=" + strings.TrimSpace(id)
	}
	return `driver=cdi,"device=` + strings.Join(ids, ",") + `"`
}

// podmanNodeEnv tells k3s, in the node, to use iptables' nftables mode. Its
// detection falls back to legacy mode in the Ubuntu-based GPU node under
// Podman (it sees no Docker marker), and hosts that only run Podman, such as
// RHEL 9, have no legacy tables. The rules live in the node's own network
// namespace, so the host's mode does not matter.
func podmanNodeEnv() []conf.EnvVarWithNodeFilters {
	return []conf.EnvVarWithNodeFilters{{EnvVar: K3S_IPTABLES_MODE_ENV + "=nft", NodeFilters: []string{"server:*"}}}
}

// nodeTmpfsMounts is where k3d mounts a tmpfs in a node: /run and /var/run.
// In the GPU node image (Ubuntu), /var/run links to /run, so the second tmpfs
// lands on /run again. On Podman it then hides /run/podman-init (Docker puts
// its init in /sbin), the first mount from the disk that holds the kubelet's
// files, and the kubelet measures that disk as the tmpfs: a few GB of
// ephemeral storage, too little for Tensorleap's jobs. /run alone covers both
// paths there.
func nodeTmpfsMounts(gpuImage, podman bool) []string {
	if gpuImage && podman {
		return []string{"/run"}
	}
	return k3d.DefaultTmpfsMounts
}

// useNodeTmpfs makes k3d mount mounts as the nodes' tmpfs until restore is called.
func useNodeTmpfs(mounts []string) (restore func()) {
	prev := k3d.DefaultTmpfsMounts
	k3d.DefaultTmpfsMounts = mounts
	return func() { k3d.DefaultTmpfsMounts = prev }
}
