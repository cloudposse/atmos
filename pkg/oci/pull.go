package oci

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/name"
	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/google/go-containerregistry/pkg/v1/remote/transport"
	"github.com/google/uuid"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/artifact"
	"github.com/cloudposse/atmos/pkg/filesystem"
	log "github.com/cloudposse/atmos/pkg/logger" // Charmbracelet structured logger
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/retry"
	"github.com/cloudposse/atmos/pkg/schema"
)

var ErrNoLayers = errors.New("the OCI image does not have any layers")

const (
	targetArtifactType = "application/vnd.atmos.component.terraform.v1+tar+gzip" // Target artifact type for Atmos components.

	// OCI layer downloads are served from a separate blob host and can suffer
	// short-lived connection resets independently of registry authentication.
	// Keep retries bounded so callers' existing OCI download deadlines remain
	// authoritative.
	ociLayerRetryMaxAttempts  = 3
	ociLayerRetryInitialDelay = time.Second
	ociLayerRetryMaxDelay     = 4 * time.Second

	// The initial registry connection (remote.Get, resolving the manifest) can
	// lose a race against a CI runner's own egress-firewall rule propagation --
	// observed in production on Harden-Runner block-mode Windows runners: the
	// WFP allow rule for the registry host is still being installed at the
	// exact moment the TCP connect happens, producing a transient "forbidden by
	// its access permissions" dial error milliseconds before the rule takes
	// effect. Retry with the same bounded backoff already used for layer
	// downloads, on the same auth (this is independent of, and runs before,
	// the anonymous-auth fallback for rejected credentials).
	ociManifestRetryMaxAttempts  = 3
	ociManifestRetryInitialDelay = time.Second
	ociManifestRetryMaxDelay     = 4 * time.Second
)

// opentofuModulePkgArtifactType is the OCI artifactType OpenTofu's native
// "install modules from OCI registries" feature uses to distribute a module
// (see https://opentofu.org). Its single layer is a ZIP archive
// (zipLayerMediaType), not a tar+gzip stream.
const opentofuModulePkgArtifactType = "application/vnd.opentofu.modulepkg"

// zipLayerMediaType is the OCI layer media type OpenTofu's module-package
// format declares for its ZIP-archive layer. Any other layer media type is
// extracted as a tar stream (extractTarball), preserving existing behavior
// for Atmos's own artifacts and generic OCI images.
const zipLayerMediaType = "archive/zip"

var defaultFileSystem = filesystem.NewOSFileSystem()

// remoteGet is the package-level indirection over remote.Get used by pullImage.
// Tests override this to simulate registry responses without spinning up an
// httptest server. Production code must not reassign it.
var remoteGet = remote.Get

// ociManifestRetryConfig is the package-level retry config remoteGetWithRetry
// uses. Tests override this with a zero-delay config to exercise retryable
// paths without incurring real backoff delays. Production code must not
// reassign it.
var ociManifestRetryConfig = defaultOCIManifestRetryConfig()

// ResolvedImage is the immutable registry identity selected for an OCI source.
// Digest is the descriptor digest for the selected manifest; it is suitable for
// locks and SBOM provenance, unlike the mutable declared tag/reference.
type ResolvedImage struct {
	Reference string
	Digest    string
	MediaType string
}

// ResolveImage authenticates and resolves an OCI reference without extracting
// layers. It is the public provenance boundary for OCI consumers.
func ResolveImage(ctx context.Context, atmosConfig *schema.AtmosConfiguration, imageName string) (*ResolvedImage, error) {
	defer perf.Track(atmosConfig, "oci.ResolveImage")()

	ref, err := name.ParseReference(imageName)
	if err != nil {
		return nil, errors.Join(errUtils.ErrInvalidImageReference, err)
	}
	descriptor, err := pullImage(ctx, atmosConfig, ref)
	if err != nil {
		return nil, err
	}
	return &ResolvedImage{Reference: ref.Name(), Digest: descriptor.Digest.String(), MediaType: string(descriptor.MediaType)}, nil
}

