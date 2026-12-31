package k3d

import (
	"context"
	"fmt"
	"os/exec"
	"strings"

	"github.com/tensorleap/helm-charts/pkg/docker"
)

const (
	kbPerGB           = 1024 * 1024
	checkVolumePath   = "/tensorleap-check"
	measureDiskScript = `stat -c %d "$0" && df -Pk "$0"`
)

type disk struct {
	device          string
	totalKB, freeKB int64
}

// measureVolumesDisk measures the disk of the engine's volumes, which the
// kubelet watches as nodefs. A container's own "/" can be on another disk: with
// Docker's containerd image store it stays in /var/lib/containerd when Docker's
// data-root is moved.
func measureVolumesDisk(ctx context.Context, image string) (*disk, error) {
	output, err := docker.RunContainerOutput(ctx, image, []string{"sh", "-c", measureDiskScript, checkVolumePath}, checkVolumePath)
	if err != nil {
		return nil, err
	}
	return parseDisk(output)
}

func measureDataDirDisk(ctx context.Context, dataDir string) (*disk, error) {
	output, err := exec.CommandContext(ctx, "sh", "-c", measureDiskScript, dataDir).Output()
	if err != nil {
		return nil, fmt.Errorf("measuring the disk of %s: %w", dataDir, err)
	}
	return parseDisk(string(output))
}

func parseDisk(output string) (*disk, error) {
	device, dfOutput, _ := strings.Cut(strings.TrimSpace(output), "\n")
	totalKB, freeKB, err := parseDfOutput(dfOutput)
	if err != nil {
		return nil, err
	}
	return &disk{device: device, totalKB: totalKB, freeKB: freeKB}, nil
}

func (d *disk) sameAs(other *disk) bool {
	return d.device == other.device && d.totalKB == other.totalKB
}
