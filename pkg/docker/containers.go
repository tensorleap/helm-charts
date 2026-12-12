package docker

import (
	"bytes"
	"context"
	"fmt"
	"strings"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/image"
	"github.com/docker/docker/pkg/stdcopy"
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
	_, err = cli.ContainerUpdate(ctx, containerID, container.UpdateConfig{
		Resources: container.Resources{NanoCPUs: int64(cpus) * 1_000_000_000},
	})
	if err != nil {
		return fmt.Errorf("limiting container %s to %d CPUs: %w", containerID, cpus, err)
	}
	return nil
}

// RunContainerOutput runs cmd in a new container from imageName, waits for it,
// removes it, and returns its combined output. The image must already be there.
func RunContainerOutput(ctx context.Context, imageName string, cmd []string) (string, error) {
	cli, err := NewClient(ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = cli.Close() }()

	created, err := cli.ContainerCreate(ctx, &container.Config{Image: imageName, Cmd: cmd}, nil, nil, nil, "")
	if err != nil {
		return "", fmt.Errorf("creating a container from %s: %w", imageName, err)
	}
	defer func() {
		_ = cli.ContainerRemove(context.WithoutCancel(ctx), created.ID, container.RemoveOptions{Force: true})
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
	stream, err := cli.ImagePull(ctx, imageName, image.PullOptions{})
	if err != nil {
		return fmt.Errorf("pulling %s: %w", imageName, err)
	}
	defer stream.Close()
	if err := pullStreamError(stream); err != nil {
		return fmt.Errorf("pulling %s: %w", imageName, err)
	}
	return nil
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
