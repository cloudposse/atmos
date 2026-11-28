package workflow

import (
	"context"
	"fmt"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth/types"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/ui"
)

// artifactImagesField names the field in error messages for a template that fails to render.
const artifactImagesField = "artifacts.images"

// StepFreshnessOptions carries the per-step inputs of PrepareStepFreshness.
type StepFreshnessOptions struct {
	// AuthManager authenticates Identity for the registry lookup. It may be nil.
	AuthManager types.AuthManager
	// StepName names the step in error messages.
	StepName string
	// Identity is the identity whose registry credentials the lookup uses. It may be empty.
	Identity string
	// Resolve renders a template string with the step's own template variables.
	Resolve func(string) (string, error)
	// Env computes the step's own environment (workflow or command env, persistent env-step
	// exports, step env) so the lookup uses the credentials the step itself runs with. Nil means
	// the lookup sees only the process environment, plus the identity's.
	Env StepEnvSource
}

// PrepareStepFreshness returns what a step's freshness check needs for its `artifacts.images`:
// a copy of the artifacts whose image references have their templates rendered with resolve, and
// the registry environment of the step identity. The copy keeps the step's own declaration
// untouched, so later iterations and retries render from the original text. Artifacts without
// images are returned as given, and a reference without a template renders to itself.
//
// Env in opts is evaluated only when images are declared, so a step without images never renders
// its env here.
//
// Resolve in opts is the same template resolver the step's own fields use at execution, so a
// reference like `registry/app:{{ env "GITHUB_SHA" }}` probes the registry for the tag the step
// publishes.
func PrepareStepFreshness(ctx context.Context, artifacts *schema.Artifacts, opts StepFreshnessOptions) (*schema.Artifacts, map[string]string, error) {
	defer perf.Track(nil, "workflow.PrepareStepFreshness")()

	rendered, err := renderArtifactImages(opts.StepName, artifacts, opts.Resolve)
	if err != nil {
		return artifacts, nil, err
	}
	env, err := StepRegistryEnvironment(ctx, opts.AuthManager, rendered, opts.Identity, stepEnvLayers(rendered, opts))
	if err != nil {
		return artifacts, nil, err
	}
	return rendered, env, nil
}

// stepEnvLayers returns the step's environment layers for a registry lookup. It computes them only
// for a step that declares images. A value that fails to render is not reported here: the step
// reports the same failure when it runs, and the lookup falls back to the ambient environment.
func stepEnvLayers(artifacts *schema.Artifacts, opts StepFreshnessOptions) StepEnvLayers {
	if opts.Env == nil || artifacts == nil || len(artifacts.Images) == 0 {
		return StepEnvLayers{}
	}
	layers, err := opts.Env.Layers()
	if err != nil {
		log.Debug("Could not compute the step environment for the registry lookup", "step", opts.StepName, "error", err)
		return StepEnvLayers{}
	}
	return layers
}

// renderArtifactImages returns artifacts with every image reference rendered. It never mutates
// its input: when images are declared it returns a shallow copy that owns a fresh Images slice.
func renderArtifactImages(stepName string, artifacts *schema.Artifacts, resolve func(string) (string, error)) (*schema.Artifacts, error) {
	if artifacts == nil || len(artifacts.Images) == 0 || resolve == nil {
		return artifacts, nil
	}
	images := make([]string, len(artifacts.Images))
	for i, image := range artifacts.Images {
		resolved, err := resolve(image)
		if err != nil {
			return artifacts, fmt.Errorf("%w: step '%s': failed to resolve %s: %w", errUtils.ErrTemplateEvaluation, stepName, artifactImagesField, err)
		}
		images[i] = resolved
	}
	copied := *artifacts
	copied.Images = images
	return &copied, nil
}

// SkippedImagesMessage returns the line shown when a step is skipped because its declared images
// are already published, or "" when the step declares no images.
func SkippedImagesMessage(stepName string, artifacts *schema.Artifacts) string {
	defer perf.Track(nil, "workflow.SkippedImagesMessage")()

	if artifacts == nil || len(artifacts.Images) == 0 {
		return ""
	}
	return fmt.Sprintf("Skipped step %q: image already published (%s)", stepName, strings.Join(artifacts.Images, ", "))
}

// ReportSkippedImages tells the user a step was skipped because its images already exist. It
// prints nothing for a step that declares no images.
func ReportSkippedImages(stepName string, artifacts *schema.Artifacts) {
	defer perf.Track(nil, "workflow.ReportSkippedImages")()

	if msg := SkippedImagesMessage(stepName, artifacts); msg != "" {
		ui.Info(msg)
	}
}
