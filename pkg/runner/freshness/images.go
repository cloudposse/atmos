package freshness

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/oci"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

// imageProbeTimeout bounds how long one Compute call waits for all registry probes, so an
// unreachable registry or a stalled credential helper cannot hang a step forever. A caller's
// shorter deadline (see ComputeWithContext) ends the wait earlier.
const imageProbeTimeout = 60 * time.Second

// ImageProber reports whether a container image reference exists in its registry. The env
// argument is the step's resolved environment, which locates registry credentials
// (DOCKER_CONFIG). An error
// means existence could not be determined; it is never a "does not exist" answer.
type ImageProber func(ctx context.Context, image string, env map[string]string) (bool, error)

// WithImageProber overrides the ImageProber (default: pkg/oci.ImageExists with the keychain
// selected by the step's DOCKER_CONFIG).
func WithImageProber(p ImageProber) Option {
	defer perf.Track(nil, "freshness.WithImageProber")()

	return func(c *Checker) { c.imageProber = p }
}

// defaultImageProber checks the registry with an anonymous-or-keychain HEAD request.
func defaultImageProber(ctx context.Context, image string, env map[string]string) (bool, error) {
	return oci.ImageExists(ctx, nil, image, oci.KeychainFromEnv(env))
}

// declaredImages returns the artifacts.images entries, or nil when none are declared.
func declaredImages(artifacts *schema.Artifacts) []string {
	if artifacts == nil {
		return nil
	}
	return artifacts.Images
}

// probeImages checks every declared image and folds the answer into result: a missing image
// clears artifactsAllExist exactly like an artifacts.paths pattern that matches nothing.
//
// When no inputs are declared and at least one image is, result.existenceOnly is set. An image
// is remote state, and a fresh CI runner has no local state record, so requiring one would
// rebuild an image that already exists; checksum.changed then depends on existence alone.
func (c *Checker) probeImages(parent context.Context, declared StepDeclarations, needs freshnessNeeds, id StepIdentity, result *globResult) error {
	images := declaredImages(declared.Artifacts)
	if len(images) == 0 || !needs.artifactGlob() {
		return nil
	}
	result.existenceOnly = declared.Inputs == nil

	ctx, cancel := context.WithTimeout(parent, imageProbeTimeout)
	defer cancel()

	for i, entry := range images {
		image := strings.TrimSpace(entry)
		if image == "" {
			return fmt.Errorf("%w: artifacts.images entry %d is empty", errUtils.ErrOCIRegistry, i)
		}
		exists, err := c.probeWithin(ctx, image, id.Env)
		if err != nil {
			return errors.Join(errUtils.ErrOCIRegistry, fmt.Errorf("cannot check artifacts.images entry %q: %w", image, err))
		}
		if !exists {
			result.artifactsAllExist = false
		}
	}
	return nil
}

// imageProbeAnswer is one ImageProber result, carried out of the probe goroutine.
type imageProbeAnswer struct {
	exists bool
	err    error
}

// probeWithin runs the ImageProber and stops waiting for it when ctx ends.
//
// The registry request honors ctx, but credential resolution before it does not: a Docker
// credential helper is started without a context. Waiting on ctx here keeps the deadline true
// for the whole probe. A probe that outlives ctx finishes in the background and its answer is
// dropped; the caller gets ctx's error, never a "does not exist" answer.
func (c *Checker) probeWithin(ctx context.Context, image string, env map[string]string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	// Buffered, so a probe that answers after ctx ended does not block forever.
	answers := make(chan imageProbeAnswer, 1)
	go func() {
		exists, err := c.imageProber(ctx, image, env)
		answers <- imageProbeAnswer{exists: exists, err: err}
	}()
	select {
	case answer := <-answers:
		return answer.exists, answer.err
	case <-ctx.Done():
		return false, ctx.Err()
	}
}
