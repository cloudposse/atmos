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
	// LoadTemplateData makes more template data available to Resolve and Env, such as the
	// component data of a custom command. It is called at most once, and only when the image
	// references or the step env fail to render without that data; both then render again. Nil
	// means no more data exists.
	LoadTemplateData func() error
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
//
// A render that fails never drops the environment the lookup already has: an env entry that does
// not render is left out and every other layer, the base environment included, is kept. When
// opts.LoadTemplateData is set, a failed render first loads that data and renders again.
func PrepareStepFreshness(ctx context.Context, artifacts *schema.Artifacts, opts *StepFreshnessOptions) (*schema.Artifacts, map[string]string, error) {
	defer perf.Track(nil, "workflow.PrepareStepFreshness")()

	r := renderStepFreshness(artifacts, opts)
	if (r.imagesErr != nil || r.envErr != nil) && opts.LoadTemplateData != nil {
		// The templates may need data that only exists once the step is prepared (the component of a
		// custom command). Load it once, only now that a render needs it, and render again.
		if err := opts.LoadTemplateData(); err != nil {
			return artifacts, nil, err
		}
		r = renderStepFreshness(artifacts, opts)
	}
	if r.imagesErr != nil {
		return artifacts, nil, r.imagesErr
	}
	if r.envErr != nil {
		// The step reports the same failure when it runs. The lookup keeps every layer that did render.
		log.Debug("Could not render part of the step environment for the registry lookup", "step", opts.StepName, "error", r.envErr)
	}
	env, err := StepRegistryEnvironment(ctx, opts.AuthManager, r.artifacts, opts.Identity, r.layers)
	if err != nil {
		return artifacts, nil, err
	}
	return r.artifacts, env, nil
}

// stepFreshnessRender is the outcome of rendering a step's freshness inputs once.
type stepFreshnessRender struct {
	// artifacts holds the image references, rendered unless imagesErr is set.
	artifacts *schema.Artifacts
	// layers are the step's environment layers, best effort when envErr is set.
	layers StepEnvLayers
	// imagesErr reports an image reference that failed to render.
	imagesErr error
	// envErr reports env entries that failed to render.
	envErr error
}

// renderStepFreshness renders the image references and computes the step's environment layers.
// The layers are computed only for a step that declares images. A layer error never discards the
// layers: they hold every entry that rendered, and the base environment.
func renderStepFreshness(artifacts *schema.Artifacts, opts *StepFreshnessOptions) stepFreshnessRender {
	rendered, imagesErr := renderArtifactImages(opts.StepName, artifacts, opts.Resolve)
	out := stepFreshnessRender{artifacts: rendered, imagesErr: imagesErr}
	if opts.Env != nil && rendered != nil && len(rendered.Images) > 0 {
		out.layers, out.envErr = opts.Env.Layers()
	}
	return out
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
