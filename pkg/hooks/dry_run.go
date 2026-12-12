package hooks

import (
	"fmt"
	"strings"

	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/ui"
)

// Step types whose handlers honor `WorkflowStep.DryRun` themselves: they print what they would
// do (a container build prints its buildx command, an artifact publication plans without
// writing) and execute nothing with side effects.
const (
	stepTypeContainer = "container"
	stepTypePublish   = "publish"
)

// stepPreviewsNatively reports whether the step type previews itself when `DryRun` is set. Every
// other step type ignores the flag and would run for real, so a dry run must not execute it.
// An empty type is a shell step.
func stepPreviewsNatively(stepType string) bool {
	switch stepType {
	case stepTypeContainer, stepTypePublish, schema.TaskTypeScript, schema.TaskTypeArtifact:
		return true
	default:
		return false
	}
}

// isStepEngine reports whether the kind runs steps from the shared step registry, whose steps can
// run in their own dry-run mode. Every other kind is not executed under a dry run.
func isStepEngine(kind *Kind) bool {
	if kind == nil {
		return false
	}
	switch kind.Engine.(type) {
	case *stepEngine, *stepsEngine:
		return true
	default:
		return false
	}
}

// previewMessage is the user-visible line for a hook that a dry run does not execute.
func previewMessage(name, kind string, event HookEvent) string {
	return "Hook preview (not executed): " + name + " (kind " + kind + ", event " + string(event.Normalize()) + ")"
}

// previewHook reports a hook that would have fired but is not executed because the component
// operation is a dry run. The line goes to the UI channel so it shows at the default log level.
func previewHook(name, kind string, event HookEvent) {
	log.Info("Hook preview (not executed)", logKeyHook, name, logKeyKind, kind, "event", event)
	ui.Info(previewMessage(name, kind, event))
	notifyPreviewObserver(name, kind, event)
}

// dryRunSkipMessage is the user-visible line for a step that a dry run does not execute because
// its type has no dry-run mode of its own.
func dryRunSkipMessage(step *schema.WorkflowStep) string {
	stepType := step.Type
	if stepType == "" {
		stepType = schema.TaskTypeShell
	}
	return "Step preview (not executed): " + step.Name + " (type " + stepType + ")"
}

// skippedImagesMessage is the user-visible line for a skipped step that declares
// `artifacts.images`, or an empty string for any other step. Such a step is skipped because every
// image it publishes already exists in the registry.
func skippedImagesMessage(step *schema.WorkflowStep) string {
	// An explicit `when:` can skip the step for a reason unrelated to the registry, so only the
	// implicit freshness condition is reported as "already published".
	if !declaresImages(step) || !step.When.IsZero() {
		return ""
	}
	return fmt.Sprintf("Skipped step %q: image already published (%s)", step.Name, strings.Join(step.Artifacts.Images, ", "))
}
