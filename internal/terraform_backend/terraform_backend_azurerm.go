package terraform_backend

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob"

	errUtils "github.com/cloudposse/atmos/errors"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

const (
	// MaxRetryCountAzure defines the max attempts to read a state file from Azure Blob Storage.
	maxRetryCountAzure = 2
	// StatusCodeNotFoundAzure represents the HTTP 404 status code.
	statusCodeNotFoundAzure = 404
	// StatusCodeForbiddenAzure represents the HTTP 403 status code.
	statusCodeForbiddenAzure = 403
	// Error format for wrapping errors with context.
	errWrapFormat = "%w: %v"
)

//go:generate mockgen -source=$GOFILE -destination=mock_$GOFILE -package=$GOPACKAGE

// AzureBlobAPI defines an interface for interacting with Azure Blob Storage.
type AzureBlobAPI interface {
	DownloadStream(
		ctx context.Context,
		containerName string,
		blobName string,
		options *azblob.DownloadStreamOptions,
	) (AzureBlobDownloadResponse, error)
}

// AzureBlobDownloadResponse defines the response from a blob download operation.
type AzureBlobDownloadResponse interface {
	GetBody() io.ReadCloser
}

// azureBlobDownloadResponseWrapper wraps the actual Azure SDK response.
type azureBlobDownloadResponseWrapper struct {
	response azblob.DownloadStreamResponse
}

func (w *azureBlobDownloadResponseWrapper) GetBody() io.ReadCloser {
	defer perf.Track(nil, "terraform_backend.azureBlobDownloadResponseWrapper.GetBody")()

	return w.response.Body
}

// azureBlobClientWrapper wraps the actual Azure SDK client to implement AzureBlobAPI.
type azureBlobClientWrapper struct {
	client *azblob.Client
}

func (w *azureBlobClientWrapper) DownloadStream(
	ctx context.Context,
	containerName string,
	blobName string,
	options *azblob.DownloadStreamOptions,
) (AzureBlobDownloadResponse, error) {
	defer perf.Track(nil, "terraform_backend.azureBlobClientWrapper.DownloadStream")()

	response, err := w.client.DownloadStream(ctx, containerName, blobName, options)
	if err != nil {
		return nil, err
	}
	return &azureBlobDownloadResponseWrapper{response: response}, nil
}

// azureBlobClientCache caches the Azure Blob Storage clients based on a deterministic cache key.
var azureBlobClientCache sync.Map

func getCachedAzureBlobClient(backend *map[string]any, authContext *schema.AuthContext) (AzureBlobAPI, error) {
	defer perf.Track(nil, "terraform_backend.getCachedAzureBlobClient")()

	storageAccountName := GetBackendAttribute(backend, "storage_account_name")

	// Build the Azure Blob client if not cached.
	if storageAccountName == "" {
		return nil, errUtils.ErrStorageAccountRequired
	}

	// Determine blob storage suffix from the backend "environment" field.
	// This matches Terraform's azurerm backend "environment" field for sovereign clouds.
	blobSuffix := resolveAzureBlobSuffix(GetBackendAttribute(backend, "environment"))

	// When the active identity carries an Azurite storage connection string (a local
	// emulator), the connection string carries the blob endpoint + account credentials,
	// so in-process reads target the emulator instead of real Azure. Mirrors how the S3
	// reader honors authContext.AWS.EndpointURL.
	connectionString := identityAzureConnectionString(authContext)

	// Cache by storage account + suffix (different clouds use different endpoints).
	// Append a hash of the connection string only when one is present so an
	// emulator-backed read and a real-Azure read never alias to the same client; the
	// real-cloud key format is preserved unchanged.
	cacheKey := storageAccountName + ":" + blobSuffix
	if connectionString != "" {
		h := sha256.Sum256([]byte(connectionString))
		cacheKey += ":conn=" + hex.EncodeToString(h[:8])
	}

	// Check the cache.
	if cached, ok := azureBlobClientCache.Load(cacheKey); ok {
		return cached.(AzureBlobAPI), nil
	}

	// Configure client options with telemetry.
	clientOptions := &azblob.ClientOptions{
		ClientOptions: policy.ClientOptions{
			Telemetry: policy.TelemetryOptions{
				ApplicationID: "atmos",
			},
		},
	}

	client, err := newAzureBlobClient(storageAccountName, blobSuffix, connectionString, clientOptions)
	if err != nil {
		return nil, err
	}

	wrappedClient := &azureBlobClientWrapper{client: client}
	azureBlobClientCache.Store(cacheKey, wrappedClient)
	return wrappedClient, nil
}

