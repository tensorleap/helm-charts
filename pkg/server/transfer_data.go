package server

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"

	"github.com/AlecAivazis/survey/v2"
	"github.com/tensorleap/helm-charts/pkg/local"
	"github.com/tensorleap/helm-charts/pkg/log"
)

func TransferData(ctx context.Context) (isTransfer bool, err error) {
	previousDataPath := local.GetPreviousServerDataDir()
	currentDataPath := local.GetServerDataDir()

	if previousDataPath == currentDataPath || previousDataPath == "" {
		return false, nil
	}

	previousStatus, err := local.CheckDirectoryStatus(previousDataPath)
	if !previousStatus.Exists {
		return false, nil
	}

	if err != nil {
		msg := fmt.Sprintf("Unable to access the potential previous storage directory (%s). This can be ignored if this is the first installation. Do you want to continue?", previousDataPath)
		isContinue, confirmErr := confirm(msg, true, previousDataPath, currentDataPath)
		if confirmErr != nil {
			return false, confirmErr
		}
		if !isContinue {
			return false, fmt.Errorf("failed accessing previous storage: %v", err)
		}
		return false, nil
	}

	if !holdsData(previousDataPath) {
		return false, nil
	}

	currentStatus, err := local.CheckDirectoryStatus(currentDataPath)
	if err != nil {
		return false, fmt.Errorf("failed to check current storage directory: %v", err)
	}

	if currentStatus.Exists {
		msg := fmt.Sprintf("The storage directory has changed from '%s' to '%s'. but the current storage directory already exists, do you want to overwrite it with previous storage directory?", previousDataPath, currentDataPath)
		isOverride, confirmErr := confirm(msg, false, previousDataPath, currentDataPath)
		if confirmErr != nil {
			return false, confirmErr
		}
		if !isOverride {
			return false, nil
		}

		log.Printf("Removing current storage directory: %s", currentDataPath)
		err := local.RemoveDirectory(currentStatus)
		if err != nil {
			return false, fmt.Errorf("failed to remove current storage directory: %v", err)
		}
	} else {
		msg := fmt.Sprintf("The storage directory has changed from '%s' to '%s'. The storage will be transferred and server reinstall. Do you want to continue?", previousDataPath, currentDataPath)
		isContinue, confirmErr := confirm(msg, true, previousDataPath, currentDataPath)
		if confirmErr != nil {
			return false, confirmErr
		}
		if !isContinue {
			return false, fmt.Errorf("not continuing with storage transfer")
		}
	}

	err = Uninstall(ctx, false, false, false)
	if err != nil {
		return false, fmt.Errorf("failed to uninstall: %v", err)
	}

	// The container image cache is a derivative of the local registry and is
	// re-pulled by the install that follows, so drop it rather than move
	// gigabytes of root-owned image layers whose ownership a copy can lose.
	cacheDir := filepath.Join(previousDataPath, local.CONTAINERD_DIR_NAME)
	log.Printf("Dropping container image cache %s (rebuilt from the local registry on install)", cacheDir)
	if err := local.RemovePath(cacheDir); err != nil {
		return false, fmt.Errorf("failed to drop image cache %s: %w", cacheDir, err)
	}

	log.Printf("Moving storage from %s to %s", previousDataPath, currentDataPath)
	if err := local.MoveOrCopyDirectory(previousStatus, currentStatus); err != nil {
		return false, fmt.Errorf("failed to move storage: %v", err)
	}

	return true, nil
}

var errFileFound = errors.New("file found")

// `leap server prepare` creates the whole tree empty, so an existing dir may hold
// nothing to move. Anything unreadable counts as data.
func holdsData(dataDir string) bool {
	for _, dir := range []string{local.STORAGE_DIR_NAME, local.MANIFEST_DIR_NAME, local.REGISTRY_DIR_NAME} {
		err := filepath.WalkDir(filepath.Join(dataDir, dir), func(_ string, entry fs.DirEntry, err error) error {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			if !entry.IsDir() {
				return errFileFound
			}
			return nil
		})
		if err != nil {
			return true
		}
	}
	return false
}

// confirm asks before moving data between storage directories. --yes does not
// answer it: both answers can lose data, so the user has to choose.
func confirm(msg string, def bool, previousDataPath, currentDataPath string) (bool, error) {
	if err := local.RequireTerminal(fmt.Sprintf("whether to move Tensorleap data from %s to %s", previousDataPath, currentDataPath),
		"run this in a terminal, or keep the current --data-dir"); err != nil {
		return false, err
	}
	err := survey.AskOne(&survey.Confirm{
		Message: msg,
		Default: def,
	}, &def)
	return def, err
}
