package server

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/tensorleap/helm-charts/pkg/log"
)

const pythonWheelSuffix = ".whl"

var (
	ErrPythonPackagesDirNotFound   = errors.New("python packages folder not found")
	ErrPythonPackagesDirUnreadable = errors.New("python packages folder cannot be read")
	ErrPythonPackagesDirEmpty      = errors.New("no wheel files in python packages folder")
	ErrPythonPackagesDirPath       = errors.New("python packages folder path cannot contain ':'")
)

type PythonPackagesDirError struct {
	Kind error
	Path string
}

func (e *PythonPackagesDirError) Error() string {
	switch e.Kind {
	case ErrPythonPackagesDirNotFound:
		return fmt.Sprintf("Packages folder not found: %s", e.Path)
	case ErrPythonPackagesDirUnreadable:
		return fmt.Sprintf("Packages folder cannot be read by Tensorleap: %s", e.Path)
	case ErrPythonPackagesDirEmpty:
		return fmt.Sprintf("No wheel files (.whl) in %s", e.Path)
	}
	return fmt.Sprintf("%s: %s", e.Kind, e.Path)
}

func (e *PythonPackagesDirError) Unwrap() error {
	return e.Kind
}

func CountPythonWheels(dir string) (int, error) {
	info, err := os.Stat(dir)
	if errors.Is(err, fs.ErrNotExist) || (err == nil && !info.IsDir()) {
		return 0, &PythonPackagesDirError{Kind: ErrPythonPackagesDirNotFound, Path: dir}
	}
	if err != nil {
		return 0, &PythonPackagesDirError{Kind: ErrPythonPackagesDirUnreadable, Path: dir}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, &PythonPackagesDirError{Kind: ErrPythonPackagesDirUnreadable, Path: dir}
	}
	wheels := 0
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), pythonWheelSuffix) {
			continue
		}
		file, err := os.Open(filepath.Join(dir, entry.Name()))
		if err != nil {
			return 0, &PythonPackagesDirError{Kind: ErrPythonPackagesDirUnreadable, Path: dir}
		}
		_ = file.Close()
		wheels++
	}
	if wheels == 0 {
		return 0, &PythonPackagesDirError{Kind: ErrPythonPackagesDirEmpty, Path: dir}
	}
	return wheels, nil
}

func InitPythonPackagesDir(dir string) (string, error) {
	if dir == "" {
		return "", nil
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("failed to resolve python packages folder %s: %w", dir, err)
	}
	if strings.Contains(absDir, ":") {
		return "", &PythonPackagesDirError{Kind: ErrPythonPackagesDirPath, Path: absDir}
	}
	wheels, err := CountPythonWheels(absDir)
	if errors.Is(err, ErrPythonPackagesDirEmpty) {
		log.Warnf("%s", err)
		return absDir, nil
	}
	if err != nil {
		return "", err
	}
	log.Infof("Packages folder: %s — %d wheel files", absDir, wheels)
	return absDir, nil
}
