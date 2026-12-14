package exec

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/datafetcher"
	"github.com/cloudposse/atmos/pkg/downloader"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	u "github.com/cloudposse/atmos/pkg/utils"
)

// Permission mode for the embedded schema file written to a temp directory.
const embeddedSchemaFilePerms = 0o600

// downloadSchemaFromURL downloads the Atmos JSON Schema file from the provided URL.
func downloadSchemaFromURL(atmosConfig *schema.AtmosConfiguration) (string, error) {
	defer perf.Track(atmosConfig, "exec.downloadSchemaFromURL")()

	manifestSchema := atmosConfig.GetSchemaRegistry("atmos")
	manifestURL := manifestSchema.Manifest
	parsedURL, err := url.Parse(manifestURL)
	if err != nil {
		return "", fmt.Errorf("invalid URL '%s': %w", manifestURL, err)
	}

	if parsedURL.Scheme != "http" && parsedURL.Scheme != "https" {
		return "", fmt.Errorf("%w '%s' for schema manifest", errUtils.ErrUnsupportedURLScheme, parsedURL.Scheme)
	}

	tempDir := os.TempDir()
	fileName, err := u.GetFileNameFromURL(manifestURL)
	if err != nil || fileName == "" {
		return "", fmt.Errorf("failed to get the file name from the URL '%s': %w", manifestURL, err)
	}

	atmosManifestJsonSchemaFilePath := filepath.Join(tempDir, fileName)

	if err = downloader.NewGoGetterDownloader(atmosConfig).Fetch(manifestURL, atmosManifestJsonSchemaFilePath, downloader.ClientModeFile, 30*time.Second); err != nil {
		return "", fmt.Errorf("failed to download the Atmos JSON Schema file '%s' from the URL '%s': %w", fileName, manifestURL, err)
	}

	return atmosManifestJsonSchemaFilePath, nil
}

func getEmbeddedSchemaPath(atmosConfig *schema.AtmosConfiguration) (string, error) {
	defer perf.Track(atmosConfig, "exec.getEmbeddedSchemaPath")()

	fetcher := datafetcher.NewDataFetcher(atmosConfig)
	embedded, err := fetcher.GetData("atmos://schema/atmos/manifest/1.0")
	if err != nil {
		return "", err
	}

	tempDir := os.TempDir()
	atmosManifestJsonSchemaFilePath := filepath.Join(tempDir, atmosManifestDefaultFileName)

	err = u.EnsureDir(atmosManifestJsonSchemaFilePath)
	if err != nil {
		return "", err
	}

	err = os.WriteFile(atmosManifestJsonSchemaFilePath, embedded, embeddedSchemaFilePerms)
	if err != nil {
		return "", err
	}

	return atmosManifestJsonSchemaFilePath, nil
}
