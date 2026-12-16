package exec

import (
	stderrors "errors"
	"maps"
	"reflect"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/edition"
	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/schema"
	atmostmpl "github.com/cloudposse/atmos/pkg/template"
	"github.com/cloudposse/atmos/pkg/template/delimiters"
	u "github.com/cloudposse/atmos/pkg/utils"
)

// Locals are scoped within a manifest: root-level `locals` are visible everywhere in the file, the
// `locals` of a component type section (`terraform`, `helmfile`, `packer`) only in that section and
// in the components of that type, and a component's own `locals` only in that component.
//
// Earlier editions rendered the whole manifest with one flat map that merged the locals of every
// section, so a Helmfile component could read `terraform.locals`, a section local shadowed a
// component's own local of the same name, and a template that also referenced a component local
// lost the root-level locals. Projects pinned before localsScopesBehavior keep that flat map.

// localsScopesBehavior is the edition behavior key for scoped locals.
const localsScopesBehavior = "stacks.locals_scopes"

// localsScopeSections are the component type sections that can declare their own locals.
var localsScopeSections = []string{cfg.TerraformSectionName, cfg.HelmfileSectionName, cfg.PackerSectionName}

// localsScopesEnabled reports whether the active edition scopes locals per section and component.
// A malformed pin is returned as an error rather than silently selecting either path.
func localsScopesEnabled(atmosConfig *schema.AtmosConfiguration) (bool, error) {
	pin := ""
	if atmosConfig != nil {
		pin = atmosConfig.Edition
	}
	return edition.BehaviorChanged(pin, localsScopesBehavior)
}

// fileWideLocals returns the locals visible everywhere in a manifest: its root-level locals.
// The result is never nil, so a manifest with an empty `locals:` still enables template context.
func fileWideLocals(scopes *LocalsContext) map[string]any {
	if scopes == nil || scopes.Global == nil {
		return map[string]any{}
	}
	return maps.Clone(scopes.Global)
}

// cloneLocalsContext deep-copies a LocalsContext so a cached value is never shared.
func cloneLocalsContext(src *LocalsContext) *LocalsContext {
	if src == nil {
		return nil
	}
	dst := *src
	dst.Global = deepCopyLocals(src.Global)
	dst.Terraform = deepCopyLocals(src.Terraform)
	dst.Helmfile = deepCopyLocals(src.Helmfile)
	dst.Packer = deepCopyLocals(src.Packer)
	return &dst
}

// deepCopyLocals deep-copies a locals map, keeping nil as nil.
func deepCopyLocals(src map[string]any) map[string]any {
	if src == nil {
		return nil
	}
	return deepCopyLocalsValue(src).(map[string]any)
}

// deepCopyLocalsValue deep-copies the maps and slices of a decoded YAML value.
func deepCopyLocalsValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		result := make(map[string]any, len(typed))
		for k, v := range typed {
			result[k] = deepCopyLocalsValue(v)
		}
		return result
	case []any:
		result := make([]any, len(typed))
		for i, v := range typed {
			result[i] = deepCopyLocalsValue(v)
		}
		return result
	default:
		return value
	}
}

// manifestLocalsInput is a parsed manifest whose templates are about to be rendered at load time.
type manifestLocalsInput struct {
	yamlContent      string
	filePath         string
	relativeFilePath string
	// manifest is the parsed manifest. Its type sections and components are rendered in place.
	manifest map[string]any
	// context is the file-wide template context, whose `locals` are the root-level locals.
	context map[string]any
	delims  delimiters.Delimiters
	// deferMixed leaves a component template that reads fields other than locals for the component's render.
	// It is set when the whole-manifest render is deferred, so those fields bind to the component's values.
	deferMixed bool
	// deferredLocals are the names of the component locals that can only be resolved with the component's
	// context. A template that reads one of them is left for the component's render.
	deferredLocals map[string]bool
}

// scopeManifestLocals renders the references to locals in each component type section and each
// component of a manifest with the locals visible there, before the whole manifest is rendered with
// only the root-level locals. Each component's `locals` section is replaced by its resolved locals,
// including the root-level and type section locals, so a template that can only be rendered later
// with the component's full context still sees every local in its scope.
func scopeManifestLocals(atmosConfig *schema.AtmosConfiguration, in *manifestLocalsInput) error {
	enabled, err := localsScopesEnabled(atmosConfig)
	if err != nil || !enabled {
		return err
	}
	scopes := manifestLocalsScopes(atmosConfig, in)
	if scopes == nil {
		return nil
	}
	// Type section templates are inherited by components that may not keep any locals for their own render,
	// so they are rendered with the section's locals now, even when the whole-manifest render is deferred.
	sectionInput := *in
	sectionInput.deferMixed = false
	for _, sectionName := range localsScopeSections {
		if section, ok := in.manifest[sectionName].(map[string]any); ok {
			renderScopedLocals(atmosConfig, &sectionInput, section, scopes.MergeForComponentType(sectionName))
		}
	}
	components, ok := in.manifest[cfg.ComponentsSectionName].(map[string]any)
	if !ok {
		return nil
	}
	for componentType, typeComponents := range components {
		if typeMap, ok := typeComponents.(map[string]any); ok {
			if err := scopeTypeComponentsLocals(atmosConfig, in, typeMap, scopes.MergeForComponentType(componentType)); err != nil {
				return err
			}
		}
	}
	return nil
}

