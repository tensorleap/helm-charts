package docker

import (
	"bufio"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/docker/cli/cli/command"
	"github.com/docker/cli/cli/config"
	"github.com/docker/cli/cli/flags"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/image"
	"github.com/docker/docker/client"
	"github.com/spf13/pflag"
	"github.com/tensorleap/helm-charts/pkg/log"
)

type Client = client.APIClient

// NewClient returns a client for the install's container engine (Docker or
// Podman), choosing the engine first if this process hasn't yet.
func NewClient(ctx context.Context) (Client, error) {
	if err := EnsureEngine(ctx); err != nil {
		return nil, err
	}
	return newDefaultClient()
}

// newDefaultClient follows $DOCKER_HOST and the docker context, like the docker
// CLI. A copy of the function from github.com/k3d-io/k3d/v5/pkg/runtimes/docker/util.go but with our log level.
func newDefaultClient() (Client, error) {
	dockerCli, err := command.NewDockerCli(command.WithStandardStreams())
	if err != nil {
		return nil, fmt.Errorf("failed to create new docker CLI with standard streams: %w", err)
	}

	newClientOpts := flags.NewClientOptions()
	newClientOpts.LogLevel = log.GetLevel().String() // this is needed, as the following Initialize() call will set a new log level on the global logrus instance

	flagset := pflag.NewFlagSet("docker", pflag.ContinueOnError)
	newClientOpts.InstallFlags(flagset)
	newClientOpts.SetDefaultOptions(flagset)

	err = dockerCli.Initialize(newClientOpts)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize docker CLI: %w", err)
	}

	return dockerCli.Client(), nil
}

func LoadingImages(dockerClient Client, reader io.Reader) error {
	log.Info("Loading images...")
	if IsPodman() {
		plain, err := gunzipIfCompressed(reader)
		if err != nil {
			return fmt.Errorf("reading the images archive: %w", err)
		}
		reader = plain
	}
	res, err := dockerClient.ImageLoad(context.Background(), reader, false)
	if err != nil {
		return err
	}
	defer res.Body.Close()

	_, err = io.Copy(log.VerboseLogger.Out, res.Body)
	if err != nil {
		return err
	}
	log.Info("Images loaded")

	return nil
}

// gunzipIfCompressed returns reader's content decompressed when it is gzipped.
// Podman's API copies a whole image archive to its TMPDIR, then writes a
// decompressed copy of a gzipped one before loading it; sending the plain
// archive spares that copy, a third of the load's temporary space.
func gunzipIfCompressed(reader io.Reader) (io.Reader, error) {
	buffered := bufio.NewReader(reader)
	magic, err := buffered.Peek(2)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if len(magic) < 2 || magic[0] != 0x1f || magic[1] != 0x8b {
		return buffered, nil
	}
	return gzip.NewReader(buffered)
}

const maxRetries = 3

// retryDelay is a variable so tests don't have to wait it out.
var retryDelay = 10 * time.Second

// isRateLimitError checks if the error is related to rate limiting
func isRateLimitError(err error) bool {
	if err == nil {
		return false
	}
	errStr := err.Error()
	return strings.Contains(errStr, "too many requests") ||
		strings.Contains(strings.ToLower(errStr), "toomanyrequests") ||
		strings.Contains(errStr, "rate limit") ||
		strings.Contains(errStr, "429") ||
		strings.Contains(errStr, "quota exceeded")
}