// PinDigest re-expresses imageName with digest bound as an explicit
// "repo@sha256:..." reference, discarding any tag, so a later fetch of the
// returned string resolves to the exact manifest identified by digest
// instead of whatever a mutable tag currently points to. Callers that need
// to re-fetch reproducibly later should record digest (from ResolveImage)
// and re-derive the pinned reference via this function rather than storing
// a tag.
func PinDigest(imageName, digest string) (string, error) {
	defer perf.Track(nil, "oci.PinDigest")()

	ref, err := name.ParseReference(imageName)
	if err != nil {
		return "", errors.Join(errUtils.ErrInvalidImageReference, err)
	}
	// name.Repository.Digest only stores the supplied string; it never
	// validates it. Route through name.NewDigest so a malformed digest
	// (an unpinnable manifest reference, or a corrupted persisted rendered
	// record reaching this exported function) fails here with a clear error
	// instead of later in ProcessImage's name.ParseReference call.
	pinned, err := name.NewDigest(ref.Context().Name() + "@" + digest)
	if err != nil {
		return "", errors.Join(errUtils.ErrInvalidImageReference, err)
	}
	return pinned.Name(), nil
}

// ProcessImage pulls an OCI image and extracts its layers to the specified
// destination directory. The context bounds the pull (registry auth plus
// manifest/layer fetch) -- callers should pass one with a deadline, matching
// the timeout the go-getter download path already enforces.
func ProcessImage(ctx context.Context, atmosConfig *schema.AtmosConfiguration, imageName string, destDir string) error {
	defer perf.Track(atmosConfig, "oci.ProcessImage")()

	return processImageWithFS(ctx, atmosConfig, imageName, destDir, defaultFileSystem)
}

// processImageWithFS processes an OCI image using a FileSystem implementation.
func processImageWithFS(ctx context.Context, atmosConfig *schema.AtmosConfiguration, imageName string, destDir string, fs filesystem.FileSystem) error {
	tempDir, err := fs.MkdirTemp("", uuid.New().String())
	if err != nil {
		return errors.Join(errUtils.ErrCreateTempDirectory, err)
	}
	defer func() {
		if err := fs.RemoveAll(tempDir); err != nil {
			log.Debug("Failed to remove temp directory", "path", tempDir, "error", err)
		}
	}()

	ref, err := name.ParseReference(imageName)
	if err != nil {
		if !observed(ctx) {
			log.Error("Failed to parse OCI image reference", "image", imageName, "error", err)
		}
		return errors.Join(errUtils.ErrInvalidImageReference, err)
	}

	descriptor, err := pullImage(ctx, atmosConfig, ref)
	if err != nil {
		// pullImage already wraps the error with errUtils.ErrPullImage via the
		// builder, so errors.Is(err, ErrPullImage) is true. Returning it directly
		// preserves the rich hints/context without double-wrapping the sentinel.
		return err
	}

	img, err := descriptor.Image()
	if err != nil {
		if !observed(ctx) {
			log.Error("Failed to get image descriptor", "image", imageName, "error", err)
		}
		// Wrap with %w so callers can still read the registry's HTTP status (a retry decides on it).
		return fmt.Errorf("%w '%s': %w", errUtils.ErrGetImageDescriptor, imageName, err)
	}

	if !observed(ctx) {
		checkArtifactType(descriptor, imageName)
	}

	layers, err := img.Layers()
	if err != nil {
		if !observed(ctx) {
			log.Error("Failed to retrieve layers from OCI image", "image", imageName, "error", err)
		}
		return errors.Join(errUtils.ErrGetImageLayers, err)
	}

	if len(layers) == 0 {
		if !observed(ctx) {
			log.Warn("OCI image has no layers", "image", imageName)
		}
		return ErrNoLayers
	}

	atmos, err := isAtmosPackage(img)
	if err != nil {
		return err
	}
	// An Atmos package extracts only its payload layer; legacy images extract every layer.
	layers, err = selectLayers(img, layers)
	if err != nil {
		return err
	}

	for i, layer := range layers {
		if err := processLayerWithRetryClassified(ctx, layer, i, destDir, layerRetryOptions{config: defaultOCILayerRetryConfig(), atmos: atmos}); err != nil {
			return errors.Join(
				errUtils.ErrProcessLayer,
				fmt.Errorf("layer %d: %w", i, err),
			)
		}
	}

	return nil
}

