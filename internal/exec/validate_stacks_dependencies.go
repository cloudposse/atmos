package exec

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"sort"

	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/dependency"
	"github.com/cloudposse/atmos/pkg/edition"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/scheduler/adapters"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/tags"
)

// requiredDependenciesValidationBehavior is the edition behavior key that makes `atmos validate stacks`
// report required component dependencies whose target cannot be used. Projects pinned before it keep
// validation silent about dependency targets, as earlier releases were.
const requiredDependenciesValidationBehavior = "stacks.validate_required_dependencies"

// ValidateStacksOption configures ValidateStacks.
type ValidateStacksOption func(*validateStacksOptions)

type validateStacksOptions struct {
	dependencies bool
}

// WithDependencyValidation makes ValidateStacks report every required Terraform dependency
// (`dependencies.components`) whose target is missing, abstract, or disabled. Callers that validate a
// subset of the manifests, such as `--exclude`, must not use it: a target defined in an excluded
// manifest would be reported as missing.
func WithDependencyValidation() ValidateStacksOption {
	defer perf.Track(nil, "exec.WithDependencyValidation")()

	return func(o *validateStacksOptions) {
		o.dependencies = true
	}
}

// requiredDependencyMessages returns one validation message per required Terraform dependency whose target
// the dependency graph cannot use. It reuses the graph builder of the commands that run components in
// dependency order, so validation reports exactly what those commands reject. Declarations whose target or
// `required` flag is a template are not reported, because validation does not render templates.
func requiredDependencyMessages(atmosConfig *schema.AtmosConfiguration, stacksMap map[string]any) ([]string, error) {
	enabled, err := edition.BehaviorChanged(atmosConfig.Edition, requiredDependenciesValidationBehavior)
	if err != nil || !enabled {
		return nil, err
	}
	logical, err := logicalTerraformStacks(context.Background(), atmosConfig, stacksMap)
	if err != nil {
		return nil, err
	}
	leftDelim, _ := tags.TemplateDelims(atmosConfig.Templates.Settings.Delimiters)
	graphErr := adapters.ValidateTerraformGraph(withoutTemplatedRequiredFlags(logical, leftDelim), leftDelim)

	return dependencyGraphMessages(graphErr), nil
}

// dependencyGraphMessages returns the sorted validation messages for the error of a collecting graph build.
func dependencyGraphMessages(graphErr error) []string {
	var messages []string
	// A graph that cannot be built, such as one with two components that share a node identity, aborts
	// the target check; report it instead of treating the aborted check as a successful validation.
	if errors.Is(graphErr, dependency.ErrNodeExists) {
		messages = append(messages, fmt.Sprintf(
			"Required component dependencies could not be checked because the dependency graph cannot be built: %s.\n\n"+
				"Commands that run components in dependency order reject this graph. "+
				"Rename a component or stack so that no two components share the same '<component>-<stack>' identity.",
			graphErr.Error(),
		))
	}
	for _, target := range dependencyTargetErrors(graphErr) {
		messages = append(messages, requiredDependencyMessage(target))
	}
	sort.Strings(messages)
	return messages
}

// withoutTemplatedRequiredFlags drops the dependency entries whose `required` value is still a template.
// The graph builder treats an unrendered `required` as the default (required), which is correct after
// templates are rendered but would report a dependency the template may make optional. The input is not
// modified.
func withoutTemplatedRequiredFlags(stacks map[string]any, leftDelim string) map[string]any {
	result := make(map[string]any, len(stacks))
	for stackName, stackValue := range stacks {
		result[stackName] = stackValue
		components, ok := nestedMap(stackValue, cfg.ComponentsSectionName, cfg.TerraformComponentType)
		if !ok {
			continue
		}
		filtered := make(map[string]any, len(components))
		for componentName, componentValue := range components {
			filtered[componentName] = withoutTemplatedRequiredEntries(componentValue, leftDelim, stackName)
		}
		result[stackName] = map[string]any{
			cfg.ComponentsSectionName: map[string]any{cfg.TerraformComponentType: filtered},
		}
	}
	return result
}

