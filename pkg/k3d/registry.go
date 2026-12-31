package k3d

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/AlecAivazis/survey/v2"
	dockerimage "github.com/docker/docker/api/types/image"
	"github.com/docker/docker/api/types/registry"
	"github.com/tensorleap/helm-charts/pkg/docker"
	"github.com/tensorleap/helm-charts/pkg/local"
	"github.com/tensorleap/helm-charts/pkg/log"
	"github.com/tensorleap/helm-charts/pkg/utils"
)

var (
	REQUIRED_MEMORY         int64 = 6227000000
	REQUIRED_MEMORY_PRETTY        = "6Gb"
	REQUIRED_STORAGE_KB     int64
	REQUIRED_STORAGE_PRETTY string
)

func init() {
	REQUIRED_STORAGE_KB = INSTALLATION_STORAGE_REQUIRED_GB * 1024 * 1024
	REQUIRED_STORAGE_PRETTY = fmt.Sprintf("%dGb", INSTALLATION_STORAGE_REQUIRED_GB)
}

const (
	CONTAINER_NAME             = "k3d-tensorleap-server-0"
	MAX_CONCURRENT_CACHE_IMAGE = 2
	PUSH_IMAGE_RETRY           = 3
)

type RegistryTagListResponse struct {
	Name string
	Tags []string
}

// IsRegistryReady checks if the Zot registry is reachable at the given port
func IsRegistryReady(ctx context.Context, regPort string) (bool, error) {
	url := fmt.Sprintf("http://127.0.0.1:%s/v2/", regPort)
	resp, err := http.Get(url)
	if err != nil {
		return false, nil
	}
	defer resp.Body.Close()
	return resp.StatusCode == 200, nil
}

// WaitForRegistry waits for the in-cluster Zot registry to become reachable
func WaitForRegistry(ctx context.Context, regPort string) error {
	return utils.WaitForCondition(func() (bool, error) {
		return IsRegistryReady(ctx, regPort)
	}, 5*time.Second, 3*time.Minute)
}