// pullImage pulls an OCI image from the specified reference and returns its descriptor.
// Authentication precedence:
// 1. User's Docker credentials (~/.docker/config.json via DefaultKeychain) - highest precedence
// 2. ATMOS_GITHUB_TOKEN or GITHUB_TOKEN environment variables (for ghcr.io only)
// 3. Anonymous authentication - fallback.
func pullImage(ctx context.Context, atmosConfig *schema.AtmosConfiguration, ref name.Reference) (*remote.Descriptor, error) {
	registry := ref.Context().Registry.Name()
	authMethod, authSource, authErr := ResolveAuthentication(atmosConfig, authn.DefaultKeychain, ref.Context())
	if authErr != nil {
		// Preserve the legacy read-only fallback when a local Docker helper fails.
		log.Debug("DefaultKeychain resolution failed, will try other auth methods", "error", authErr)
		authMethod, authSource, _ = ResolveAuthentication(atmosConfig, nil, ref.Context())
	}

	if !observed(ctx) {
		log.Info("Authenticating to OCI registry", "registry", registry, "method", authSource)
	}

	descriptor, err := remoteGetWithRetry(ctx, ref, authMethod, ociManifestRetryConfig)
	if err == nil {
		return descriptor, nil
	}

	// If credentials were rejected (401/403/DENIED) and we used non-anonymous auth,
	// retry once with anonymous to recover public-image pulls when the configured
	// credentials lack the required scope. Non-auth errors (DNS, TLS, timeouts,
	// 5xx) skip retry — they need a different remediation.
	if authMethod != authn.Anonymous && isOCIAuthRejection(err) {
		anonDescriptor, anonErr := remoteGetWithRetry(ctx, ref, authn.Anonymous, ociManifestRetryConfig)
		if anonErr == nil {
			if !observed(ctx) {
				log.Warn("OCI auth rejected, succeeded with anonymous fallback",
					"registry", registry, "auth_attempted", authSource)
			}
			return anonDescriptor, nil
		}
		// Anonymous also failed; fall through and report the original authed
		// error, which carries the more diagnostic status/body for scope problems.
	}

	if !observed(ctx) {
		log.Error("Failed to pull OCI image", "image", ref.Name(), "registry", registry, "auth", authSource, "error", err)
	}
	return nil, buildPullImageError(err, ref, registry, authSource)
}

// buildPullImageError wraps a remote.Get failure with the project's enriched
// error builder: sentinel ErrPullImage, structured context (image, registry,
// auth_attempted, status when available), and three self-contained hints
// (each renders as its own lightbulb line).
func buildPullImageError(cause error, ref name.Reference, registry, authSource string) error {
	builder := errUtils.Build(errUtils.ErrPullImage).
		WithCause(cause).
		WithContext("image", ref.Name()).
		WithContext("registry", registry).
		WithContext("auth_attempted", authSource).
		WithHint("If pulling from ghcr.io in GitHub Actions, grant the workflow 'packages: read' permission.").
		WithHint("Set ATMOS_GITHUB_USERNAME to override the default 'GITHUB_ACTOR' identity used for ghcr.io auth.").
		WithHint("For public images, remove stale credentials for this registry from ~/.docker/config.json (or run 'docker logout ghcr.io').")

	var transportErr *transport.Error
	if errors.As(cause, &transportErr) {
		// Stringify the status here: the ErrorBuilder's SafeDetails formatter
		// always formats context values with %s, so passing an int yields a
		// malformed "status=%!s(int=403)" payload.
		builder = builder.WithContext("status", strconv.Itoa(transportErr.StatusCode))
	}

	return builder.Err()
}

