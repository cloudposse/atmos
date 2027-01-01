package terraform_backend

import (
	"context"
	"crypto/md5" //nolint:gosec // MD5 is required by S3 SSE-C protocol for key integrity verification.
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"

	errUtils "github.com/cloudposse/atmos/errors"
	awsIdentity "github.com/cloudposse/atmos/pkg/aws/identity"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

// maxRetryCount defines the max attempts to read a state file from an S3 bucket.
const maxRetryCount = 2

const (
	// sseCustomerKeyLength is the expected length of a base64-encoded 32-byte AES-256 key.
	sseCustomerKeyLength = 44
	// sseCustomerKeyAlgorithm is the encryption algorithm for SSE-C.
	sseCustomerKeyAlgorithm = "AES256"
)

// sseCustomerKeyConfig holds a decoded SSE-C customer-provided encryption key.
type sseCustomerKeyConfig struct {
	key []byte
}

// getSSECustomerKeyMD5 returns the base64-encoded MD5 digest of the raw key,
// as required by the S3 SSE-C protocol for key integrity verification.
// This matches the OpenTofu implementation (client.go:599-602).
func (c *sseCustomerKeyConfig) getSSECustomerKeyMD5() string {
	sum := md5.Sum(c.key) //nolint:gosec // MD5 is required by S3 SSE-C protocol for key integrity verification.
	return base64.StdEncoding.EncodeToString(sum[:])
}

// applyToGetObjectInput sets SSE-C headers on the given S3 GetObjectInput.
func (c *sseCustomerKeyConfig) applyToGetObjectInput(input *s3.GetObjectInput) {
	input.SSECustomerKey = aws.String(base64.StdEncoding.EncodeToString(c.key))
	input.SSECustomerAlgorithm = aws.String(sseCustomerKeyAlgorithm)
	input.SSECustomerKeyMD5 = aws.String(c.getSSECustomerKeyMD5())
}

// resolveSSECustomerKey reads the SSE-C customer key from the backend config
// (`sse_customer_key` attribute) or the `AWS_SSE_CUSTOMER_KEY` environment variable.
// Returns nil if no key is configured. Returns an error if the key is invalid.
// This follows the same configuration conventions as OpenTofu (backend.go:701-737).
func resolveSSECustomerKey(backend *map[string]any) (*sseCustomerKeyConfig, error) {
	keyB64 := GetBackendAttribute(backend, "sse_customer_key")
	if keyB64 == "" {
		keyB64 = os.Getenv("AWS_SSE_CUSTOMER_KEY")
	}
	if keyB64 == "" {
		return nil, nil
	}

	if len(keyB64) != sseCustomerKeyLength {
		return nil, fmt.Errorf("%w: expected %d characters, got %d",
			errUtils.ErrInvalidSSECustomerKey, sseCustomerKeyLength, len(keyB64))
	}

	decoded, err := base64.StdEncoding.DecodeString(keyB64)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid base64 encoding: %v",
			errUtils.ErrInvalidSSECustomerKey, err)
	}

	return &sseCustomerKeyConfig{key: decoded}, nil
}

// GetS3BackendAssumeRoleArn returns the s3 backend role ARN from the S3 backend config.
// https://developer.hashicorp.com/terraform/language/backend/s3#assume-role-configuration
func GetS3BackendAssumeRoleArn(backend *map[string]any) string {
	defer perf.Track(nil, "terraform_backend.GetS3BackendAssumeRoleArn")()

	var roleArn string
	roleArnAttribute := "role_arn"

	// Check `assume_role.role_arn`.
	if assumeRoleSection, ok := (*backend)["assume_role"].(map[string]any); ok {
		if len(assumeRoleSection) > 0 {
			roleArn = GetBackendAttribute(&assumeRoleSection, roleArnAttribute)
		}
	}
	// If `assume_role.role_arn` is not set, fallback to `role_arn`.
	if roleArn == "" {
		roleArn = GetBackendAttribute(backend, roleArnAttribute)
	}
	return roleArn
}

// S3API defines an interface for interacting with S3, including retrieving objects with context and configuration options.
//
//go:generate go run go.uber.org/mock/mockgen@v0.6.0 -source=$GOFILE -destination=mock_s3_api_test.go -package=$GOPACKAGE
type S3API interface {
	GetObject(ctx context.Context, input *s3.GetObjectInput, optFns ...func(*s3.Options)) (*s3.GetObjectOutput, error)
}