func isImageInRegistry(ctx context.Context, image string, regPort string) (bool, error) {
	imageParts := strings.SplitN(image, ":", 2)
	imageTag := imageParts[1]
	urlLength := strings.IndexRune(imageParts[0], '/')
	imageFullPath := imageParts[0][urlLength:]
	tagsListUrl := fmt.Sprintf("http://127.0.0.1:%s/v2%s/tags/list", regPort, imageFullPath)

	resp, err := http.Get(tagsListUrl)
	if err != nil {
		// In arirgap mode, the registry will return EOF when the image is not found
		if strings.HasSuffix(err.Error(), "EOF") {
			return false, nil
		}
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 {
		return false, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return false, fmt.Errorf("local registry returned bad status code: %v", resp.StatusCode)
	}

	tagsListRaw, err := io.ReadAll(resp.Body)
	if err != nil {
		return false, err
	}

	tagsList := RegistryTagListResponse{}
	if err = json.Unmarshal(tagsListRaw, &tagsList); err != nil {
		return false, err
	}

	for _, tag := range tagsList.Tags {
		if tag == imageTag {
			return true, nil
		}
	}

	return false, nil
}

const maxRetries = 3
const retryDelay = 2 * time.Second

func PullingImage(ctx context.Context, dockerClient docker.Client, image string) error {
	var lastErr error

	for attempt := 1; attempt <= maxRetries; attempt++ {
		log.Printf("Pulling image '%s' (attempt %d/%d)\n", image, attempt, maxRetries)
		resp, err := dockerClient.ImagePull(ctx, image, dockerimage.PullOptions{})
		if err == nil {
			defer resp.Close() // Ensure the response is closed to avoid resource leaks

			// Discard the output or handle it as needed
			_, err = io.Copy(io.Discard, resp)
			if err == nil {
				log.Printf("Successfully pulled image '%s'\n", image)
				return nil
			}

			// If we encounter an error after successfully pulling, handle it here
			log.Printf("Failed to read response for image '%s': %v\n", image, err)
			lastErr = err
		} else {
			log.Printf("Failed to pull image '%s': %v\n", image, err)
			lastErr = err
		}

		if attempt < maxRetries {
			log.Printf("Retrying in %s...\n", retryDelay)
			time.Sleep(retryDelay)
		}
	}

	// If all attempts fail, return the last encountered error
	return fmt.Errorf("failed to pull image '%s' after %d attempts: %w", image, maxRetries, lastErr)
}

func CacheImage(ctx context.Context, dockerClient docker.Client, image string, regPort string) error {
	targetImage := fmt.Sprintf(
		"127.0.0.1:%s%s",
		regPort,
		strings.TrimLeftFunc(image, func(r rune) bool {
			return r != '/'
		}),
	)

	if err := dockerClient.ImageTag(ctx, image, targetImage); err != nil {
		return err
	}

	retry := PUSH_IMAGE_RETRY
	for {
		resp, err := dockerClient.ImagePush(ctx, targetImage, dockerimage.PushOptions{
			// A valid, empty login: Docker ignores a header it can't decode,
			// but Podman rejects it.
			RegistryAuth: emptyRegistryAuth(),
		})
		if err != nil {
			return fmt.Errorf("docker failed to push the image '%s': %w", targetImage, err)
		}
		defer resp.Close()

		log.Infof("Pushing image '%s'\n", targetImage)

		pushImageOutput, err := io.ReadAll(resp)
		if err != nil {
			return fmt.Errorf("couldn't get docker output: %v", err)
		}

		imageAlreadyInRegistry, err := isImageInRegistry(ctx, image, regPort)
		if err != nil {
			return fmt.Errorf("failed to re-check image(%s) existents", image)
		}

		if !imageAlreadyInRegistry {

			if retry > 0 {
				retry--
				time.Sleep(10 * time.Second)
				log.Warnf("Retry to push image %s ", image)
				continue
			}
			log.Warnf("Failed to push image (%s), see docker output bellow:", image)
			log.Info(string(pushImageOutput))
			return fmt.Errorf("check docker output above, consider to try again on connection error")
		}
		log.Printf("Pushed image '%s'\n", targetImage)
		break
	}

	return nil
}

// emptyRegistryAuth is an encoded empty login for the X-Registry-Auth header.
func emptyRegistryAuth() string {
	encoded, err := registry.EncodeAuthConfig(registry.AuthConfig{})
	if err != nil {
		return ""
	}
	return encoded
}

func CacheImagesInParallel(ctx context.Context, images []string, regPort string, isAirgap bool, imageCachingMethod string) error {

	imagesNotInRegistry := []string{}
	for _, img := range images {
		imageInRegistry, err := isImageInRegistry(ctx, img, regPort)
		if err != nil {
			return fmt.Errorf("failed to check if image %s is in registry: %s", img, err)
		}
		if !imageInRegistry {
			imagesNotInRegistry = append(imagesNotInRegistry, img)
		} else {
			log.Infof("Image already cached '%s'\n", img)
		}
	}

	dockerClient, err := docker.NewClient(ctx)
	if err != nil {
		return err
	}
	if !isAirgap && len(imagesNotInRegistry) > 0 {
		log.Info("Downloading docker images...")
		if err := docker.PullDockerImages(dockerClient, imagesNotInRegistry); err != nil {
			return fmt.Errorf("failed to pull images: %w", err)
		}
	}

	tm := utils.NewTaskManager(MAX_CONCURRENT_CACHE_IMAGE)
	for _, img := range imagesNotInRegistry {
		tm.Add()
		go func(img string) {
			defer tm.Done()
			if err := CacheImage(ctx, dockerClient, img, regPort); err != nil {
				log.SendCloudReport("error", "Failed caching image", "Failed", &map[string]interface{}{"image": img, "error": err.Error()})
				log.Fatalf("failed to cache %s: %s", img, err)
			}
		}(img)
	}
	tm.Wait()
	log.SendCloudReport("info", "Successfully cached images in parallel", "Running", nil)
	return nil
}

// CheckEngineRequirements checks the container engine (Docker or Podman) has
// the memory and free storage an install needs, and asks whether to go on when
// it doesn't. It talks to the engine's API only: no docker command is needed.
func CheckEngineRequirements(ctx context.Context, checkRequirementImage string, isAirgap bool, imageCaching ImageCachingMethod) error {
	if os.Getenv("DISABLE_DOCKER_CHECKS") == "true" {
		return nil
	}
	engineClient, err := docker.NewClient(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = engineClient.Close() }()
	engine := docker.EngineName()

	log.Printf("Checking %s memory limits...\n", engine)
	engineInfo, err := engineClient.Info(ctx)
	if err != nil {
		return fmt.Errorf("reading %s info: %w", engine, err)
	}
	log.Printf("%s has %dGb memory available.\n", engine, engineInfo.MemTotal/(1024*1024*1024))

	log.Printf("Checking %s storage limits...\n", engine)
	log.Printf("%s data root: %s\n", engine, engineInfo.DockerRootDir)

	if !isAirgap {
		if err := docker.PullImage(ctx, checkRequirementImage); err != nil {
			return fmt.Errorf("pulling the storage check image: %w", err)
		}
	}

	volumesDisk, err := measureVolumesDisk(ctx, checkRequirementImage)
	if err != nil {
		log.Warnf("Failed checking %s storage: %s", engine, err)
		return askToContinueWithStorageIssue(fmt.Sprintf("Unable to check %s storage. Do you want to continue anyway?", engine))
	}
	dataDir := local.GetServerDataDir()
	var dataDisk *disk
	if imageCaching == ImageCachingLocalVolume {
		if dataDisk, err = measureDataDirDisk(ctx, dataDir); err != nil {
			log.Warnf("Could not check the free storage of the Tensorleap data dir: %s", err)
		}
	}
	checkDataDisk := dataDisk != nil && !dataDisk.sameAs(volumesDisk)

	var engineLow, dataDirLow bool
	log.Printf("%s has %dGb free storage available (%dGb total).\n", engine, volumesDisk.freeKB/kbPerGB, volumesDisk.totalKB/kbPerGB)
	if checkDataDisk {
		log.Printf("Tensorleap data dir %s has %dGb free storage available (%dGb total).\n", dataDir, dataDisk.freeKB/kbPerGB, dataDisk.totalKB/kbPerGB)
	}
	if engineInfo.MemTotal < REQUIRED_MEMORY {
		log.Printf("Please increase %s memory limit to at least %s\n", engine, REQUIRED_MEMORY_PRETTY)
		engineLow = true
	}
	if volumesDisk.freeKB < REQUIRED_STORAGE_KB {
		log.Printf("Please increase %s storage limit, tensorleap requires at least %s free storage\n", engine, REQUIRED_STORAGE_PRETTY)
		engineLow = true
	}
	if checkDataDisk && dataDisk.freeKB < REQUIRED_STORAGE_KB {
		log.Printf("Please free up storage in %s, or choose another disk with --data-dir, tensorleap requires at least %s free storage there\n", dataDir, REQUIRED_STORAGE_PRETTY)
		dataDirLow = true
	}
	if engineLow {
		return askToContinueWithStorageIssue(fmt.Sprintf("%s resources are below recommended levels. Do you want to continue anyway?", engine))
	}
	if dataDirLow {
		return askToContinueWithStorageIssue("Free storage in the Tensorleap data dir is below the recommended level. Do you want to continue anyway?")
	}
	return nil
}

// parseDfOutput reads `df -P`, which looks like:
//
//	Filesystem           1024-blocks    Used Available Capacity Mounted on
//	overlay              345672852  98074428 229966016  30% /
func parseDfOutput(output string) (totalKB, freeKB int64, err error) {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	if len(lines) < 2 {
		return 0, 0, fmt.Errorf("unexpected df output: %q", output)
	}
	fields := strings.Fields(lines[len(lines)-1])
	if len(fields) < 4 {
		return 0, 0, fmt.Errorf("unexpected df output: %q", output)
	}
	totalKB, err = strconv.ParseInt(fields[1], 10, 64)
	if err != nil {
		return 0, 0, fmt.Errorf("parsing df total %q: %w", fields[1], err)
	}
	freeKB, err = strconv.ParseInt(fields[3], 10, 64)
	if err != nil {
		return 0, 0, fmt.Errorf("parsing df available %q: %w", fields[3], err)
	}
	return totalKB, freeKB, nil
}

func askToContinueWithStorageIssue(message string) error {
	if os.Getenv("TL_USE_DEFAULT_OPTION") == "true" {
		log.Warnf("%s (auto-continuing in non-interactive mode)", message)
		return nil
	}
	if err := local.RequireTerminal("whether to continue with low resources",
		"increase them, or pass --yes to continue anyway"); err != nil {
		return err
	}
	prompt := survey.Confirm{
		Message: message,
		Default: false,
	}
	var continueAnyway bool
	if err := survey.AskOne(&prompt, &continueAnyway); err != nil {
		return err
	}
	if !continueAnyway {
		return errors.New("not enough resources")
	}
	return nil
}
