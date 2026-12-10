package packer

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"

	errUtils "github.com/cloudposse/atmos/errors"
)

// Artifact is what a verifier asks the real system about: the artifact ID from the build manifest, the
// builder that made it, and the HCP Packer registry coordinates when the component declares them.
type Artifact struct {
	ID          string
	BuilderType string
	HCP         *HCPRef
}

// HCPRef names the HCP Packer bucket and channel that publish the artifact. A component declares it
// in `output.hcp_packer`.
type HCPRef struct {
	Bucket  string
	Channel string
}

var (
	verifiersMu sync.RWMutex
	verifiers   = map[string]ArtifactVerifier{}
)

// RegisterVerifier adds a verifier for the builder types that start with the given prefix, for
// example "amazon-" for every AWS builder. The longest matching prefix wins. A later registration
// for the same prefix replaces the earlier one.
func RegisterVerifier(builderPrefix string, v ArtifactVerifier) {
	verifiersMu.Lock()
	defer verifiersMu.Unlock()
	verifiers[builderPrefix] = v
}

// verifierFor returns the verifier registered for a builder type.
func verifierFor(builder string) (ArtifactVerifier, bool) {
	verifiersMu.RLock()
	defer verifiersMu.RUnlock()
	prefixes := make([]string, 0, len(verifiers))
	for prefix := range verifiers {
		if strings.HasPrefix(builder, prefix) {
			prefixes = append(prefixes, prefix)
		}
	}
	if len(prefixes) == 0 {
		return nil, false
	}
	sort.Slice(prefixes, func(i, j int) bool { return len(prefixes[i]) > len(prefixes[j]) })
	return verifiers[prefixes[0]], true
}

// registeredBuilders lists the prefixes that have a verifier, for error messages.
func registeredBuilders() []string {
	verifiersMu.RLock()
	defer verifiersMu.RUnlock()
	prefixes := make([]string, 0, len(verifiers))
	for prefix := range verifiers {
		prefixes = append(prefixes, prefix)
	}
	sort.Strings(prefixes)
	return prefixes
}

// dispatchVerifier picks the verifier by the builder of the artifact (FR-007e). A component that
// declares `output.hcp_packer` is checked in HCP Packer. Any other builder without a verifier fails
// and names the builder.
type dispatchVerifier struct{}

// Verify implements ArtifactVerifier.
func (dispatchVerifier) Verify(ctx context.Context, artifact Artifact) error {
	if artifact.HCP != nil {
		if v, ok := verifierFor(builderHCP); ok {
			return v.Verify(ctx, artifact)
		}
	}
	v, ok := verifierFor(artifact.BuilderType)
	if !ok {
		return errUtils.Build(errUtils.ErrOutputUnsupportedBuilder).
			WithExplanationf("Atmos cannot confirm artifact %q of builder %q in the real system.", artifact.ID, artifact.BuilderType).
			WithHintf("Builders with a lookup: %s. Declare `output.hcp_packer` to check the artifact in HCP Packer.", strings.Join(registeredBuilders(), ", ")).
			Err()
	}
	return v.Verify(ctx, artifact)
}

// builderHCP is the registry key of the HCP Packer verifier. It is not a Packer builder name.
const builderHCP = "hcp-packer"

func notFound(artifact Artifact, where string) error {
	return fmt.Errorf("%w: artifact %q (builder %q) does not exist in %s", errUtils.ErrOutputNotFound, artifact.ID, artifact.BuilderType, where)
}