// isOCIAuthRejection reports whether err signals a registry auth rejection that
// is safe to retry anonymously: HTTP 401/403, or a token-endpoint error whose
// message contains "DENIED" (which is not always a *transport.Error).
func isOCIAuthRejection(err error) bool {
	if err == nil {
		return false
	}
	var transportErr *transport.Error
	if errors.As(err, &transportErr) {
		if transportErr.StatusCode == http.StatusUnauthorized ||
			transportErr.StatusCode == http.StatusForbidden {
			return true
		}
	}
	return strings.Contains(err.Error(), "DENIED")
}

func processLayer(layer v1.Layer, index int, destDir string) error {
	return processLayerContext(context.Background(), layer, index, destDir)
}

func processLayerContext(ctx context.Context, layer v1.Layer, index int, destDir string) error {
	return processLayerContextClassified(ctx, layer, index, destDir, true)
}

func processLayerContextClassified(ctx context.Context, layer v1.Layer, index int, destDir string, atmos bool) error {
	layerDesc, err := layer.Digest()
	if err != nil {
		if !observed(ctx) {
			log.Warn("Skipping layer with invalid digest", "index", index, "error", err)
		}
		return nil
	}

	uncompressed, err := layer.Uncompressed()
	if err != nil {
		return errors.Join(errUtils.ErrLayerDecompression, err)
	}
	defer uncompressed.Close()

	extract := extractorForLayer(layer, atmos)

	if err := extract(uncompressed, destDir); err != nil {
		if !observed(ctx) {
			log.Error("Layer extraction failed", "index", index, "digest", layerDesc, "error", err)
		}
		return errors.Join(errUtils.ErrLayerExtraction, err)
	}

	return nil
}

func extractorForLayer(layer v1.Layer, atmos bool) func(io.Reader, string) error {
	mediaType, err := layer.MediaType()
	if err != nil {
		return extractTarball
	}
	if mediaType == zipLayerMediaType || (!atmos && string(mediaType) == artifact.MediaTypeZip) {
		return extractZip
	}
	if extract, ok := atmosPayloadExtractor(string(mediaType)); atmos && ok {
		return extract
	}
	return extractTarball
}

// remoteGetWithRetry calls remoteGet, retrying only transient connection-level
// failures (see isRetryableOCIConnectError) on the same auth method. It does
// not retry registry-level rejections (auth/status errors) -- those are
// handled by pullImage's separate anonymous-auth fallback, one layer up.
func remoteGetWithRetry(ctx context.Context, ref name.Reference, authMethod authn.Authenticator, retryConfig *schema.RetryConfig) (*remote.Descriptor, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	attempts := 0
	var descriptor *remote.Descriptor
	err := retry.WithPredicate(ctx, retryConfig, func() error {
		attempts++
		var getErr error
		descriptor, getErr = remoteGet(ref, remote.WithAuth(authMethod), remote.WithContext(ctx))
		if getErr != nil && ctx.Err() == nil && isRetryableOCIConnectError(getErr) && attempts < ociManifestRetryMaxAttempts {
			if !reportRetry(ctx, attempts+1) {
				log.Warn("Retrying OCI registry connection after transient failure", "attempt", attempts)
			}
		}
		return getErr
	}, func(err error) bool {
		return ctx.Err() == nil && isRetryableOCIConnectError(err)
	})
	return descriptor, err
}

func defaultOCIManifestRetryConfig() *schema.RetryConfig {
	maxAttempts := ociManifestRetryMaxAttempts
	initialDelay := ociManifestRetryInitialDelay
	maxDelay := ociManifestRetryMaxDelay
	return &schema.RetryConfig{
		MaxAttempts:     &maxAttempts,
		BackoffStrategy: schema.BackoffExponential,
		InitialDelay:    &initialDelay,
		MaxDelay:        &maxDelay,
	}
}