// manifestLocalsScopes returns the locals of each scope of a manifest that declares locals, or nil
// when there are none to scope. A manifest whose raw content cannot be read as YAML (such as a
// template file) has no scoped locals: its locals were already extracted for the file-wide context,
// which reports any error, so the scoping step is skipped rather than failing a second time.
func manifestLocalsScopes(atmosConfig *schema.AtmosConfiguration, in *manifestLocalsInput) *LocalsContext {
	if _, hasLocals := in.context[cfg.LocalsSectionName]; !hasLocals {
		return nil
	}
	extracted, err := extractLocalsFromRawYAML(atmosConfig, in.yamlContent, in.filePath)
	if err != nil {
		log.Debug("Skipping scoped locals", "file", in.relativeFilePath, "error", err)
		return nil
	}
	return extracted.scopes
}

// scopeTypeComponentsLocals scopes the locals of every component of one component type.
func scopeTypeComponentsLocals(atmosConfig *schema.AtmosConfiguration, in *manifestLocalsInput, typeComponents, typeLocals map[string]any) error {
	for name, value := range typeComponents {
		component, ok := value.(map[string]any)
		if !ok {
			continue
		}
		if err := scopeComponentLocals(atmosConfig, in, component, typeLocals); err != nil {
			return errUtils.Build(err).
				WithContext("file", in.relativeFilePath).
				WithContext("component", name).
				WithHintf("Fix the `locals` of component `%s` in `%s`", name, in.relativeFilePath).
				Err()
		}
	}
	return nil
}

// scopeComponentLocals resolves a component's own locals over the locals of its type section and
// renders the component's other sections with them. A component whose locals cannot be resolved
// yet (for example, one that references the component's full context) is left as written.
func scopeComponentLocals(atmosConfig *schema.AtmosConfiguration, in *manifestLocalsInput, component, typeLocals map[string]any) error {
	templateContext := make(map[string]any, len(in.context))
	for k, v := range in.context {
		if k != cfg.LocalsSectionName {
			templateContext[k] = v
		}
	}
	// Component locals are resolved without YAML functions: like the rest of the component, a
	// function in a component local is evaluated with the component, not while manifests load.
	resolved, err := ExtractAndResolveLocals(nil, component, typeLocals, in.relativeFilePath, templateContext, "")
	if err != nil {
		if stderrors.Is(err, errUtils.ErrLocalsCircularDep) {
			return err
		}
		log.Debug("Deferring component locals", "file", in.relativeFilePath, "error", err)
		// The templates that read only root-level and type section locals still see the type section's values;
		// those that read one of the component's own locals wait for the component's render.
		deferredInput := *in
		deferredInput.deferredLocals = declaredLocalNames(component)
		keepParentLocals(component, typeLocals)
		renderScopedLocals(atmosConfig, &deferredInput, component, typeLocals)
		return nil
	}
	renderScopedLocals(atmosConfig, in, component, resolved)
	// A component that declares locals keeps them for its later render, now including the root-level
	// and type section locals. A component without locals of its own gets them only when one of its
	// templates still references `.locals` and can only be rendered later with the component's
	// context; otherwise no `locals` section is added.
	_, declared := component[cfg.LocalsSectionName]
	if resolved != nil && (declared || hasDeferredLocalsReference(in, component)) {
		component[cfg.LocalsSectionName] = resolved
	}
	return nil
}

// keepParentLocals layers a component's own locals, as written, over the root-level and type section locals,
// so the later render with the component's full context still sees every local in the component's scope.
// Locals that are not a map are left as written for that render to report.
func keepParentLocals(component, typeLocals map[string]any) {
	declared, ok := component[cfg.LocalsSectionName].(map[string]any)
	if !ok {
		return
	}
	// Size from a single len(): a summed allocation size could overflow. The map grows for the declared locals.
	layered := make(map[string]any, len(typeLocals))
	maps.Copy(layered, typeLocals)
	maps.Copy(layered, declared)
	component[cfg.LocalsSectionName] = layered
}

