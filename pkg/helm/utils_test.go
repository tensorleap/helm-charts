package helm

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCreateTensorleapChartValues(t *testing.T) {
	t.Run("CreateTensorleapChartValues", func(t *testing.T) {
		params := &ServerHelmValuesParams{
			Gpu:                   true,
			LocalDataDirectories:  []string{"some/dir/path"},
			DisableDatadogMetrics: false,
			Domain:                "",
			Url:                   "",
			Tls: TLSParams{
				Enabled: false,
				Cert:    "",
				Key:     "",
			},
			HostName:         "nsa.gov",
			KeycloakEnabled:  true,
			PipIndexUrl:      "http://pypi.local/simple",
			PipExtraIndexUrl: "http://pypi2.local/simple",
		}

		expected := Record{
			"tensorleap-engine": Record{
				"gpu":                  params.Gpu,
				"gpu_count":            params.GpuCount,
				"localDataDirectories": params.LocalDataDirectories,
				"http_proxy":           "",
				"https_proxy":          "",
				"no_proxy":             "",
				"total_memory_bytes":   "",
				"total_memory_source":  "",
			},
			"tensorleap-node-server": Record{
				"enableKeycloak":         params.KeycloakEnabled,
				"disableAuth":            params.DisableAuth,
				"disableDatadogMetrics":  params.DisableDatadogMetrics,
				"installedServerVersion": params.InstalledServerVersion,
				"localBucketPath":        params.LocalBucketPath,
				"pipIndexUrl":            "http://pypi.local/simple",
				"pipExtraIndexUrl":       "http://pypi2.local/simple",
			},
			"global": Record{
				"domain":               "",
				"url":                  "",
				"proxyUrl":             "",
				"basePath":             "",
				"create_local_volumes": true,
				"storageClassName":     "",
				"keycloakx": Record{
					"enabled": true,
				},
				"tls": Record{
					"enabled": false,
					"cert":    "",
					"key":     "",
				},
			},
			"datadog": Record{
				"enabled": !params.DisableDatadogMetrics,
				"datadog": Record{
					"env": []map[string]string{
						{
							"name":  "DD_HOSTNAME",
							"value": params.HostName,
						},
					},
				},
			},
			"keycloakx": map[string]interface{}{
				"enabled": true,
			},
		}

		result, err := CreateTensorleapChartValues(params)
		assert.NoError(t, err)

		assert.Equal(t, expected, result)
	})

	t.Run("python packages folder and airgap", func(t *testing.T) {
		params := &ServerHelmValuesParams{HostName: "nsa.gov", PythonPackagesDir: "/data/python-packages", IsAirgap: true}
		result, err := CreateTensorleapChartValues(params)
		assert.NoError(t, err)
		assert.Equal(t, Record{"enabled": true, "path": "/data/python-packages"}, result["global"].(Record)["pythonPackages"])
		assert.Equal(t, true, result["tensorleap-node-server"].(Record)["isAirgap"])
	})

	t.Run("no python packages folder adds no values", func(t *testing.T) {
		result, err := CreateTensorleapChartValues(&ServerHelmValuesParams{HostName: "nsa.gov"})
		assert.NoError(t, err)
		assert.NotContains(t, result["global"].(Record), "pythonPackages")
		assert.NotContains(t, result["tensorleap-node-server"].(Record), "isAirgap")
	})
}

func TestDictionaryLoading(t *testing.T) {
	t.Run("AdjectiveList", func(t *testing.T) {
		list, err := loadAdjectiveList()
		assert.NoError(t, err)
		assert.Len(t, list, 1202)
	})
	t.Run("AnimalList", func(t *testing.T) {
		list, err := loadAnimalList()
		assert.NoError(t, err)
		assert.Len(t, list, 355)
	})
}

func TestRandomNameGeneration(t *testing.T) {
	t.Run("RandomName", func(t *testing.T) {
		var fixedSeed int64 = 1337
		name, err := generateRandomName(&fixedSeed)
		assert.NoError(t, err)
		assert.Equal(t, "excessive-roadrunner", name)
	})
}
