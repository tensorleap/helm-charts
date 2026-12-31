package k3d

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/tensorleap/helm-charts/pkg/docker"
	"github.com/tensorleap/helm-charts/pkg/local"
	"github.com/tensorleap/helm-charts/pkg/log"
)

// fakeEngineAPI answers the calls of CheckEngineRequirements. A container that
// measures a volume prints volume; one that measures its own files prints ownFiles.
func fakeEngineAPI(t *testing.T, volume, ownFiles string) {
	t.Helper()
	var output string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/_ping"):
			w.Header().Set("Api-Version", "1.46")
		case strings.HasSuffix(r.URL.Path, "/info"):
			_, _ = io.WriteString(w, `{"MemTotal": 68719476736, "DockerRootDir": "/new-disk/docker"}`)
		case strings.HasSuffix(r.URL.Path, "/containers/create"):
			var body struct{ Volumes map[string]struct{} }
			_ = json.NewDecoder(r.Body).Decode(&body)
			output = ownFiles
			if len(body.Volumes) == 1 {
				output = volume
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"Id": "check"}`)
		case strings.HasSuffix(r.URL.Path, "/wait"):
			_, _ = io.WriteString(w, `{"StatusCode": 0}`)
		case strings.HasSuffix(r.URL.Path, "/logs"):
			header := make([]byte, 8)
			header[0] = 1
			binary.BigEndian.PutUint32(header[4:], uint32(len(output)))
			_, _ = w.Write(append(header, output...))
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	t.Cleanup(srv.Close)
	host := "tcp://" + srv.Listener.Addr().String()
	t.Setenv("DOCKER_HOST", host)
	docker.SelectEngine(docker.Choice{Engine: docker.EngineDocker, Host: host}, nil)
	t.Cleanup(docker.ResetEngine)
}

// fakeDataDirDisk makes the host's stat and df describe one disk.
func fakeDataDirDisk(t *testing.T, output string) {
	t.Helper()
	bin := t.TempDir()
	device, df, _ := strings.Cut(output, "\n")
	for name, text := range map[string]string{"stat": device + "\n", "df": df} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\ncat <<'END'\n"+text+"END\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestCheckEngineRequirementsMeasuresTheDisksTheKubeletWatches(t *testing.T) {
	const (
		dockerLow  = "Please increase Docker storage limit"
		dataDirLow = "Please free up storage in /data/tensorleap"
	)
	disk := func(device string, totalGB, freeGB int64) string {
		return device + "\nFilesystem 1024-blocks Used Available Capacity Mounted on\n/dev/x " +
			strconv.FormatInt(totalGB*kbPerGB, 10) + " 1 " + strconv.FormatInt(freeGB*kbPerGB, 10) + " 1% /x\n"
	}
	tests := []struct {
		name                       string
		volumes, ownFiles, dataDir string
		want, notWant              []string
	}{
		{"BF-1497: all data moved to a disk with space, the old one nearly full",
			disk("7", 300, 279), disk("1", 580, 38), disk("7", 300, 279),
			[]string{"Docker has 279Gb free storage available (300Gb total)"}, []string{"Tensorleap data dir", dockerLow, dataDirLow}},
		{"BF-1497: Docker moved to a small disk, the old one has space",
			disk("7", 60, 50), disk("1", 580, 522), disk("1", 580, 522),
			[]string{"Docker has 50Gb free", dockerLow, "at least 65Gb"}, []string{dataDirLow}},
		{"only Docker moved, the data dir stays on the full disk",
			disk("7", 300, 279), disk("1", 580, 38), disk("1", 580, 38),
			[]string{"/data/tensorleap has 38Gb free", dataDirLow, "at least 65Gb"}, []string{dockerLow}},
		{"nothing moved, not enough space",
			disk("1", 580, 60), disk("1", 580, 60), disk("1", 580, 60),
			[]string{"Docker has 60Gb free", dockerLow, "at least 65Gb"}, []string{"Tensorleap data dir", dataDirLow}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeEngineAPI(t, tt.volumes, tt.ownFiles)
			fakeDataDirDisk(t, tt.dataDir)
			t.Setenv(local.DATA_DIR_ENV_NAME, "/data/tensorleap")
			t.Setenv("TL_USE_DEFAULT_OPTION", "true")
			var out bytes.Buffer
			log.VerboseLoggerOutputs.Add(&out)
			defer log.VerboseLoggerOutputs.Remove(&out)
			if err := CheckEngineRequirements(t.Context(), "alpine", true, ImageCachingLocalVolume); err != nil {
				t.Fatal(err)
			}
			for _, want := range tt.want {
				if !strings.Contains(out.String(), want) {
					t.Errorf("output lacks %q:\n%s", want, out.String())
				}
			}
			for _, notWant := range tt.notWant {
				if strings.Contains(out.String(), notWant) {
					t.Errorf("output has %q:\n%s", notWant, out.String())
				}
			}
		})
	}
}
