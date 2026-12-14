package workflow

import (
	"context"
	"fmt"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth/types"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/runner/freshness"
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
	// ResolveWith renders a template string with the step's own template variables, the env overlay
	// laid over the variables' env for that call only. When it is set and Env describes the
	// environment the step's own templates see (StepEnvLayers.TemplateEnv), the image references
	// render with that overlay, so `{{ .env.NAME }}` resolves the way it does when the step runs.
	// Nil renders the references with Resolve.
	ResolveWith func(string, map[string]string) (string, error)
	// Env computes the step's own environment (workflow or command env, persistent env-step
	// exports, step env) so the lookup uses the credentials the step itself runs with. Nil means
	// the lookup sees only the process environment, plus the identity's.
	Env StepEnvSource
	// When is the step's effective condition (freshness.EffectiveWhen). When it is set and
	// references no fact the image check feeds (see freshness.NeedsArtifactFacts), nothing is
	// prepared: the condition decides alone, so a reference that cannot render must not stop a
	// command whose step is skipped anyway. The zero value always prepares.
	When schema.Condition
	// LoadTemplateData makes more template data available to Resolve and Env, such as the
	// component data (and component env) of a custom command. It is called at most once, before
	// anything renders, and only for a step that declares images, so the lookup uses the same
	// component env the step runs with even when every reference is a constant. Nil means no more
	// data exists.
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
// Resolve and ResolveWith in opts are the same template resolvers the step's own fields use at
// execution. The references render with the environment the step runs with (the TemplateEnv of the
// step's env layers), so `registry/app:{{ .env.IMAGE_TAG }}` probes the tag the step publishes even
// when the process environment sets a different IMAGE_TAG. The `env` template function reads the
// process environment both here and at execution, so `{{ env "GITHUB_SHA" }}` renders alike.
//
// A render that fails never drops the environment the lookup already has: an env entry that does
// not render is left out and every other layer, the base environment included, is kept. When
// opts.LoadTemplateData is set and the step declares images, that data loads first.
func PrepareStepFreshness(ctx context.Context, artifacts *schema.Artifacts, opts *StepFreshnessOptions) (*schema.Artifacts, map[string]string, error) {
	defer perf.Track(nil, "workflow.PrepareStepFreshness")()

	if !opts.When.IsZero() && !freshness.NeedsArtifactFacts(opts.When) {
		// The condition does not use the image check, so the freshness checker never probes the
		// images. Rendering them or loading component data here could only fail a step that the
		// condition skips.
		return artifacts, nil, nil
	}
	if opts.LoadTemplateData != nil && artifacts != nil && len(artifacts.Images) > 0 {
		// The templates and the env need data that only exists once the step is prepared (the component
		// of a custom command). Load it once, up front: a constant reference renders without error yet
		// the step still runs with the component env, so the lookup must see it too.
		if err := opts.LoadTemplateData(); err != nil {
			return artifacts, nil, err
		}
	}
	r := renderStepFreshness(artifacts, opts)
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

// renderStepFreshness computes the step's environment layers and renders the image references with
// the environment those layers describe. The layers are computed only for a step that declares
// images. A layer error never discards the layers: they hold every entry that rendered, and the
// base environment.
func renderStepFreshness(artifacts *schema.Artifacts, opts *StepFreshnessOptions) stepFreshnessRender {
	var out stepFreshnessRender
	hasImages := artifacts != nil && len(artifacts.Images) > 0
	if opts.Env != nil && hasImages {
		out.layers, out.envErr = opts.Env.Layers()
	}
	resolve := opts.Resolve
	if overlay := out.layers.TemplateEnv; opts.ResolveWith != nil && len(overlay) > 0 {
		resolve = func(input string) (string, error) { return opts.ResolveWith(input, overlay) }
	}
	out.artifacts, out.imagesErr = renderArtifactImages(opts.StepName, artifacts, resolve)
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