// s3ClientCache caches the S3 clients based on a deterministic cache key.
// It's a map[string]S3API.
var s3ClientCache sync.Map

// getCachedS3Client returns the S3 client for a backend, building it on first use and
// caching it under a key derived from the region, the assume-role ARN, the Atmos auth
// identity, and every env overlay key that changes which credentials or endpoint the
// client resolves, so distinct identities never alias to the same client.
func getCachedS3Client(backend *map[string]any, authContext *schema.AuthContext, envOverlay map[string]string) (S3API, error) {
	// Reject before consulting the cache, whose profile key can also match a prior file-backed client.
	if authContext != nil && authContext.AWS != nil && authContext.AWS.EnvDelivery {
		return nil, fmt.Errorf("%w for identity %q", errUtils.ErrUnsupportedEnvDelivery, authContext.AWS.Profile)
	}
	region := GetBackendAttribute(backend, "region")
	roleArn := GetS3BackendAssumeRoleArn(backend)

	// Build a deterministic cache key including auth profile if present.
	cacheKey := fmt.Sprintf("region=%s;role_arn=%s", region, roleArn)
	if authContext != nil && authContext.AWS != nil {
		// Include the identity endpoint so an emulator-backed read and a real-AWS
		// read (same region/role/profile) never alias to the same cached client.
		cacheKey += fmt.Sprintf(";profile=%s;auth_endpoint=%s", authContext.AWS.Profile, authContext.AWS.EndpointURL)
	}
	if envOverlay != nil {
		// Two components with different env profiles/credentials/endpoints must
		// produce distinct cache entries — otherwise cross-namespace or
		// cross-endpoint reads alias each other in the cache. Include every
		// whitelisted key that affects client behavior; FIPS, endpoint URL,
		// and region variants all change which network endpoint the client
		// targets and therefore must participate in the cache key.
		cacheKey += fmt.Sprintf(
			";env_profile=%s;env_region=%s;env_default_region=%s;env_config=%s;env_creds=%s;env_s3_endpoint=%s;env_sts_endpoint=%s;env_fips=%s",
			envOverlay["AWS_PROFILE"],
			envOverlay["AWS_REGION"],
			envOverlay["AWS_DEFAULT_REGION"],
			envOverlay["AWS_CONFIG_FILE"],
			envOverlay["AWS_SHARED_CREDENTIALS_FILE"],
			envOverlay["AWS_ENDPOINT_URL_S3"],
			envOverlay["AWS_ENDPOINT_URL_STS"],
			envOverlay["AWS_USE_FIPS_ENDPOINT"],
		)
	}

	// Check the cache.
	if cached, ok := s3ClientCache.Load(cacheKey); ok {
		return cached.(S3API), nil
	}

	// Build the S3 client if not cached.
	// 30 sec timeout to configure an AWS client (and assume a role if provided).
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Extract AWS auth context.
	var awsAuthContext *schema.AWSAuthContext
	if authContext != nil {
		awsAuthContext = authContext.AWS
	}

	// The minimum `assume role` duration allowed by AWS is 15 minutes.
	cfg, err := awsIdentity.LoadConfigWithAuthAndEnv(ctx, region, roleArn, 15*time.Minute, awsAuthContext, envOverlay)
	if err != nil {
		return nil, err
	}

	// Resolve the S3 endpoint. SDK v2 endpoint URLs are per-service options, not a
	// global config setting, so we apply it at client construction. Precedence:
	// the component env overlay (AWS_ENDPOINT_URL_S3) wins, then the active
	// identity's endpoint (e.g. an emulator). Without this, an emulator-backed
	// `!terraform.state` read silently targets real AWS — the identity endpoint is
	// injected into the Terraform subprocess but was never honored in-process.
	s3Endpoint := ""
	if envOverlay != nil {
		s3Endpoint = envOverlay["AWS_ENDPOINT_URL_S3"]
	}
	if s3Endpoint == "" && authContext != nil && authContext.AWS != nil {
		s3Endpoint = authContext.AWS.EndpointURL
	}
	s3Client := s3.NewFromConfig(cfg, func(o *s3.Options) {
		if s3Endpoint != "" {
			o.BaseEndpoint = aws.String(s3Endpoint)
		}
	})
	s3ClientCache.Store(cacheKey, s3Client)
	return s3Client, nil
}