// DownloadDockerImages pulls imageNames and saves them, gzipped, to outputFile.
// pullFrom, when set, names the reference to pull each image from instead (e.g.
// our mirror of a vendor image); the pulled image is tagged with its original
// name before saving, so the file keeps the names the cluster asks for.
func DownloadDockerImages(dockerCli Client, imageNames []string, outputFile io.Writer, pullFrom func(image string) string) error {
	pullNames := imageNames
	retagged := map[string]string{} // pulled reference -> original name
	if pullFrom != nil {
		pullNames = make([]string, 0, len(imageNames))
		for _, imageName := range imageNames {
			source := pullFrom(imageName)
			if source != imageName {
				retagged[source] = imageName
			}
			pullNames = append(pullNames, source)
		}
	}

	err := PullDockerImages(dockerCli, pullNames)
	if err != nil {
		return err
	}
	for source, imageName := range retagged {
		if err := TagImage(context.Background(), dockerCli, source, imageName); err != nil {
			return err
		}
	}
	if len(retagged) > 0 {
		if err := EnsureImagesExists(dockerCli, imageNames); err != nil {
			return err
		}
	}

	log.Info("Saving images...")
	out, err := dockerCli.ImageSave(context.Background(), imageNames)
	if err != nil {
		return fmt.Errorf("it appears that some images failed to pull: %v", err)
	}
	defer out.Close()

	gzipWriter := gzip.NewWriter(outputFile)
	defer gzipWriter.Close()
	_, err = io.Copy(gzipWriter, out)
	if err != nil {
		return err
	}

	log.Info("Saved images")
	return nil
}

// PullDockerImages pulls images with rate limiting per registry without saving
func PullDockerImages(dockerCli Client, imageNames []string) error {
	pullerLimiter, err := NewPullerLimiter(imageNames)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Buffered: errors are only read after wg.Wait(), so an unbuffered send
	// would block the failing goroutine forever and hang the whole pull.
	errChan := make(chan error, len(imageNames))
	breakLoop := false
	wg := sync.WaitGroup{}

	// Send whatever `docker login` stored for each registry, as the docker CLI
	// does: anonymous pulls from public ECR share a monthly data quota per source
	// IP, which shared CI runners run out of.
	dockerConfig := config.LoadDefaultConfigFile(io.Discard)

	for _, imageName := range imageNames {
		if breakLoop {
			break
		}
		wg.Add(1)

		cancelWithError := func(err error) {
			errChan <- err
			cancel()
			breakLoop = true
		}
		go func(imageName string) {
			defer wg.Done()
			limiter, err := pullerLimiter.GetLimiter(imageName)
			if err != nil {
				cancelWithError(fmt.Errorf("failed to get limiter for image %s: %w", imageName, err))
				return
			}
			limiter.Acquire()
			defer limiter.Release()

			for attempt := 1; attempt <= maxRetries; attempt++ {
				if ctx.Err() != nil {
					breakLoop = true
					break
				}
				limiter.WaitIfOverLimit()

				log.Printf("Pulling image: %s (attempt %d/%d)\n", imageName, attempt, maxRetries)
				registryAuth, authErr := command.RetrieveAuthTokenFromImage(dockerConfig, imageName)
				if authErr != nil {
					registryAuth = "" // pull anonymously
				}
				out, err := dockerCli.ImagePull(ctx, imageName, image.PullOptions{RegistryAuth: registryAuth})
				if err == nil {
					defer out.Close() // Ensure the output stream is closed

					// A failed pull still answers 200; the error (e.g. public ECR's
					// "TOOMANYREQUESTS: Data limit exceeded") is only in the stream.
					err = pullStreamError(out)
					if err == nil {
						log.Println("Pulled", imageName)
						break
					}
					if isRateLimitError(err) {
						log.Printf("Rate limit detected for image '%s', limiting to 1 pull per registry", imageName)
						limiter.SetLimit(1)
					}
				}

				log.Printf("Failed to pull image: %s (attempt %d/%d), error: %v\n", imageName, attempt, maxRetries, err)
				if attempt < maxRetries {
					time.Sleep(retryDelay)
				} else {
					cancelWithError(fmt.Errorf("failed to pull image %s after %d attempts: %w", imageName, maxRetries, err))
					break
				}
			}
		}(imageName)
	}

	wg.Wait()

	select {
	case err := <-errChan:
		return fmt.Errorf("pull operations were stopped due to an error: %v", err)
	default:
		log.Println("All images pulled successfully.")
	}

	// Verify all images were pulled successfully
	err = EnsureImagesExists(dockerCli, imageNames)
	if err != nil {
		return err
	}

	return nil
}

