package container

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/google/go-containerregistry/pkg/v1/remote/transport"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
)

// registryInspector asks a real OCI registry. It uses the default keychain, which reads the
// credentials that `docker login` and the Atmos registry integrations (for example
// `atmos aws ecr login`) write.
type registryInspector struct{}

// Inspect returns the digest and the labels of an image in a registry.
func (registryInspector) Inspect(ctx context.Context, reference string, authenticator authn.Authenticator) (ImageInfo, error) {
	defer perf.Track(nil, "container.registryInspector.Inspect")()

	ref, err := name.ParseReference(reference)
	if err != nil {
		return ImageInfo{}, fmt.Errorf("%w: invalid image reference %q: %w", errUtils.ErrComponentConfigInvalid, reference, err)
	}

	option := remote.WithAuthFromKeychain(authn.DefaultKeychain)
	if authenticator != nil {
		option = remote.WithAuth(authenticator)
	}
	img, err := remote.Image(ref, remote.WithContext(ctx), option)
	if err != nil {
		return ImageInfo{}, classifyRegistryError(reference, err)
	}
	digest, err := img.Digest()
	if err != nil {
		return ImageInfo{}, fmt.Errorf("read digest of %q: %w", reference, err)
	}
	config, err := img.ConfigFile()
	if err != nil {
		return ImageInfo{}, fmt.Errorf("read configuration of %q: %w", reference, err)
	}
	return ImageInfo{Digest: digest.String(), Labels: config.Config.Labels}, nil
}

// classifyRegistryError reports a missing image as ErrOutputNotFound. Every other failure, such as
// authentication or network errors, is returned unchanged so it is never mistaken for "no output".
func classifyRegistryError(reference string, err error) error {
	var transportErr *transport.Error
	if errors.As(err, &transportErr) && transportErr.StatusCode == http.StatusNotFound {
		return fmt.Errorf("%w: the registry has no image %q: %w", errUtils.ErrOutputNotFound, reference, err)
	}
	return err
}
