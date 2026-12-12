package step

import (
	"context"
	"strings"

	"github.com/cloudposse/atmos/pkg/container"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/oci"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/ui"
)

// registryImageExists reports whether an image resolves in its registry. It is a package-level
// variable so tests can replace the registry lookup.
var registryImageExists = func(ctx context.Context, atmosConfig *schema.AtmosConfiguration, image string, env map[string]string) (bool, error) {
	return oci.ImageExists(ctx, atmosConfig, image, oci.KeychainFromEnv(env))
}

// registryRecheck carries what a lost-race re-check needs to query the registry.
type registryRecheck struct {
	AtmosConfig *schema.AtmosConfiguration
	Env         map[string]string
}

// publishedByAnotherRun reports whether a failed publish lost a race: the registry rejected an
// immutable tag and every image now exists, so another run published it between this step's
// freshness check and its own push. Any other failure, a failed re-check, or a missing image
// returns false so the original error stands. The isRejection classifier decides whether the error
// is a registry rejection: plain push output and build output need different classifiers.
func (r registryRecheck) publishedByAnotherRun(ctx context.Context, images []string, publishErr error, isRejection func(error) bool) bool {
	if !isRejection(publishErr) {
		return false
	}
	images = nonEmptyStrings(images)
	if len(images) == 0 {
		return false
	}
	for _, image := range images {
		exists, err := registryImageExists(ctx, r.AtmosConfig, image, r.Env)
		if err != nil {
			log.Debug("container step: could not re-check registry after an immutable tag rejection", "image", image, "error", err)
			return false
		}
		if !exists {
			return false
		}
	}
	joined := strings.Join(images, ", ")
	log.Info("Image already published by another run", "images", joined)
	ui.Infof("Image already published by another run: %s", joined)
	return true
}

func nonEmptyStrings(values []string) []string {
	out := make([]string, 0, len(values))
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			out = append(out, v)
		}
	}
	return out
}

// buildFailureResult turns a failed build into a step result. A `push: true` build rejected
// because the immutable tag already exists, with every tag now present in the registry, is a
// success: another run published the image first.
func buildFailureResult(ctx context.Context, vars *Variables, config *container.BuildConfig, image string, buildErr error) (*StepResult, error) {
	if config.Push {
		recheck := registryRecheck{AtmosConfig: vars.AtmosConfig, Env: vars.Env}
		if recheck.publishedByAnotherRun(ctx, config.Tags, buildErr, container.IsBuildPushRejection) {
			return NewStepResult(image).
				WithMetadata("image", image).
				WithMetadata("already_published", true).
				WithMetadata(exitCodeMetadata, 0), nil
		}
	}
	return NewStepResult(image).
		WithMetadata(exitCodeMetadata, 1).
		WithMetadata("image", image).
		WithError(buildErr.Error()), buildErr
}

// validateBuildxPublish checks the `push` and `platforms` build fields, which only Buildx supports.
func validateBuildxPublish(step *schema.WorkflowStep, build *schema.ContainerBuildStep) error {
	if !build.Push && len(build.Platforms) == 0 {
		return nil
	}
	if build.Bake != nil {
		field, value := "build.push", "true"
		if !build.Push {
			field, value = "build.platforms", strings.Join(build.Platforms, ",")
		}
		return invalidContainerField(step, field, value, "`"+field+"` is not supported with `build.bake`; use `build.bake.push` and a `build.bake.set` platform override instead")
	}
	if build.Engine != containerBuildEngineBuildx {
		field := "build.push"
		if !build.Push {
			field = "build.platforms"
		}
		return invalidContainerField(step, "build.engine", build.Engine, "`"+field+"` requires `engine: buildx`")
	}
	if build.Push && len(nonEmptyStrings(build.Tags)) == 0 {
		return missingContainerField(step, "build.tags", "`build.push` needs at least one tag naming the registry image")
	}
	return nil
}

// buildPublishes reports whether a build step pushes its image: `push: true`, or `bake.push`.
func buildPublishes(build *schema.ContainerBuildStep) bool {
	return build.Push || (build.Bake != nil && build.Bake.Push)
}

// declaresUnpublishedImages reports whether a step declares `artifacts.images` while its build
// never pushes, so the declared image can never appear in the registry from this step.
func declaresUnpublishedImages(step *schema.WorkflowStep, build *schema.ContainerBuildStep) bool {
	return step.Artifacts != nil && len(step.Artifacts.Images) > 0 && !buildPublishes(build)
}

// warnUnpublishedImages emits the one-time execution warning for a build that declares
// `artifacts.images` but never publishes.
func warnUnpublishedImages(step *schema.WorkflowStep, build *schema.ContainerBuildStep) {
	if !declaresUnpublishedImages(step, build) {
		return
	}
	ui.Warningf("Step `%s` declares `artifacts.images` but its build does not push, so this step does not publish the image and runs again for as long as the image is missing. Set `push: true` (with `engine: buildx`) or add a separate `action: push` step.", step.Name)
}