// isRetryableOCIConnectError reports whether err is a transient network-layer
// failure (DNS, dial, connection reset/timeout) worth retrying before the
// registry has even responded -- as opposed to a registry-level auth/status
// rejection, which isOCIAuthRejection handles via anonymous fallback instead.
func isRetryableOCIConnectError(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var transportErr *transport.Error
	if errors.As(err, &transportErr) {
		// The registry answered (even with an error status): not a
		// connection-level failure, so leave it to the auth-fallback path.
		return false
	}
	var networkErr net.Error
	return errors.As(err, &networkErr)
}

// processLayerWithRetry retries only transient failures while opening an OCI
// layer stream. Archive extraction failures are deliberately not retried: they
// may reflect invalid image content and can leave partial files in destDir.
func processLayerWithRetry(ctx context.Context, layer v1.Layer, index int, destDir string, retryConfig *schema.RetryConfig) error {
	return processLayerWithRetryClassified(ctx, layer, index, destDir, layerRetryOptions{config: retryConfig, atmos: true})
}

type layerRetryOptions struct {
	config *schema.RetryConfig
	atmos  bool
}

func processLayerWithRetryClassified(ctx context.Context, layer v1.Layer, index int, destDir string, options layerRetryOptions) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	attempts := 0
	err := retry.WithPredicate(ctx, options.config, func() error {
		attempts++
		err := processLayerContextClassified(ctx, layer, index, destDir, options.atmos)
		if err != nil && ctx.Err() == nil && isRetryableOCILayerError(err) && attempts < ociLayerRetryMaxAttempts {
			// Do not include the underlying error here: OCI blob errors can contain
			// signed URLs. The layer index is enough to correlate the retry with the
			// final error if all attempts fail.
			if !reportRetry(ctx, attempts+1) {
				log.Warn("Retrying OCI layer download after transient failure", "index", index, "attempt", attempts)
			}
		}
		return err
	}, func(err error) bool {
		return ctx.Err() == nil && isRetryableOCILayerError(err)
	})
	if err != nil && !observed(ctx) {
		log.Error("OCI layer processing failed", "index", index, "retryable", isRetryableOCILayerError(err))
	}
	return err
}

func defaultOCILayerRetryConfig() *schema.RetryConfig {
	maxAttempts := ociLayerRetryMaxAttempts
	initialDelay := ociLayerRetryInitialDelay
	maxDelay := ociLayerRetryMaxDelay
	return &schema.RetryConfig{
		MaxAttempts:     &maxAttempts,
		BackoffStrategy: schema.BackoffExponential,
		InitialDelay:    &initialDelay,
		MaxDelay:        &maxDelay,
	}
}

// isRetryableOCILayerError excludes registry status/authentication failures
// and malformed archives. The former require different credentials while the
// latter will not be fixed by downloading the same bytes again.
func isRetryableOCILayerError(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	if !errors.Is(err, errUtils.ErrLayerDecompression) {
		return false
	}
	if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed) {
		return true
	}

	var networkErr net.Error
	return errors.As(err, &networkErr)
}

// checkArtifactType checks and logs artifact type mismatches.
func checkArtifactType(descriptor *remote.Descriptor, imageName string) {
	manifest, err := parseOCIManifest(bytes.NewReader(descriptor.Manifest))
	if err != nil {
		log.Error("Failed to parse OCI manifest", "image", imageName, "error", err)
		return
	}
	switch manifest.ArtifactType {
	case targetArtifactType, opentofuModulePkgArtifactType, artifact.MediaTypeComponent, artifact.MediaTypeScaffold, artifact.MediaTypeArtifact:
		// Recognized and supported artifact type; nothing to warn about.
	default:
		log.Warn("OCI image does not match a recognized artifact type", "image", imageName, "artifactType", manifest.ArtifactType)
	}
}

// parseOCIManifest reads and decodes an OCI manifest from a JSON reader.
func parseOCIManifest(manifestBytes io.Reader) (*ocispec.Manifest, error) {
	var manifest ocispec.Manifest
	if err := json.NewDecoder(manifestBytes).Decode(&manifest); err != nil {
		return nil, err
	}

	return &manifest, nil
}