// withoutTemplatedRequiredEntries returns the component section without the `dependencies.components`
// declarations whose `required` value is a template. A declaration is identified by its component, kind and
// stack, with the defaults the dependency parser applies, and the last entry for an identity is the effective
// one, so a templated entry that follows a literal one for the same target defers the whole identity.
func withoutTemplatedRequiredEntries(componentValue any, leftDelim, stackName string) any {
	component, ok := componentValue.(map[string]any)
	if !ok {
		return componentValue
	}
	dependencies, ok := component[cfg.DependenciesSectionName].(map[string]any)
	if !ok {
		return componentValue
	}
	entries, ok := dependencies["components"].([]any)
	if !ok {
		return componentValue
	}
	deferred := deferredDependencyKeys(entries, leftDelim, stackName)
	kept := make([]any, 0, len(entries))
	for _, entry := range entries {
		if key, isKeyed := dependencyEntryKey(entry, stackName); isKeyed && deferred[key] {
			continue
		}
		kept = append(kept, entry)
	}
	if len(kept) == len(entries) {
		return componentValue
	}
	clonedDependencies := maps.Clone(dependencies)
	clonedDependencies["components"] = kept
	clonedComponent := maps.Clone(component)
	clonedComponent[cfg.DependenciesSectionName] = clonedDependencies
	return clonedComponent
}

// deferredDependencyKeys returns the identities whose effective (last) declaration has a templated `required`.
func deferredDependencyKeys(entries []any, leftDelim, stackName string) map[string]bool {
	effective := make(map[string]map[string]any, len(entries))
	for _, entry := range entries {
		if key, ok := dependencyEntryKey(entry, stackName); ok {
			effective[key], _ = entry.(map[string]any)
		}
	}
	deferred := make(map[string]bool)
	for key, entry := range effective {
		if required, isString := entry["required"].(string); isString && tags.SelectorUnresolved(required, leftDelim) {
			deferred[key] = true
		}
	}
	return deferred
}

// dependencyEntryKey returns the identity of a dependency entry: its component (`name` is an alias of
// `component`), kind and stack, defaulting to Terraform and the declaring stack as ParseComponentDependencies does.
func dependencyEntryKey(entry any, stackName string) (string, bool) {
	entryMap, ok := entry.(map[string]any)
	if !ok {
		return "", false
	}
	component, _ := entryMap["component"].(string)
	if component == "" {
		component, _ = entryMap["name"].(string)
	}
	if component == "" {
		return "", false
	}
	kind, _ := entryMap["kind"].(string)
	if kind == "" {
		kind = cfg.TerraformComponentType
	}
	stack, _ := entryMap["stack"].(string)
	if stack == "" {
		stack = stackName
	}
	return component + "\x00" + kind + "\x00" + stack, true
}

// nestedMap returns the map at the given keys below value.
func nestedMap(value any, keys ...string) (map[string]any, bool) {
	current, ok := value.(map[string]any)
	for _, key := range keys {
		if !ok {
			return nil, false
		}
		current, ok = current[key].(map[string]any)
	}
	return current, ok
}

// dependencyTargetErrors flattens a joined graph error into the errors that report an unusable required
// target. Other graph errors, such as declarations that still hold templates, are not reported by stack
// validation, which does not render templates.
func dependencyTargetErrors(err error) []*dependency.DependencyTargetError {
	if err == nil {
		return nil
	}
	//nolint:errorlint // The located errors are matched where they sit in the tree, not through wrappers.
	if t, ok := err.(*dependency.DependencyTargetError); ok {
		return []*dependency.DependencyTargetError{t}
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		var targets []*dependency.DependencyTargetError
		for _, child := range joined.Unwrap() {
			targets = append(targets, dependencyTargetErrors(child)...)
		}
		return targets
	}
	return dependencyTargetErrors(errors.Unwrap(err))
}

// requiredDependencyMessage describes an unusable required target and how to fix it.
func requiredDependencyMessage(target *dependency.DependencyTargetError) string {
	state := "missing or abstract"
	if target.Reason == dependency.TargetDisabled {
		state = "disabled"
	}
	return fmt.Sprintf(
		"The component '%s' in the stack '%s' requires the component '%s' in the stack '%s', which is %s.\n\n"+
			"Commands that run components in dependency order fail on this dependency. "+
			"Define or enable the target component, or set 'required: false' on the dependency to make it optional "+
			"(refer to https://atmos.tools/stacks/dependencies/components).",
		target.Component, target.Stack, target.TargetComponent, target.TargetStack, state,
	)
}