// declaredLocalNames returns the names of a component's own locals as written. Locals that are not a map
// declare no names.
func declaredLocalNames(component map[string]any) map[string]bool {
	names := map[string]bool{}
	if declared, ok := component[cfg.LocalsSectionName].(map[string]any); ok {
		for name := range declared {
			names[name] = true
		}
	}
	return names
}

// hasDeferredLocalsReference reports whether a string in a component, outside the component's own
// top-level `locals` section, is a template that still references `.locals` after the load-time
// render. A key named `locals` deeper in the component, such as in a vars payload, is inspected.
func hasDeferredLocalsReference(in *manifestLocalsInput, component map[string]any) bool {
	for k, v := range component {
		if k != cfg.LocalsSectionName && containsLocalsTemplate(in, v) {
			return true
		}
	}
	return false
}

// containsLocalsTemplate reports whether a string in value is a template that references `.locals`, including
// through the root data, such as `index . "locals" "name"`.
func containsLocalsTemplate(in *manifestLocalsInput, value any) bool {
	switch typed := value.(type) {
	case map[string]any:
		for _, v := range typed {
			if containsLocalsTemplate(in, v) {
				return true
			}
		}
	case []any:
		for _, v := range typed {
			if containsLocalsTemplate(in, v) {
				return true
			}
		}
	case string:
		return in.delims.Contains(typed) && mentionsLocals(typed)
	}
	return false
}

// mentionsLocals reports whether a template's text names the locals field, as a field path or as a quoted key.
// It over-approximates on purpose: it decides only whether a component keeps its locals for its later render.
func mentionsLocals(text string) bool {
	return strings.Contains(text, "."+cfg.LocalsSectionName) ||
		strings.Contains(text, `"`+cfg.LocalsSectionName+`"`) ||
		strings.Contains(text, "`"+cfg.LocalsSectionName+"`")
}

// renderScopedLocals renders, in every key of section except `locals`, the templates that only
// reference locals, using scopedLocals as `.locals`.
func renderScopedLocals(atmosConfig *schema.AtmosConfiguration, in *manifestLocalsInput, section, scopedLocals map[string]any) {
	scopedContext := make(map[string]any, len(in.context))
	maps.Copy(scopedContext, in.context)
	scopedContext[cfg.LocalsSectionName] = scopedLocals
	for key, value := range section {
		if key == cfg.LocalsSectionName {
			continue
		}
		section[key] = renderLocalsReferences(atmosConfig, in, value, scopedContext)
	}
}

// renderLocalsReferences renders the strings in value whose templates only reference `.locals`.
// Any other template is left for the file-wide render, which keeps its existing behavior.
func renderLocalsReferences(atmosConfig *schema.AtmosConfiguration, in *manifestLocalsInput, value any, context map[string]any) any {
	switch typed := value.(type) {
	case map[string]any:
		for k, v := range typed {
			typed[k] = renderLocalsReferences(atmosConfig, in, v, context)
		}
		return typed
	case []any:
		for i, v := range typed {
			typed[i] = renderLocalsReferences(atmosConfig, in, v, context)
		}
		return typed
	case string:
		return renderLocalsString(atmosConfig, in, typed, context)
	default:
		return value
	}
}

// renderLocalsString renders one string whose template only references `.locals`. A plain reference
// keeps the referenced value's type. A string that fails to render is returned unchanged.
func renderLocalsString(atmosConfig *schema.AtmosConfiguration, in *manifestLocalsInput, value string, context map[string]any) any {
	if !in.delims.Contains(value) {
		return value
	}
	if _, tagged := yamlsource.Decode(value); tagged {
		return value
	}
	if readsDeferredLocal(value, in) {
		return value
	}
	if ref, ok, err := atmostmpl.ExtractPlainFieldRefWithDelimiters(value, in.delims); err == nil && ok {
		if !isLocalsRef(ref.Path) {
			return value
		}
		if resolved, found := atmostmpl.LookupFieldPath(context, ref.Path); found {
			return resolved
		}
		return value
	}
	if !templateNeedsScopedLocals(value, in, context) {
		return value
	}
	rendered, err := processTmpl(atmosConfig, &tmplInput{
		name: in.relativeFilePath, value: value, data: context, delims: in.delims,
		manifestLoadFile: in.relativeFilePath, sourceFile: in.filePath,
	})
	if err != nil {
		return value
	}
	return rendered
}