// ResolveBackendProfileOverlay applies the S3 backend's `profile` attribute as the
// credential source when nothing more specific selects one, mirroring what
// `terraform init` does with the same attribute in backend.tf.json. Precedence:
//   - an Atmos auth AWS context is canonical and is left untouched;
//   - an explicit `AWS_PROFILE` in the component's `env` section wins;
//   - otherwise the backend `profile` is injected as `AWS_PROFILE` so that
//     `!terraform.state` resolves the same credentials `!terraform.output` gets
//     from the terraform subprocess.
//
// The returned overlay feeds the S3 client cache key, so two backends with
// different profiles never share a client.
func ResolveBackendProfileOverlay(backend *map[string]any, authContext *schema.AuthContext, envOverlay map[string]string) map[string]string {
	defer perf.Track(nil, "terraform_backend.ResolveBackendProfileOverlay")()

	if authContext != nil && authContext.AWS != nil {
		return envOverlay
	}
	if envOverlay["AWS_PROFILE"] != "" {
		return envOverlay
	}
	profile := GetBackendAttribute(backend, "profile")
	if profile == "" {
		return envOverlay
	}
	log.Debug("Using S3 backend profile for AWS SDK credentials", "profile", profile)
	merged := maps.Clone(envOverlay)
	if merged == nil {
		merged = make(map[string]string, 1)
	}
	merged["AWS_PROFILE"] = profile
	return merged
}

// ReadTerraformBackendS3 reads the Terraform state file from the configured S3 backend.
// If the state file does not exist in the bucket, the function returns `nil`.
func ReadTerraformBackendS3(
	_ *schema.AtmosConfiguration,
	componentSections *map[string]any,
	authContext *schema.AuthContext,
) ([]byte, error) {
	defer perf.Track(nil, "terraform_backend.ReadTerraformBackendS3")()

	backend := GetComponentBackend(componentSections)

	// Honor the target component's `env` section for AWS credential resolution,
	// matching `!terraform.output`'s subprocess behavior, then fall back to the
	// backend's own `profile` the way `terraform init` does. A nil overlay from
	// both steps preserves the default-credential-chain behavior unchanged.
	envOverlay := ExtractComponentEnvOverlay(componentSections, ComponentEnvKeysAWS)
	envOverlay = ResolveBackendProfileOverlay(&backend, authContext, envOverlay)

	s3Client, err := getCachedS3Client(&backend, authContext, envOverlay)
	if err != nil {
		// A profile that is not configured here, or credentials that cannot be resolved, is
		// an access failure of this environment; tag it so warn mode can classify it.
		return nil, classifyS3StateAccessError(err)
	}

	return ReadTerraformBackendS3Internal(s3Client, componentSections, &backend)
}

