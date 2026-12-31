package docker

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	neturl "net/url"
	"strings"
	"time"

	"github.com/distribution/reference"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/image"
	"github.com/docker/docker/pkg/stdcopy"

	"github.com/tensorleap/helm-charts/pkg/log"
)

// ExecError is a command that ran in a container and exited non-zero.
type ExecError struct {
	Container string
	Cmd       []string
	ExitCode  int
	Output    string
}

func (e *ExecError) Error() string {
	return fmt.Sprintf("%s in %s exited %d: %s", strings.Join(e.Cmd, " "), e.Container, e.ExitCode, strings.TrimSpace(e.Output))
}

// ExecInContainer runs cmd in a running container through the engine's API (no
// docker command needed) and returns its combined output. A non-zero exit is an
// *ExecError that still carries the output.
func ExecInContainer(ctx context.Context, containerName string, cmd []string) (string, error) {
	cli, err := NewClient(ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = cli.Close() }()
	return execInContainer(ctx, cli, containerName, cmd)
}

func execInContainer(ctx context.Context, cli Client, containerName string, cmd []string) (string, error) {
	created, err := cli.ContainerExecCreate(ctx, containerName, container.ExecOptions{
		Cmd:          cmd,
		AttachStdout: true,
		AttachStderr: true,
	})
	if err != nil {
		return "", fmt.Errorf("creating exec of %q in %s: %w", strings.Join(cmd, " "), containerName, err)
	}
	attached, err := cli.ContainerExecAttach(ctx, created.ID, container.ExecAttachOptions{})
	if err != nil {
		return "", fmt.Errorf("attaching to exec of %q in %s: %w", strings.Join(cmd, " "), containerName, err)
	}
	defer attached.Close()
	var out bytes.Buffer
	if _, err := stdcopy.StdCopy(&out, &out, attached.Reader); err != nil {
		return out.String(), fmt.Errorf("reading output of %q in %s: %w", strings.Join(cmd, " "), containerName, err)
	}
	inspected, err := cli.ContainerExecInspect(ctx, created.ID)
	if err != nil {
		return out.String(), fmt.Errorf("reading exit code of %q in %s: %w", strings.Join(cmd, " "), containerName, err)
	}
	if inspected.ExitCode != 0 {
		return out.String(), &ExecError{Container: containerName, Cmd: cmd, ExitCode: inspected.ExitCode, Output: out.String()}
	}
	return out.String(), nil
}

// ListContainerIDs returns the IDs of every container (running or not) whose
// name contains name.
func ListContainerIDs(ctx context.Context, name string) ([]string, error) {
	cli, err := NewClient(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = cli.Close() }()
	return listContainerIDs(ctx, cli, name)
}

// SetContainerCPUs limits a running container to cpus CPUs.
func SetContainerCPUs(ctx context.Context, containerID string, cpus int) error {
	cli, err := NewClient(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = cli.Close() }()
	if IsPodman() {
		return setPodmanContainerCPUs(ctx, cli, containerID, cpus)
	}
	_, err = cli.ContainerUpdate(ctx, containerID, container.UpdateConfig{
		Resources: container.Resources{NanoCPUs: int64(cpus) * 1_000_000_000},
	})
	if err != nil {
		return fmt.Errorf("limiting container %s to %d CPUs: %w", containerID, cpus, err)
	}
	return nil
}

// podmanCPUPeriod is the CFS period the CPU quota is counted in (100ms, as Docker uses).
const podmanCPUPeriod = 100_000

// setPodmanContainerCPUs limits a container through Podman's own update
// endpoint (podman update): its Docker-compatible API has no container update
// before Podman 5. Podman 4 applies it to the cgroup without showing it in
// inspect's NanoCpus.
func setPodmanContainerCPUs(ctx context.Context, cli Client, containerID string, cpus int) error {
	body, err := json.Marshal(map[string]any{
		"cpu": map[string]int64{"quota": int64(cpus) * podmanCPUPeriod, "period": podmanCPUPeriod},
	})
	if err != nil {
		return err
	}
	if err := podmanPost(ctx, cli, "/containers/"+neturl.PathEscape(containerID)+"/update", body); err != nil {
		return fmt.Errorf("limiting container %s to %d CPUs: %w", containerID, cpus, err)
	}
	return nil
}

// RemovePidsLimit lets a container start any number of processes, as Docker's
// containers can. Podman caps each container at 2048 (containers.conf
// pids_limit), and a k3s node running Tensorleap's jobs needs more: at the cap
// containerd can't fork, crashes, and the node restarts.
func RemovePidsLimit(ctx context.Context, containerID string) error {
	if !IsPodman() {
		return nil
	}
	cli, err := NewClient(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = cli.Close() }()
	return removePodmanPidsLimit(ctx, cli, containerID)
}

func removePodmanPidsLimit(ctx context.Context, cli Client, containerID string) error {
	// A node created without a limit needs no update, and one with GPU devices
	// can't take any: crun can't update its device rules under cgroup v2.
	inspect, err := cli.ContainerInspect(ctx, containerID)
	if err != nil {
		return fmt.Errorf("inspecting container %s: %w", containerID, err)
	}
	if inspect.HostConfig == nil || inspect.HostConfig.PidsLimit == nil || *inspect.HostConfig.PidsLimit <= 0 {
		return nil
	}
	body := []byte(`{"pids":{"limit":-1}}`)
	if err := podmanPost(ctx, cli, "/containers/"+neturl.PathEscape(containerID)+"/update", body); err != nil {
		return fmt.Errorf("removing the process limit of container %s: %w", containerID, err)
	}
	return nil
}

