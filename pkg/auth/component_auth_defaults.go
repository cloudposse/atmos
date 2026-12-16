package auth

import (
	"strings"

	"github.com/cloudposse/atmos/pkg/merge"
	"github.com/cloudposse/atmos/pkg/perf"
)

// DefaultDeclarations records the results of the functions that a stack layer uses to set a whole identity or
// the whole `identities` map. A `default` in such a result is declared by that layer, not inherited from
// atmos.yaml, which is only known once the function has been evaluated.
type DefaultDeclarations struct {
	merge.YAMLFunctionProcessor
	watched map[string]bool
	results map[string]any
}

// ProcessYAMLFunctionString evaluates a function with the wrapped processor and records the result of a
// watched function.
func (d *DefaultDeclarations) ProcessYAMLFunctionString(value string) (any, error) {
	defer perf.Track(nil, "auth.DefaultDeclarations.ProcessYAMLFunctionString")()

	result, err := d.YAMLFunctionProcessor.ProcessYAMLFunctionString(value)
	if err == nil && d.watched[value] {
		d.results[value] = result
	}
	return result, err
}

// WatchDefaultDeclarations wraps processor so that it records the results of the functions in authCtx that a
// stack layer uses to set a whole identity or the whole `identities` map, for ClearInheritedDefaults. When no
// such function can affect an inherited default, processor is returned as is, with nil declarations.
func WatchDefaultDeclarations(processor merge.YAMLFunctionProcessor, authCtx *merge.DeferredMergeContext) (merge.YAMLFunctionProcessor, *DefaultDeclarations) {
	defer perf.Track(nil, "auth.WatchDefaultDeclarations")()

	if processor == nil || authCtx == nil || len(authCtx.InheritedMarkers) == 0 {
		return processor, nil
	}
	watched := map[string]bool{}
	for _, dv := range identityFunctions(authCtx) {
		watched[dv.Value.(string)] = true
	}
	if len(watched) == 0 {
		return processor, nil
	}
	declarations := &DefaultDeclarations{YAMLFunctionProcessor: processor, watched: watched, results: map[string]any{}}
	return declarations, declarations
}

// identityFunctions returns the unevaluated functions of the stack layers that set the whole `identities` map or
// a whole identity. The global layer, atmos.yaml, has precedence 0.
func identityFunctions(authCtx *merge.DeferredMergeContext) []*merge.DeferredValue {
	var functions []*merge.DeferredValue
	for _, values := range authCtx.GetDeferredValues() {
		for _, dv := range values {
			if _, isString := dv.Value.(string); isString && dv.IsFunction && dv.Precedence > 0 && isIdentityPath(dv.Path) {
				functions = append(functions, dv)
			}
		}
	}
	return functions
}

// isIdentityPath reports whether a path is the `identities` map or one identity in it.
func isIdentityPath(path []string) bool {
	return (len(path) == 1 || len(path) == 2) && path[0] == authLayerIdentitiesKey
}

// declaredDefaults returns, by lower-cased name, the identities for which a recorded function result sets
// `default`, to any value.
func (d *DefaultDeclarations) declaredDefaults(authCtx *merge.DeferredMergeContext) map[string]bool {
	declared := map[string]bool{}
	if d == nil {
		return declared
	}
	for _, dv := range identityFunctions(authCtx) {
		result, _ := d.results[dv.Value.(string)].(map[string]any)
		if len(dv.Path) == 2 {
			result = map[string]any{dv.Path[1]: result}
		}
		for name, identity := range result {
			if entry, ok := identity.(map[string]any); ok {
				if _, set := entry[authLayerDefaultKey]; set {
					declared[strings.ToLower(name)] = true
				}
			}
		}
	}
	return declared
}

// ClearInheritedDefaults applies "more specific wins" to default identities once every YAML function in a
// component's `auth` section is evaluated. The merge of the layers settles a literal `default: true` that a stack
// layer sets, but a `default` that is a function, or that a function setting a whole identity or the whole
// `identities` map returns, is only known after evaluation. When an identity whose default is not inherited from
// atmos.yaml has resolved to `default: true`, the stack has chosen the default, so the inherited defaults are
// cleared and a single default remains. A marker that a stack layer declares itself, literally or through a
// function recorded in declarations, is never cleared, so two defaults declared at the same level stay visible as
// a conflict. The inherited markers are recorded by MergeComponentAuth; without them there is nothing to clear.
func ClearInheritedDefaults(authCtx *merge.DeferredMergeContext, authSection map[string]any, declarations *DefaultDeclarations) {
	defer perf.Track(nil, "auth.ClearInheritedDefaults")()

	if authCtx == nil || len(authCtx.InheritedMarkers) == 0 {
		return
	}
	identities, _ := authSection[authLayerIdentitiesKey].(map[string]any)
	declared := declarations.declaredDefaults(authCtx)
	inherited := make(map[string]bool, len(authCtx.InheritedMarkers))
	for name := range authCtx.InheritedMarkers {
		if !declared[strings.ToLower(name)] {
			inherited[name] = true
		}
	}
	if !stackChoseDefault(inherited, identities) {
		return
	}
	for name := range inherited {
		if entry, ok := identities[name].(map[string]any); ok && entry[authLayerDefaultKey] == true {
			entry[authLayerDefaultKey] = false
		}
	}
}

// stackChoseDefault reports whether an identity whose default is not inherited is the default.
func stackChoseDefault(inherited map[string]bool, identities map[string]any) bool {
	for name, identity := range identities {
		if entry, ok := identity.(map[string]any); ok && entry[authLayerDefaultKey] == true && !inherited[name] {
			return true
		}
	}
	return false
}
