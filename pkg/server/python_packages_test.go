package server

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCountPythonWheels(t *testing.T) {
	root := t.TempDir()
	withWheels := filepath.Join(root, "python-packages")
	require.NoError(t, os.Mkdir(withWheels, 0o755))
	for _, name := range []string{"onnxruntime-1.17.1-cp310-cp310-manylinux_2_27_x86_64.whl", "PyYAML-6.0.1-py3-none-any.WHL", "notes.txt"} {
		require.NoError(t, os.WriteFile(filepath.Join(withWheels, name), []byte("x"), 0o644))
	}
	require.NoError(t, os.Mkdir(filepath.Join(withWheels, "nested.whl"), 0o755))
	empty := filepath.Join(root, "empty")
	require.NoError(t, os.Mkdir(empty, 0o755))
	file := filepath.Join(root, "file.whl")
	require.NoError(t, os.WriteFile(file, []byte("x"), 0o644))

	tests := []struct {
		name     string
		dir      string
		expected int
		kind     error
		message  string
	}{
		{name: "counts wheel files only", dir: withWheels, expected: 2},
		{name: "missing folder", dir: filepath.Join(root, "absent"), kind: ErrPythonPackagesDirNotFound, message: "Packages folder not found: " + filepath.Join(root, "absent")},
		{name: "a file is not a folder", dir: file, kind: ErrPythonPackagesDirNotFound, message: "Packages folder not found: " + file},
		{name: "folder without wheel files", dir: empty, kind: ErrPythonPackagesDirEmpty, message: "No wheel files (.whl) in " + empty},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			count, err := CountPythonWheels(tt.dir)
			if tt.kind == nil {
				require.NoError(t, err)
				assert.Equal(t, tt.expected, count)
				return
			}
			assert.ErrorIs(t, err, tt.kind)
			assert.EqualError(t, err, tt.message)
		})
	}

	t.Run("folder this account cannot read", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("permissions are not enforced for this account")
		}
		locked := filepath.Join(root, "locked")
		require.NoError(t, os.Mkdir(locked, 0o000))
		t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
		_, err := CountPythonWheels(locked)
		assert.ErrorIs(t, err, ErrPythonPackagesDirUnreadable)
		assert.EqualError(t, err, "Packages folder cannot be read by Tensorleap: "+locked)
	})
}

func TestInitPythonPackagesDir(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "lib-1.0-py3-none-any.whl"), []byte("x"), 0o644))
	empty := filepath.Join(root, "empty")
	require.NoError(t, os.Mkdir(empty, 0o755))

	tests := []struct {
		name     string
		dir      string
		expected string
		kind     error
	}{
		{name: "not set", dir: "", expected: ""},
		{name: "folder with wheels", dir: root, expected: root},
		{name: "folder without wheels is kept", dir: empty, expected: empty},
		{name: "missing folder stops the install", dir: filepath.Join(root, "absent"), kind: ErrPythonPackagesDirNotFound},
		{name: "path with a colon", dir: filepath.Join(root, "a:b"), kind: ErrPythonPackagesDirPath},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir, err := InitPythonPackagesDir(tt.dir)
			if tt.kind != nil {
				assert.ErrorIs(t, err, tt.kind)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.expected, dir)
		})
	}
}

func TestPythonPackagesDirMount(t *testing.T) {
	t.Run("not set leaves the cluster volumes unchanged", func(t *testing.T) {
		params := InstallationParams{DatasetVolumes: []string{"/data:/data"}}
		volumes := params.GetCreateK3sClusterParams().Volumes
		assert.Len(t, volumes, 2)
		assert.Equal(t, "/data:/data", volumes[1])
	})

	t.Run("set adds a read-only volume at the same path", func(t *testing.T) {
		params := InstallationParams{DatasetVolumes: []string{"/data:/data"}, PythonPackagesDir: "/data/python-packages"}
		volumes := params.GetCreateK3sClusterParams().Volumes
		assert.Equal(t, "/data/python-packages:/data/python-packages:ro", volumes[len(volumes)-1])
	})
}