// pullStreamError reads a pull's JSON message stream to the end and returns the
// first error Docker reported in it, if any.
func pullStreamError(stream io.Reader) error {
	decoder := json.NewDecoder(stream)
	for {
		var message struct {
			Error       string `json:"error"`
			ErrorDetail *struct {
				Message string `json:"message"`
			} `json:"errorDetail"`
		}
		err := decoder.Decode(&message)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("reading the pull output: %w", err)
		}
		if message.ErrorDetail != nil && message.ErrorDetail.Message != "" {
			return errors.New(message.ErrorDetail.Message)
		}
		if message.Error != "" {
			return errors.New(message.Error)
		}
	}
}

func trimDefaultRegistry(imageName string) string {
	if strings.HasPrefix(imageName, "docker.io/library/") {
		return strings.TrimPrefix(imageName, "docker.io/library/")
	}
	if strings.HasPrefix(imageName, "docker.io/") {
		return strings.TrimPrefix(imageName, "docker.io/")
	}
	return imageName
}

func GetExistedAndNotExistedImages(dockerCli client.APIClient, imageNames []string) (foundImages []string, notFoundImages []string, err error) {
	var allLocalImages []image.Summary
	allLocalImages, err = dockerCli.ImageList(context.Background(), image.ListOptions{})
	if err != nil {
		err = fmt.Errorf("error listing Docker images: %v", err)
		return
	}

	foundImages, notFoundImages = splitImagesByTags(imageNames, allLocalImages)
	return
}

// normalizeImageName drops the parts Docker leaves out of Docker Hub names
// ("docker.io/", "library/"), so Docker and Podman tags compare equal.
func normalizeImageName(imageName string) string {
	return strings.TrimPrefix(trimDefaultRegistry(imageName), "library/")
}

// splitImagesByTags matches image names against the engine's tags by exact
// name. Docker lists Docker Hub images without "docker.io/" (rancher/x:tag);
// Podman keeps it (docker.io/rancher/x:tag), so both forms match.
func splitImagesByTags(imageNames []string, localImages []image.Summary) (found, notFound []string) {
	tags := map[string]bool{}
	for _, img := range localImages {
		for _, tag := range img.RepoTags {
			tags[normalizeImageName(tag)] = true
		}
	}
	for _, imageName := range imageNames {
		if tags[normalizeImageName(imageName)] {
			found = append(found, imageName)
		} else {
			notFound = append(notFound, imageName)
		}
	}
	return found, notFound
}

func EnsureImagesExists(dockerCli client.APIClient, imageNames []string) error {

	_, notFoundImages, err := GetExistedAndNotExistedImages(dockerCli, imageNames)

	if err != nil {
		return err
	}
	if len(notFoundImages) > 0 {
		return fmt.Errorf("images not found: %v", notFoundImages)
	}
	return nil
}

// TryRemoveContainer stops and removes a Docker container by name. Best-effort:
// returns nil if the container doesn't exist or removal fails gracefully.
func TryRemoveContainer(ctx context.Context, containerName string) error {
	dockerClient, err := NewClient(ctx)
	if err != nil {
		return nil
	}

	timeout := 10
	_ = dockerClient.ContainerStop(ctx, containerName, container.StopOptions{Timeout: &timeout})
	err = dockerClient.ContainerRemove(ctx, containerName, container.RemoveOptions{Force: true})
	if err != nil && !client.IsErrNotFound(err) {
		return fmt.Errorf("failed to remove container %s: %w", containerName, err)
	}
	return nil
}

func RemoveImages(dockerCli client.APIClient, imageNames []string) error {
	existedImages, _, err := GetExistedAndNotExistedImages(dockerCli, imageNames)
	if err != nil {
		return err
	}

	for _, imageName := range existedImages {

		log.Printf("Removing image: %s\n", imageName)

		_, err := dockerCli.ImageRemove(context.Background(), imageName, image.RemoveOptions{})
		if err != nil {
			log.Warnf("failed to remove image %s: %v", imageName, err)
		}
	}
	return nil
}