// ReadTerraformBackendS3Internal accepts an S3 client and reads the Terraform state file from the configured S3 backend.
func ReadTerraformBackendS3Internal(
	s3Client S3API,
	componentSections *map[string]any,
	backend *map[string]any,
) ([]byte, error) {
	defer perf.Track(nil, "terraform_backend.ReadTerraformBackendS3Internal")()

	// Path to the tfstate file in the s3 bucket.
	// According to Terraform S3 backend documentation:
	// - workspace_key_prefix is only used for non-default workspaces
	// - For the default workspace, state is stored directly at the key path
	// See: https://github.com/cloudposse/atmos/issues/1920
	workspace := GetTerraformWorkspace(componentSections)
	key := GetBackendAttribute(backend, "key")

	var tfStateFilePath string
	if workspace == "" || workspace == "default" {
		// Default workspace: state is stored directly at the key path.
		tfStateFilePath = key
	} else {
		// Named workspace: state is stored at workspace_key_prefix/workspace/key.
		// S3 paths always use forward slashes, so path.Join is appropriate here.
		//nolint:forbidigo // S3 paths require forward slashes regardless of OS
		tfStateFilePath = path.Join(
			GetBackendAttribute(backend, "workspace_key_prefix"),
			workspace,
			key,
		)
	}

	bucket := GetBackendAttribute(backend, "bucket")

	// Resolve SSE-C customer-provided encryption key if configured.
	sseConfig, err := resolveSSECustomerKey(backend)
	if err != nil {
		return nil, err
	}

	var lastErr error
	for attempt := 0; attempt <= maxRetryCount; attempt++ {
		// 30 sec timeout to read the state file from the S3 bucket.
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		getInput := &s3.GetObjectInput{
			Bucket: aws.String(bucket),
			Key:    aws.String(tfStateFilePath),
		}
		if sseConfig != nil {
			sseConfig.applyToGetObjectInput(getInput)
		}

		output, err := s3Client.GetObject(ctx, getInput)
		if err != nil {
			// Check if the error is because the object doesn't exist.
			// If the state file does not exist (the component in the stack has not been provisioned yet), return a `nil` result and no error.
			var nsk *types.NoSuchKey
			if errors.As(err, &nsk) {
				log.Debug("Terraform state file doesn't exist in the S3 bucket; returning 'null'", "file", tfStateFilePath, log.FieldBucket, bucket)
				return nil, nil
			}
			// A missing backend bucket means nothing in this backend has been
			// provisioned yet (e.g. a fresh emulator, or before the state-backend is
			// bootstrapped). Treat it the same as a missing state object so that
			// cross-component `!terraform.state` reads resolve to `null` instead of
			// hard-failing the whole stack describe. NoSuchBucket is not a modeled
			// error for GetObject, so it arrives as a generic smithy.APIError (code
			// "NoSuchBucket") rather than *types.NoSuchBucket — match on the code.
			var apiErr smithy.APIError
			if errors.As(err, &apiErr) && apiErr.ErrorCode() == "NoSuchBucket" {
				log.Debug("Terraform state S3 bucket doesn't exist; returning 'null'", "file", tfStateFilePath, log.FieldBucket, bucket)
				return nil, nil
			}

			// Access denied and unusable credentials do not change between attempts, so fail
			// fast instead of backing off (an unfiltered describe can hit one per stack).
			// The Azure backend returns its 403 immediately for the same reason.
			if classified := classifyS3StateAccessError(err); errors.Is(classified, errUtils.ErrTerraformStateInaccessible) {
				return nil, fmt.Errorf("%w: %w", errUtils.ErrGetObjectFromS3, classified)
			}

			lastErr = err
			if attempt < maxRetryCount {
				// Exponential backoff: 1s, 2s, 4s for attempts 0, 1, 2.
				backoff := time.Second * time.Duration(1<<attempt)
				log.Debug(
					"Failed to read Terraform state file from the S3 bucket",
					"attempt", attempt+1,
					"file", tfStateFilePath,
					log.FieldBucket, bucket,
					"error", err,
					"backoff", backoff,
				)
				time.Sleep(backoff)
				continue
			}
			// Retries exhausted - log warning with error details to help diagnose the issue.
			logS3RetryExhausted(err, tfStateFilePath, bucket, maxRetryCount)
			return nil, fmt.Errorf("%w: %w", errUtils.ErrGetObjectFromS3, classifyS3StateAccessError(lastErr))
		}

		content, err := io.ReadAll(output.Body)
		if closeErr := output.Body.Close(); closeErr != nil {
			log.Trace("Failed to close S3 object body", "error", closeErr, "file", tfStateFilePath, "s3_bucket", bucket)
		}
		if err != nil {
			return nil, fmt.Errorf("%w: %v", errUtils.ErrReadS3ObjectBody, err)
		}
		return content, nil
	}

	return nil, fmt.Errorf("%w: %w", errUtils.ErrGetObjectFromS3, classifyS3StateAccessError(lastErr))
}

// logS3RetryExhausted logs a warning when all retries are exhausted for S3 operations.
// This helps users report issues by providing the error code and details.
func logS3RetryExhausted(err error, tfStateFilePath, bucket string, maxRetries int) {
	defer perf.Track(nil, "terraform_backend.logS3RetryExhausted")()

	// Extract AWS API error code if available.
	var apiErr smithy.APIError
	errorCode := "unknown"
	if errors.As(err, &apiErr) {
		errorCode = apiErr.ErrorCode()
	}

	// Check for context timeout.
	if errors.Is(err, context.DeadlineExceeded) {
		errorCode = "timeout"
	}

	log.Warn(
		"Failed to read Terraform state after all retries exhausted",
		"file", tfStateFilePath,
		log.FieldBucket, bucket,
		"attempts", maxRetries+1,
		"error_code", errorCode,
		"error", err,
	)
}
