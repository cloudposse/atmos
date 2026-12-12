package hooks

import (
	"fmt"
	"strings"

	"github.com/cloudposse/atmos/pkg/edition"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

// behaviorStepBeforeOnFailure is the edition journal key for the transition from warning to
// failing when a `kind: step`/`kind: steps` hook fails on a `before.*` event.
const behaviorStepBeforeOnFailure = "hooks.step_before_on_failure"

// beforeEventPrefix prefixes every lifecycle event that fires before a component operation.
const beforeEventPrefix = "before."

// isBeforeEvent reports whether the event fires before the component operation runs.
func isBeforeEvent(event HookEvent) bool {
	return strings.HasPrefix(string(event.Normalize()), beforeEventPrefix)
}

// isStepKindName reports whether name is a kind that delegates to the shared step registry.
func isStepKindName(name string) bool {
	return name == stepKindName || name == stepsKindName
}

// editionPin returns the edition pin of the configuration, or an empty pin (the latest edition)
// when there is no configuration.
func editionPin(config *schema.AtmosConfiguration) string {
	if config == nil {
		return ""
	}
	return config.Edition
}

// defaultOnFailure is the single source of truth for the failure mode a hook gets when it sets
// no `on_failure` of its own. It starts from the kind's default (warn when the kind has none).
// The step kinds then fail closed on `before.*` events, because a failed `before.*` step means the
// component operation is about to run without something it depends on (for example an image a
// deploy references). Projects pinned to an edition older than the
// `hooks.step_before_on_failure` transition keep the kind default. Invalid pins return an error.
func defaultOnFailure(kind *Kind, hook *Hook, event HookEvent, pin string) (string, error) {
	mode := OnFailureWarn
	kindName := ""
	if kind != nil {
		kindName = kind.Name
		if kind.OnFailure != "" {
			mode = kind.OnFailure
		}
	}
	if kindName == "" && hook != nil {
		kindName = hook.Kind
	}
	if !isStepKindName(kindName) || mode != OnFailureWarn || !isBeforeEvent(event) {
		return mode, nil
	}
	failClosed, err := edition.BehaviorChanged(pin, behaviorStepBeforeOnFailure)
	if err != nil {
		return "", err
	}
	if failClosed {
		return OnFailureFail, nil
	}
	return mode, nil
}

// EffectiveOnFailure returns the failure mode that applies to hook: its own explicit `on_failure`
// when set, otherwise the default for its kind, event and edition pin.
func EffectiveOnFailure(hook *Hook, kind *Kind, event HookEvent, pin string) (string, error) {
	defer perf.Track(nil, "hooks.EffectiveOnFailure")()

	if hook != nil && hook.OnFailure != "" {
		return hook.OnFailure, nil
	}
	return defaultOnFailure(kind, hook, event, pin)
}

// ResolveDefaultsFor is ResolveDefaults plus the event- and edition-dependent `on_failure`
// default, so the hook that runs carries the effective failure mode. An explicit `on_failure`
// on the hook is never replaced.
func (k *Kind) ResolveDefaultsFor(hook *Hook, event HookEvent, pin string) (*Hook, error) {
	defer perf.Track(nil, "hooks.Kind.ResolveDefaultsFor")()

	resolved := k.ResolveDefaults(hook)
	if hook.OnFailure != "" {
		return resolved, nil
	}
	mode, err := defaultOnFailure(k, hook, event, pin)
	if err != nil {
		return nil, fmt.Errorf("resolve on_failure default for hook kind %q: %w", k.Name, err)
	}
	resolved.OnFailure = mode
	return resolved, nil
}