// templateNeedsScopedLocals reports whether a template that is not a plain reference must be rendered
// with the scoped locals now. A template that only references locals always is. A template that also
// references other fields is left for the file-wide render unless it references a local whose scoped
// value differs from the file-wide one: that render would otherwise insert the root-level value.
// A template that cannot be rendered with the file-wide context, such as one that references the
// component's own fields, fails to render here and is left as written.
func templateNeedsScopedLocals(value string, in *manifestLocalsInput, context map[string]any) bool {
	// The template is parsed with the manifest's delimiters, and its functions are not resolved, so a template
	// that calls a function such as `upper` is inspected too. Only real accesses in the parsed template count,
	// not text inside a string.
	access, err := atmostmpl.InspectFieldAccess(value, in.delims, cfg.LocalsSectionName)
	if err != nil {
		return false
	}
	onlyLocals, differs := classifyLocalsRefs(access.Refs, in, context)
	// When the whole-manifest render is deferred, a component template that also reads other fields is
	// rendered later with the component's context, where those fields have the component's values.
	if in.deferMixed && !onlyLocals {
		return false
	}
	// Access that is not a `.locals.<name>` path, such as `index .locals "name"` or `$.locals.name`, cannot
	// be compared per local, so any scoped local that differs counts. It is checked before an empty list of
	// field paths is rejected, because a variable access such as `$.locals.name` records no field path.
	if access.Indirect {
		return !reflect.DeepEqual(context[cfg.LocalsSectionName], in.context[cfg.LocalsSectionName])
	}
	if len(access.Refs) == 0 {
		return false
	}
	return onlyLocals || differs
}

// readsDeferredLocal reports whether a template reads one of the component locals that can only be resolved
// with the component's context. An access that is not a `.locals.<name>` path may read any of them.
func readsDeferredLocal(value string, in *manifestLocalsInput) bool {
	if len(in.deferredLocals) == 0 {
		return false
	}
	access, err := atmostmpl.InspectFieldAccess(value, in.delims, cfg.LocalsSectionName)
	if err != nil || access.Indirect {
		return true
	}
	for _, ref := range access.Refs {
		if isLocalsRef(ref.Path) && in.deferredLocals[ref.Path[1]] {
			return true
		}
	}
	return false
}

// deferredManifestTemplateInput returns the manifest kept when its load-time render is deferred to each
// component: the component templates that read locals and other fields are left as written, so the other
// fields bind to the component's values in that render. Without locals scoping input, or if that input
// cannot be prepared again, the manifest rendered for load time is kept.
func deferredManifestTemplateInput(atmosConfig *schema.AtmosConfiguration, in *manifestLocalsInput, rendered string) string {
	if in == nil {
		return rendered
	}
	deferred := *in
	deferred.deferMixed = true
	input, err := manifestTemplateInput(atmosConfig, &deferred)
	if err != nil {
		return rendered
	}
	return input
}

// manifestTemplateInput returns the manifest text to render at load time: the manifest with the references
// to locals rendered in each scope and plain field references replaced. With deferMixed, the component
// templates that also read other fields are left for the component's render. A manifest that is not YAML,
// such as a template file, is returned as written.
func manifestTemplateInput(atmosConfig *schema.AtmosConfiguration, in *manifestLocalsInput) (string, error) {
	rawStackConfig, isYAML := parseManifestYAML(atmosConfig, in)
	if !isYAML {
		return in.yamlContent, nil
	}
	in.manifest = rawStackConfig
	if err := scopeManifestLocals(atmosConfig, in); err != nil {
		return "", err
	}
	processedStructured, ok := processStructuredTemplateRefs(rawStackConfig, in.context, in.delims).(map[string]any)
	if !ok {
		return in.yamlContent, nil
	}
	if renderedStructured, err := u.ConvertToYAML(processedStructured); err == nil {
		return renderedStructured, nil
	}
	return in.yamlContent, nil
}

// parseManifestYAML parses the manifest text, and reports whether it is YAML. A template file can be valid
// only after it is rendered, so a manifest that does not parse is not an error here.
func parseManifestYAML(atmosConfig *schema.AtmosConfiguration, in *manifestLocalsInput) (map[string]any, bool) {
	manifest, err := u.UnmarshalYAMLFromFile[map[string]any](atmosConfig, in.yamlContent, in.filePath)
	return manifest, err == nil
}

// classifyLocalsRefs reports whether every field reference of a template is a local, whether any referenced
// local has a scoped value that differs from the file-wide one.
func classifyLocalsRefs(
	refs []atmostmpl.FieldRef, in *manifestLocalsInput, context map[string]any,
) (onlyLocals, differs bool) {
	onlyLocals = true
	for _, ref := range refs {
		if !isLocalsRef(ref.Path) {
			onlyLocals = false
			continue
		}
		scoped, scopedFound := atmostmpl.LookupFieldPath(context, ref.Path)
		fileWide, fileWideFound := atmostmpl.LookupFieldPath(in.context, ref.Path)
		if scopedFound != fileWideFound || !reflect.DeepEqual(scoped, fileWide) {
			differs = true
		}
	}
	return onlyLocals, differs
}

// isLocalsRef reports whether a field path starts at `.locals`.
func isLocalsRef(path []string) bool {
	return len(path) > 1 && path[0] == cfg.LocalsSectionName
}