// identityAzureConnectionString returns the active Azure identity's storage connection
// string (e.g. an Azurite emulator), or "" when no identity connection string is set.
func identityAzureConnectionString(authContext *schema.AuthContext) string {
	if authContext == nil || authContext.Azure == nil {
		return ""
	}
	return authContext.Azure.StorageConnectionString
}

// newAzureBlobClient builds an Azure Blob client. With an identity-provided storage
// connection string (a local emulator like Azurite), it constructs the client from the
// connection string, which carries the blob endpoint + account key. Otherwise it uses
// the real-Azure service URL + DefaultAzureCredential, which supports environment
// variables, Managed Identity, Azure CLI, and Visual Studio Code credentials.
func newAzureBlobClient(
	storageAccountName, blobSuffix, connectionString string,
	clientOptions *azblob.ClientOptions,
) (*azblob.Client, error) {
	if connectionString != "" {
		// Azurite's default connection string uses http:// endpoints. The Azure SDK
		// rejects authenticated requests over plain HTTP by default, so we must opt in
		// to authenticated HTTP for the local emulator path only. This flag is scoped
		// to a copy of the options so the caller's struct is never mutated.
		emulatorOptions := *clientOptions
		emulatorOptions.InsecureAllowCredentialWithHTTP = true
		client, err := azblob.NewClientFromConnectionString(connectionString, &emulatorOptions)
		if err != nil {
			return nil, fmt.Errorf(errWrapFormat, errUtils.ErrCreateAzureClient, err)
		}
		return client, nil
	}

	// Construct the blob service URL using the correct suffix for the cloud environment.
	serviceURL := fmt.Sprintf("https://%s.%s/", storageAccountName, blobSuffix)

	cred, err := azidentity.NewDefaultAzureCredential(nil)
	if err != nil {
		return nil, fmt.Errorf(errWrapFormat, errUtils.ErrCreateAzureCredential, err)
	}

	client, err := azblob.NewClient(serviceURL, cred, clientOptions)
	if err != nil {
		return nil, fmt.Errorf(errWrapFormat, errUtils.ErrCreateAzureClient, err)
	}
	return client, nil
}

// ReadTerraformBackendAzurerm reads the Terraform state file from the configured Azure Blob Storage backend.
// If the state file does not exist in the container, the function returns `nil`.
func ReadTerraformBackendAzurerm(
	atmosConfig *schema.AtmosConfiguration,
	componentSections *map[string]any,
	authContext *schema.AuthContext,
) ([]byte, error) {
	defer perf.Track(atmosConfig, "terraform_backend.ReadTerraformBackendAzurerm")()

	backend := GetComponentBackend(componentSections)
	if backend == nil {
		return nil, errUtils.ErrBackendConfigRequired
	}

	azureClient, err := getCachedAzureBlobClient(&backend, authContext)
	if err != nil {
		return nil, err
	}

	return ReadTerraformBackendAzurermInternal(azureClient, componentSections, &backend)
}

// constructAzureBlobPath constructs the blob path based on workspace and key.
func constructAzureBlobPath(componentSections *map[string]any, backend *map[string]any) string {
	defer perf.Track(nil, "terraform_backend.constructAzureBlobPath")()

	key := GetBackendAttribute(backend, "key")
	if key == "" {
		key = "terraform.tfstate"
	}

	workspace := GetTerraformWorkspace(componentSections)

	if workspace != "" && workspace != "default" {
		// Non-default workspace: Azure appends the workspace as a suffix to the key.
		// Format: {key}env:{workspace}
		// Example: apimanagement.terraform.tfstateenv:dev-wus3-apimanagement-be
		return fmt.Sprintf("%senv:%s", key, workspace)
	}
	// Default workspace: use key as-is.
	return key
}

// handleAzureDownloadError handles errors from Azure Blob Storage download operations.
func handleAzureDownloadError(err error, tfStateFilePath, containerName string) error {
	defer perf.Track(nil, "terraform_backend.handleAzureDownloadError")()

	var respErr *azcore.ResponseError
	if errors.As(err, &respErr) {
		switch respErr.StatusCode {
		case statusCodeNotFoundAzure:
			log.Debug(
				"Terraform state file doesn't exist in Azure Blob Storage; returning 'null'",
				"file", tfStateFilePath,
				"container", containerName,
			)
			return nil
		case statusCodeForbiddenAzure:
			// A 403 is on the access-failure allow-list (see ErrTerraformStateInaccessible).
			return fmt.Errorf(
				"%w: %w: blob '%s' in container '%s': %v",
				errUtils.ErrTerraformStateInaccessible,
				errUtils.ErrAzurePermissionDenied,
				tfStateFilePath,
				containerName,
				err,
			)
		}
	}
	return err
}