// TagImage tags source as target. For a Docker Hub name Docker's client sends
// the short form (rancher/x), which Podman 4 answers with 201 without tagging,
// so on Podman the full name goes to Podman's own endpoint.
func TagImage(ctx context.Context, cli Client, source, target string) error {
	if !IsPodman() {
		return cli.ImageTag(ctx, source, target)
	}
	ref, err := reference.ParseNormalizedNamed(target)
	if err != nil {
		return fmt.Errorf("tagging %s as %s: %w", source, target, err)
	}
	ref = reference.TagNameOnly(ref)
	query := neturl.Values{"repo": {ref.Name()}}
	if tagged, ok := ref.(reference.Tagged); ok {
		query.Set("tag", tagged.Tag())
	}
	// image names are path-safe; Podman's route takes the slashes as they are
	if err := podmanPost(ctx, cli, "/images/"+source+"/tag?"+query.Encode(), nil); err != nil {
		return fmt.Errorf("tagging %s as %s: %w", source, target, err)
	}
	return nil
}

// podmanPost sends a request to Podman's own (libpod) API, for what its
// Docker-compatible API lacks.
func podmanPost(ctx context.Context, cli Client, path string, body []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, podmanAPIBase(cli.DaemonHost())+"/v4.0.0/libpod"+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := cli.HTTPClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("Podman answered %s: %s", resp.Status, strings.TrimSpace(string(msg)))
	}
	return nil
}

// podmanAPIBase is the URL prefix for requests through the client's HTTP
// client: a socket's transport dials the socket whatever the host in the URL.
func podmanAPIBase(daemonHost string) string {
	if addr, ok := strings.CutPrefix(daemonHost, "tcp://"); ok {
		return "http://" + addr
	}
	return "http://podman"
}

// RunContainerOutput runs cmd in a new container from imageName, with a new
// volume at each of volumePaths, waits for it, removes both, and returns its
// combined output. The image must already be there.
func RunContainerOutput(ctx context.Context, imageName string, cmd []string, volumePaths ...string) (string, error) {
	cli, err := NewClient(ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = cli.Close() }()

	volumes := map[string]struct{}{}
	for _, path := range volumePaths {
		volumes[path] = struct{}{}
	}
	created, err := cli.ContainerCreate(ctx, &container.Config{Image: imageName, Cmd: cmd, Volumes: volumes}, nil, nil, nil, "")
	if err != nil {
		return "", fmt.Errorf("creating a container from %s: %w", imageName, err)
	}
	defer func() {
		_ = cli.ContainerRemove(context.WithoutCancel(ctx), created.ID, container.RemoveOptions{Force: true, RemoveVolumes: true})
	}()
	if err := cli.ContainerStart(ctx, created.ID, container.StartOptions{}); err != nil {
		return "", fmt.Errorf("starting a container from %s: %w", imageName, err)
	}
	statusCh, errCh := cli.ContainerWait(ctx, created.ID, container.WaitConditionNotRunning)
	var exitCode int64
	select {
	case err := <-errCh:
		if err != nil {
			return "", fmt.Errorf("waiting for a container from %s: %w", imageName, err)
		}
	case status := <-statusCh:
		exitCode = status.StatusCode
	}
	logs, err := cli.ContainerLogs(ctx, created.ID, container.LogsOptions{ShowStdout: true, ShowStderr: true})
	if err != nil {
		return "", fmt.Errorf("reading the output of a container from %s: %w", imageName, err)
	}
	defer logs.Close()
	var out bytes.Buffer
	if _, err := stdcopy.StdCopy(&out, &out, logs); err != nil {
		return out.String(), fmt.Errorf("reading the output of a container from %s: %w", imageName, err)
	}
	if exitCode != 0 {
		return out.String(), &ExecError{Container: imageName, Cmd: cmd, ExitCode: int(exitCode), Output: out.String()}
	}
	return out.String(), nil
}

// PullImage pulls imageName and waits for the pull to finish.
func PullImage(ctx context.Context, imageName string) error {
	cli, err := NewClient(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = cli.Close() }()
	// like PullDockerImages: public ECR answers bursts of anonymous pulls with "toomanyrequests"
	for attempt := 1; ; attempt++ {
		err = pullOnce(ctx, cli, imageName)
		if err == nil || attempt == maxRetries {
			break
		}
		log.Printf("Failed to pull image: %s (attempt %d/%d), error: %v\n", imageName, attempt, maxRetries, err)
		select {
		case <-ctx.Done():
			return fmt.Errorf("pulling %s: %w", imageName, ctx.Err())
		case <-time.After(retryDelay):
		}
	}
	if err != nil {
		return fmt.Errorf("pulling %s: %w", imageName, err)
	}
	return nil
}

func pullOnce(ctx context.Context, cli Client, imageName string) error {
	stream, err := cli.ImagePull(ctx, imageName, image.PullOptions{})
	if err != nil {
		return err
	}
	defer stream.Close()
	return pullStreamError(stream)
}

// HasNvidiaRuntime reports whether the engine lists an NVIDIA runtime, which
// Docker needs to hand GPUs to containers.
func HasNvidiaRuntime(ctx context.Context) (bool, error) {
	cli, err := NewClient(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = cli.Close() }()
	info, err := cli.Info(ctx)
	if err != nil {
		return false, fmt.Errorf("reading %s info: %w", engineName(), err)
	}
	for name := range info.Runtimes {
		if strings.Contains(strings.ToLower(name), "nvidia") {
			return true, nil
		}
	}
	return false, nil
}

// engineName is the process engine's name for messages, "Docker" until one is chosen.
func engineName() string {
	engine, _ := SelectedEngine()
	return engine.DisplayName()
}

// EngineName is the install's container engine name for messages.
func EngineName() string { return engineName() }
