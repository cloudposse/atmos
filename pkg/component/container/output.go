package container

import (
	"context"
	"fmt"
	"time"

	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/name"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth/deferred"
	"github.com/cloudposse/atmos/pkg/auth/registryauth"
	"github.com/cloudposse/atmos/pkg/component/output"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

//go:generate go run go.uber.org/mock/mockgen@v0.6.0 -source=$GOFILE -destination=mock_image_inspector.go -package=container

// Output keys of a container component (FR-002).
const (
	OutputKeyImage   = "image"
	OutputKeyDigest  = "digest"
	OutputKeyBuiltAt = "built_at"
	OutputKeyCommit  = "commit"
	OutputKeyTags    = "tags"
)

// OCI image-spec annotation labels that carry the metadata keys.
const (
	labelCreated  = "org.opencontainers.image.created"
	labelRevision = "org.opencontainers.image.revision"
	labelVersion  = "org.opencontainers.image.version"
)

// ImageInfo is what a registry holds about one image.
type ImageInfo struct {
	// Digest is the content digest of the image, for example sha256:....
	Digest string
	// Labels are the labels of the image configuration.
	Labels map[string]string
}

// ImageInspector reads an image from a registry. It is an interface so tests need no registry.
type ImageInspector interface {
	// Inspect returns the digest and labels of an image reference. It returns output.ErrOutputNotFound
	// (wrapped) when the registry has no such image. A nil authenticator means the default keychain,
	// which holds what `docker login` and the registry integrations wrote.
	Inspect(ctx context.Context, reference string, authenticator authn.Authenticator) (ImageInfo, error)
}

// outputReader reads the outputs of a container component from its registry (FR-007).
type outputReader struct {
	inspector ImageInspector
	// authenticate signs in the identity that the source component declares (FR-007d). It is a
	// field so tests need no identity provider.
	authenticate func(ctx context.Context, req *output.Request, host string) (authn.Authenticator, error)
}

// NewOutputReader returns the container output reader that asks the given inspector.
func NewOutputReader(inspector ImageInspector) output.Reader {
	return &outputReader{inspector: inspector, authenticate: authenticateSourceIdentity}
}

// authenticateSourceIdentity signs in the identity that the source component's own `auth` section
// selects, and returns the credentials for the registry host. A component with no `auth` section
// returns nil, so the default keychain is used. A failure is terminal and never falls back to
// ambient credentials, so a read never runs as an identity the user did not choose.
func authenticateSourceIdentity(ctx context.Context, req *output.Request, host string) (authn.Authenticator, error) {
	if auth, _ := req.Section[cfg.AuthSectionName].(map[string]any); len(auth) == 0 {
		return nil, nil
	}
	info := schema.ConfigAndStacksInfo{ComponentSection: req.Section}
	identity, err := deferred.DefaultIdentity(req.AtmosConfig, &info)
	if err != nil {
		return nil, err
	}
	if identity == "" {
		return nil, nil
	}
	return registryauth.Authenticate(ctx, req.AtmosConfig, identity, host)
}

func init() {
	output.Register(cfg.ContainerComponentType, NewOutputReader(registryInspector{}))
}

// Contract returns the keys of a container component: the image and its digest identify the
// result, and the build time, commit and tags describe it.
func (r *outputReader) Contract() output.Contract {
	return output.Contract{
		Type:        cfg.ContainerComponentType,
		Identifying: []string{OutputKeyImage, OutputKeyDigest},
		Metadata:    []string{OutputKeyBuiltAt, OutputKeyCommit, OutputKeyTags},
	}
}

// Read asks the registry for the image that the component declares.
func (r *outputReader) Read(ctx context.Context, req *output.Request) (output.Set, error) {
	defer perf.Track(req.AtmosConfig, "container.outputReader.Read")()

	spec, err := FromComponentSection(req.Section)
	if err != nil {
		return output.Set{}, err
	}
	if spec.Image == "" {
		return output.Set{}, fmt.Errorf("%w: component %q in stack %q declares no `image`; set it so the registry can be asked",
			errUtils.ErrOutputNotFound, req.Ref.Component, req.Ref.Stack)
	}

	reference, err := name.ParseReference(spec.Image)
	if err != nil {
		return output.Set{}, fmt.Errorf("%w: invalid image reference %q: %w", errUtils.ErrComponentConfigInvalid, spec.Image, err)
	}
	authenticator, err := r.authenticate(ctx, req, reference.Context().RegistryStr())
	if err != nil {
		return output.Set{}, fmt.Errorf("sign in to read image %q of component %q in stack %q: %w", spec.Image, req.Ref.Component, req.Ref.Stack, err)
	}

	info, err := r.inspector.Inspect(ctx, spec.Image, authenticator)
	if err != nil {
		return output.Set{}, fmt.Errorf("read image %q of component %q in stack %q: %w", spec.Image, req.Ref.Component, req.Ref.Stack, err)
	}
	if info.Digest == "" {
		return output.Set{}, fmt.Errorf("%w: the registry returned no digest for image %q of component %q in stack %q",
			errUtils.ErrOutputNotFound, spec.Image, req.Ref.Component, req.Ref.Stack)
	}

	return output.Set{
		Component: req.Ref.Component,
		Stack:     req.Ref.Stack,
		Type:      cfg.ContainerComponentType,
		Values:    containerValues(spec.Image, &info),
		ReadAt:    time.Now(),
	}, nil
}

// containerValues builds the output values. Metadata keys the image does not carry stay in the set,
// marked empty, so a read of the whole component works and a read of that key by name fails with a hint.
func containerValues(image string, info *ImageInfo) map[string]output.Value {
	values := map[string]output.Value{
		OutputKeyImage:  {Value: image, Kind: output.KeyIdentifying},
		OutputKeyDigest: {Value: info.Digest, Kind: output.KeyIdentifying},
	}
	values[OutputKeyBuiltAt] = metadataValue(info.Labels[labelCreated], false)
	values[OutputKeyCommit] = metadataValue(info.Labels[labelRevision], false)
	values[OutputKeyTags] = metadataValue(info.Labels[labelVersion], true)
	return values
}

// metadataValue wraps a label as a metadata output. An empty label becomes an empty output.
func metadataValue(label string, asList bool) output.Value {
	if label == "" {
		return output.Value{Kind: output.KeyMetadata, Empty: true}
	}
	if asList {
		return output.Value{Value: []string{label}, Kind: output.KeyMetadata}
	}
	return output.Value{Value: label, Kind: output.KeyMetadata}
}
