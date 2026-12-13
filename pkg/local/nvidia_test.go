package local

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeHost writes files under a temp dir that host lookups read as /.
func fakeHost(t *testing.T, files map[string]string) {
	t.Helper()
	root := t.TempDir()
	prev := hostRoot
	hostRoot = root
	t.Cleanup(func() { hostRoot = prev })
	for path, content := range files {
		full := filepath.Join(root, path)
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(t, os.WriteFile(full, []byte(content), 0o644))
	}
}

func TestNvidiaPCIDevices(t *testing.T) {
	tests := []struct {
		name             string
		files            map[string]string
		wantFound, known bool
	}{
		{name: "a Tesla T4 (3D controller)", files: map[string]string{
			"/sys/bus/pci/devices/0000:00:1e.0/vendor": "0x10de\n", "/sys/bus/pci/devices/0000:00:1e.0/class": "0x030200\n",
		}, wantFound: true, known: true},
		{name: "only NVIDIA's audio function", files: map[string]string{
			"/sys/bus/pci/devices/0000:01:00.1/vendor": "0x10de\n", "/sys/bus/pci/devices/0000:01:00.1/class": "0x040300\n",
		}, known: true},
		{name: "no PCI device list"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeHost(t, tt.files)
			found, known := NvidiaPCIDevices()
			assert.Equal(t, tt.wantFound, found)
			assert.Equal(t, tt.known, known)
		})
	}
}

func TestNvidiaCDIProblem(t *testing.T) {
	spec := "cdiVersion: 0.5.0\nkind: nvidia.com/gpu\ndevices:\n- name: \"0\"\n- name: GPU-aaa\n- name: all\n" +
		"containerEdits:\n  mounts:\n  - hostPath: /usr/lib64/libcuda.so.550.54.15\n"
	tests := []struct {
		name    string
		files   map[string]string
		devices []string
		driver  string
		want    string
	}{
		{name: "ready by index, UUID and all", files: map[string]string{"/etc/cdi/nvidia.yaml": spec},
			devices: []string{"0", "GPU-aaa"}, driver: "550.54.15"},
		{name: "nvidia-cdi-refresh's JSON spec", files: map[string]string{"/var/run/cdi/nvidia.json": `{"kind":"nvidia.com/gpu","devices":[{"name":"all"}]}`},
			devices: []string{"all"}},
		{name: "no spec", devices: []string{"all"}, want: "no CDI spec"},
		{name: "another vendor's spec", files: map[string]string{"/etc/cdi/intel.yaml": "kind: intel.com/gpu\n"}, devices: []string{"all"}, want: "no CDI spec"},
		{name: "written for an older driver", files: map[string]string{"/etc/cdi/nvidia.yaml": spec},
			devices: []string{"all"}, driver: "570.86.10", want: "another driver"},
		{name: "a GPU the spec doesn't name", files: map[string]string{"/etc/cdi/nvidia.yaml": spec},
			devices: []string{"1"}, driver: "550.54.15", want: `no device "1"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeHost(t, tt.files)
			got := NvidiaCDIProblem(tt.devices, tt.driver)
			if tt.want == "" {
				assert.Empty(t, got)
			} else {
				assert.Contains(t, got, tt.want)
			}
		})
	}
}

func TestPreparePodmanGPU(t *testing.T) {
	tests := []struct {
		name         string
		hasCtk       bool
		managers     []string
		oneStrategy  bool
		wantCommands []string
		wantErr      string
	}{
		{name: "toolkit installed: only the spec", hasCtk: true,
			wantCommands: []string{"/usr/bin/nvidia-ctk --quiet cdi generate --output=/etc/cdi/nvidia.yaml --device-name-strategy=index --device-name-strategy=uuid"}},
		{name: "a toolkit before 1.15 takes one naming strategy", hasCtk: true, oneStrategy: true,
			wantCommands: []string{
				"/usr/bin/nvidia-ctk --quiet cdi generate --output=/etc/cdi/nvidia.yaml --device-name-strategy=index --device-name-strategy=uuid",
				"/usr/bin/nvidia-ctk cdi generate --output=/etc/cdi/nvidia.yaml",
			}},
		{name: "RHEL: the toolkit from NVIDIA's dnf repository", managers: []string{"dnf"},
			wantCommands: []string{"dnf install -y -q nvidia-container-toolkit", "cdi generate"}},
		{name: "Ubuntu: the toolkit from NVIDIA's apt repository", managers: []string{"apt-get"},
			wantCommands: []string{"apt-get install -y -qq nvidia-container-toolkit", "cdi generate"}},
		{name: "no package manager it knows", wantErr: "neither dnf nor apt-get"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			prev := []any{lookNvidiaCtk, lookCommand, runRoot}
			t.Cleanup(func() {
				lookNvidiaCtk = prev[0].(func() (string, error))
				lookCommand = prev[1].(func(string) (string, error))
				runRoot = prev[2].(func(...string) error)
			})
			hasCtk := tt.hasCtk
			lookNvidiaCtk = func() (string, error) {
				if !hasCtk {
					return "", errors.New("not found")
				}
				return "/usr/bin/nvidia-ctk", nil
			}
			lookCommand = func(name string) (string, error) {
				for _, m := range tt.managers {
					if m == name {
						return "/usr/bin/" + name, nil
					}
				}
				return "", errors.New("not found")
			}
			var commands []string
			runRoot = func(args ...string) error {
				command := strings.Join(args, " ")
				commands = append(commands, command)
				if strings.Contains(command, "nvidia-container-toolkit") && strings.Contains(command, "install -y") {
					hasCtk = true
				}
				if tt.oneStrategy && strings.Contains(command, "--device-name-strategy") {
					return errors.New("flag provided but not defined")
				}
				return nil
			}

			err := PreparePodmanGPU()
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			require.Len(t, commands, len(tt.wantCommands))
			for i, want := range tt.wantCommands {
				assert.Contains(t, commands[i], want)
			}
		})
	}
}