// ReadTerraformBackendAzurermInternal accepts an Azure Blob client and reads the Terraform state file from the configured Azure Blob Storage backend.
func ReadTerraformBackendAzurermInternal(
	azureClient AzureBlobAPI,
	componentSections *map[string]any,
	backend *map[string]any,
) ([]byte, error) {
	defer perf.Track(nil, "terraform_backend.ReadTerraformBackendAzurermInternal")()

	// Get backend configuration attributes.
	containerName := GetBackendAttribute(backend, "container_name")
	if containerName == "" {
		return nil, errUtils.ErrAzureContainerRequired
	}

	tfStateFilePath := constructAzureBlobPath(componentSections, backend)

	var lastErr error
	for attempt := 0; attempt <= maxRetryCountAzure; attempt++ {
		// 30 sec timeout to read the state file from Azure Blob Storage.
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)

		downloadResponse, err := azureClient.DownloadStream(ctx, containerName, tfStateFilePath, nil)
		if err != nil {
			handledErr := handleAzureDownloadError(err, tfStateFilePath, containerName)
			if handledErr == nil {
				// Blob not found - component not provisioned yet.
				cancel()
				return nil, nil
			}
			if errors.Is(handledErr, errUtils.ErrAzurePermissionDenied) {
				// Permission denied - return immediately.
				cancel()
				return nil, handledErr
			}

			lastErr = err
			if attempt < maxRetryCountAzure {
				// Exponential backoff: 1s, 2s, 4s for attempts 0, 1, 2.
				backoff := time.Second * time.Duration(1<<attempt)
				log.Debug(
					"Failed to read Terraform state file from Azure Blob Storage",
					"attempt", attempt+1,
					"file", tfStateFilePath,
					"container", containerName,
					"error", err,
					"backoff", backoff,
				)
				cancel()
				time.Sleep(backoff)
				continue
			}
			// Retries exhausted - log warning with error details to help diagnose the issue.
			logAzureRetryExhausted(err, tfStateFilePath, containerName, maxRetryCountAzure)
			cancel()
			return nil, fmt.Errorf(errWrapFormat, errUtils.ErrGetBlobFromAzure, lastErr)
		}

		body := downloadResponse.GetBody()
		content, err := io.ReadAll(body)
		_ = body.Close()
		if err != nil {
			cancel()
			return nil, fmt.Errorf(errWrapFormat, errUtils.ErrReadAzureBlobBody, err)
		}
		cancel()
		return content, nil
	}

	return nil, fmt.Errorf(errWrapFormat, errUtils.ErrGetBlobFromAzure, lastErr)
}

// azureBlobSuffixMap maps Terraform azurerm backend "environment" values to blob storage suffixes.
// These match the environment names accepted by the Terraform azurerm backend provider.
var azureBlobSuffixMap = map[string]string{
	"public":       "blob.core.windows.net",
	"usgovernment": "blob.core.usgovcloudapi.net",
	"german":       "blob.core.cloudapi.de",
	"china":        "blob.core.chinacloudapi.cn",
}

// resolveAzureBlobSuffix returns the blob storage suffix for the given Terraform azurerm backend environment.
// If empty or unknown, defaults to the Azure public cloud suffix.
func resolveAzureBlobSuffix(environment string) string {
	if suffix, ok := azureBlobSuffixMap[environment]; ok {
		return suffix
	}
	return "blob.core.windows.net"
}

// logAzureRetryExhausted logs a warning when all retries are exhausted for Azure Blob operations.
// This helps users report issues by providing the HTTP status code and details.
func logAzureRetryExhausted(err error, tfStateFilePath, containerName string, maxRetries int) {
	defer perf.Track(nil, "terraform_backend.logAzureRetryExhausted")()

	// Extract Azure HTTP status code if available.
	statusCode := 0
	errorCode := "unknown"
	var respErr *azcore.ResponseError
	if errors.As(err, &respErr) {
		statusCode = respErr.StatusCode
		errorCode = fmt.Sprintf("HTTP_%d", statusCode)
	}

	// Check for context timeout.
	if errors.Is(err, context.DeadlineExceeded) {
		errorCode = "timeout"
	}

	log.Warn(
		"Failed to read Terraform state after all retries exhausted",
		"file", tfStateFilePath,
		"container", containerName,
		"attempts", maxRetries+1,
		"error_code", errorCode,
		"status_code", statusCode,
		"error", err,
	)
}
