package configschema

import (
	"reflect"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/invopop/jsonschema"

	"github.com/cloudposse/atmos/pkg/schema"
	u "github.com/cloudposse/atmos/pkg/utils"
)

const (
	schemaTitle = "JSON Schema for the Atmos CLI configuration (atmos.yaml). Version 1.0. https://atmos.tools"

	schemaDescription = "Configuration for the Atmos CLI, authored in atmos.yaml (or atmos.d fragments). " +
		"Generated from the Go configuration structs, so it always matches what Atmos actually reads."

	// The name of the shared `$defs` entry that models an Atmos YAML function
	// invocation in its authored (string) form.
	yamlFunctionDef = "yamlFunction"
	yamlFunctionRef = "#/$defs/" + yamlFunctionDef

	// JSON Schema type names used when constructing and inspecting subschemas.
	typeString  = "string"
	typeObject  = "object"
	typeArray   = "array"
	typeBoolean = "boolean"
	typeInteger = "integer"
	typeNumber  = "number"
	typeNull    = "null"
)

// excludedRootFields are AtmosConfiguration fields that carry yaml tags (so they
// survive serialization in `atmos describe config`) but are computed at runtime
// and must never appear in the authored-config schema. Fields tagged `yaml:"-"`
// are skipped by reflection automatically and do not need to be listed.
// TestEveryRootFieldIsClassified fails whenever a new AtmosConfiguration field is
// neither `yaml:"-"`, listed here, nor present in the generated schema.
var excludedRootFields = []string{
	"initialized",
	"basePathAbsolute",
	"stacksBaseAbsolutePath",
	"includeStackAbsolutePaths",
	"excludeStackAbsolutePaths",
	"terraformDirAbsolutePath",
	"helmfileDirAbsolutePath",
	"packerDirAbsolutePath",
	"ansibleDirAbsolutePath",
	"kubernetesDirAbsolutePath",
	"helmDirAbsolutePath",
	"stackConfigFilesRelativePaths",
	"stackConfigFilesAbsolutePaths",
	"stackType",
	"default",
	"cli_config_path",
	"stores_registry",
}

// atmosConfigYamlFunctions are the YAML functions supported when loading
// atmos.yaml (the dispatch in pkg/config/process_yaml.go). Stack-manifest-only
// functions (!terraform.output, !store, !secret, …) are intentionally absent;
// the classification is enforced by TestEveryYamlFunctionIsClassified.
var atmosConfigYamlFunctions = []string{
	u.AtmosYamlFuncAppend,
	u.AtmosYamlFuncCwd,
	u.AtmosYamlFuncEnv,
	u.AtmosYamlFuncExec,
	u.AtmosYamlFuncGitBranch,
	u.AtmosYamlFuncGitHost,
	u.AtmosYamlFuncGitName,
	u.AtmosYamlFuncGitOwner,
	u.AtmosYamlFuncGitRef,
	u.AtmosYamlFuncGitRepository,
	u.AtmosYamlFuncGitRoot,
	u.AtmosYamlFuncGitRootAlias,
	u.AtmosYamlFuncGitSha,
	u.AtmosYamlFuncGitUrl,
	u.AtmosYamlFuncInclude,
	u.AtmosYamlFuncIncludeRaw,
	u.AtmosYamlFuncRandom,
	u.AtmosYamlFuncUnset,
}

// typeMapper overrides reflection for types whose authored YAML forms differ
// from their Go representation. A fresh schema is returned per call because the
// reflector annotates the returned instance with field doc comments.
func typeMapper(t reflect.Type) *jsonschema.Schema {
	switch t {
	case reflect.TypeOf(schema.SkillRef{}):
		return &jsonschema.Schema{Type: typeString, Description: "Git ref or deferred !version dependency."}
	case reflect.TypeOf(time.Duration(0)):
		// Durations use the shared Atmos format (pkg/duration): Go duration strings,
		// days, keywords, or a bare number of seconds.
		return &jsonschema.Schema{AnyOf: []*jsonschema.Schema{
			{Type: typeString, Description: "Duration such as \"500ms\", \"30s\", \"5m\", \"1h30m\", or \"2d\"; a bare number means seconds."},
			{Type: typeNumber, Description: "Duration in seconds."},
		}}
	case reflect.TypeOf(schema.StepReady{}):
		// `ready:` is a pattern string or a mapping of streams to patterns
		// (see schema.StepReady.UnmarshalYAML).
		return readySchema()
	case reflect.TypeOf(schema.Condition{}):
		// `when:` supports scalar, list, and object forms
		// (see pkg/condition Condition.UnmarshalYAML).
		return &jsonschema.Schema{AnyOf: []*jsonschema.Schema{
			{Type: typeString, Description: "Predicate (always, never, ci, local, success, failure) or CEL expression."},
			{Type: typeBoolean},
			{Type: typeArray, Description: "Conditions that must all hold."},
			{Type: typeObject, Description: "Structured condition (all/any/not/cel)."},
		}}
	}
	return nil
}

// applyOverrides applies the curated delta between what reflection produces and
// what users may author in atmos.yaml. Every part of this delta is guarded by a
// ratchet test, so new configuration fields and new YAML functions must be
// classified here before the build goes green.
func applyOverrides(r *jsonschema.Reflector, root *jsonschema.Schema) {
	root.ID = jsonschema.ID(SchemaID)
	root.Title = schemaTitle
	root.Description = schemaDescription

	for _, field := range excludedRootFields {
		root.Properties.Delete(field)
	}

	if root.Definitions == nil {
		root.Definitions = jsonschema.Definitions{}
	}
	overrideSchemasSection(r, root)
	overrideComponentConfigurations(r, root)
	applyPolymorphicOverrides(root)
	credentials, _ := root.Definitions["Identity"].Properties.Get("credentials")
	credentials.Properties = jsonschema.NewProperties()
	credentials.Properties.Set("delivery", &jsonschema.Schema{AnyOf: []*jsonschema.Schema{
		{Type: typeString, Enum: []any{"profile", "env"}}, {Ref: yamlFunctionRef},
	}})
	allowYamlFunctions(root)
	// DependencyPath's custom decoder accepts only a pattern string or a
	// single literal key with a nonempty path. Replace its reflected internal
	// fields after the generic pass so an explicit literal cannot be null.
	literal := jsonschema.NewProperties()
	literal.Set("literal", &jsonschema.Schema{Type: typeString, MinLength: new(uint64(1))})
	root.Definitions["DependencyPath"] = &jsonschema.Schema{AnyOf: []*jsonschema.Schema{
		{Type: typeString},
		{Type: typeObject, Properties: literal, Required: []string{"literal"}, AdditionalProperties: jsonschema.FalseSchema},
	}}
	// Artifact trusted keys are decoded strictly and do not use the generic
	// string-to-slice coercion that other configuration fields support.
	if def := root.Definitions["ArtifactVerificationConfig"]; def != nil {
		if keys, ok := def.Properties.Get("trusted_keys"); ok {
			filtered := keys.AnyOf[:0]
			for _, branch := range keys.AnyOf {
				if branch.Type != typeString {
					filtered = append(filtered, branch)
				}
			}
			keys.AnyOf = filtered
		}
	}
}

// applyPolymorphicOverrides relaxes shapes that custom unmarshalers accept
// beyond what the Go field types declare. Polymorphic keys backed by `yaml:"-"`
// fields (e.g. Task `with:`, `background:`, `for:`) need no override — they are
// absent from the schema and admitted by permissive additionalProperties. The
// corpus test over examples/ is the backstop that surfaces missing entries.
func applyPolymorphicOverrides(root *jsonschema.Schema) {
	// Custom command steps accept a plain-string shell shorthand
	// (see schema.Tasks.UnmarshalYAML).
	if tasks, ok := root.Definitions["Tasks"]; ok && tasks.Items != nil {
		tasks.Items = anyOfWith(tasks.Items, &jsonschema.Schema{
			Type:        "string",
			Description: "Shell command shorthand for a step.",
		})
	}

	// dependencies.commands/dependencies.workflows entries accept a plain-string
	// name shorthand, equivalent to {name: <value>} with no flags/args/file
	// override (see schema.UnitDependencies.UnmarshalYAML).
	if unitDeps, ok := root.Definitions["UnitDependencies"]; ok && unitDeps.Items != nil {
		unitDeps.Items = anyOfWith(unitDeps.Items, &jsonschema.Schema{
			Type:        "string",
			Description: "Dependency name shorthand, equivalent to {name: <value>}.",
		})
	}

	// CLI-config `import:` entries accept a plain-string path/glob/URL shorthand
	// (an optional / fail-open import) in addition to the object form
	// (see schema.ConfigImportsDecodeHook and schema.ConfigImport).
	if configImports, ok := root.Definitions["ConfigImports"]; ok && configImports.Items != nil {
		configImports.Items = anyOfWith(configImports.Items, &jsonschema.Schema{
			Type:        "string",
			Description: "Import path, glob, or remote URL (optional - a failed import is warned and skipped).",
		})
	}

	// The top-level `import` key also accepts a single scalar string (the loader's
	// StringToSliceHookFunc coerces `import: path` into a one-element list) in addition to the
	// array form. The field is a $ref to ConfigImports, so the generic array-scalar coercion in
	// authoredAlternatives does not fire; add the scalar alternative on the property explicitly.
	if imp, ok := root.Properties.Get("import"); ok && imp != nil {
		root.Properties.Set("import", anyOfWith(imp, &jsonschema.Schema{
			Type:        typeString,
			Description: "Single import path, glob, or remote URL (optional - fail open).",
		}))
	}

	applyDefinitionPropertyAlternatives(root)
}

func applyDefinitionPropertyAlternatives(root *jsonschema.Schema) {
	// Definition properties whose decode hooks or weakly-typed decoding (see
	// schema.Task.UnmarshalYAML, commandEnvMapDecodeHook, Terminal.IsPagerEnabled)
	// accept more shapes than the Go field declares.
	propertyAlternatives := map[string]map[string][]*jsonschema.Schema{
		"Task": {
			// output/prompt: scalar or structured object.
			"output": {{Type: typeObject}},
			"prompt": {{Type: typeObject}},
			// default: string, boolean, or number (depends on the step type).
			"default": {{Type: typeBoolean}, {Type: typeNumber}},
			// padding/margin: "1 2" string or bare integer shorthand.
			"padding": {{Type: typeInteger}},
			"margin":  {{Type: typeInteger}},
			// query: the http step maps query-string parameters; the artifact step takes search text.
			"query": {{Type: typeString}},
		},
		"WorkflowStep": {
			// query: preserve the mapping shape for http and scalar search text for artifact steps.
			"query": {{Type: typeString}, {Ref: yamlFunctionRef}},
		},
		"Command": {
			// env accepts the map form ({KEY: value}) in addition to the list
			// of {key, value} entries (commandEnvMapDecodeHook).
			"env": {{Type: typeObject}},
		},
		"Terminal": {
			// pager is a string flag ("less", "on", "false"); booleans are
			// accepted and coerced (Terminal.IsPagerEnabled).
			"pager": {{Type: typeBoolean}},
		},
		"Logs": {
			// color accepts every strconv.ParseBool spelling (validateLogsColorConfig),
			// including quoted strings and the integers 0 and 1.
			"color": {
				{Type: typeString, Pattern: `^(?:1|0|t|f|T|F|TRUE|True|true|FALSE|False|false)$`},
				{Type: typeInteger, Enum: []any{0, 1}},
			},
		},
		"ComponentDependency": {
			// required values are rendered before they are parsed as booleans, so
			// templates and their resulting strings must be accepted.
			"required": {{Type: typeString}},
		},
	}
	for defName, alternativesByProperty := range propertyAlternatives {
		def, ok := root.Definitions[defName]
		if !ok || def.Properties == nil {
			continue
		}
		for name, alternatives := range alternativesByProperty {
			if existing, found := def.Properties.Get(name); found && existing != nil {
				def.Properties.Set(name, anyOfWith(existing, alternatives...))
			}
		}
	}
}

// anyOfWith returns an anyOf of the original subschema and the alternatives,
// hoisting the description so editors keep surfacing it on hover.
func anyOfWith(s *jsonschema.Schema, alternatives ...*jsonschema.Schema) *jsonschema.Schema {
	description := s.Description
	s.Description = ""
	return &jsonschema.Schema{
		AnyOf:       append([]*jsonschema.Schema{s}, alternatives...),
		Description: description,
	}
}

// overrideSchemasSection replaces the weakly-typed `schemas` property
// (map[string]any with a custom unmarshaler — see
// schema.AtmosConfiguration.UnmarshalYAML) with its real contract: each entry is
// a plain path/URL string, a ResourcePath ({base_path}), or a SchemaRegistry
// ({manifest, schema, matches}).
func overrideSchemasSection(r *jsonschema.Reflector, root *jsonschema.Schema) {
	description := ""
	if existing, ok := root.Properties.Get("schemas"); ok && existing != nil {
		description = existing.Description
	}
	root.Properties.Set("schemas", &jsonschema.Schema{
		Type:        "object",
		Description: description,
		AdditionalProperties: &jsonschema.Schema{
			AnyOf: []*jsonschema.Schema{
				{Type: typeString, Description: "Path or URL of the schema resource."},
				reflectDefinitionRef(r, root, &schema.ResourcePath{}),
				reflectDefinitionRef(r, root, &schema.SchemaRegistry{}),
			},
		},
	})
}

// reflectDefinitionRef reflects v into root's `$defs` and returns a `$ref` to it,
// so polymorphic sections stay derived from the Go structs instead of being
// hand-written here.
func reflectDefinitionRef(r *jsonschema.Reflector, root *jsonschema.Schema, v any) *jsonschema.Schema {
	name := reflect.TypeOf(v).Elem().Name()
	sub := r.Reflect(v)
	for n, d := range sub.Definitions {
		root.Definitions[n] = d
	}
	sub.Definitions = nil
	sub.Version = ""
	sub.ID = ""
	root.Definitions[name] = sub
	return &jsonschema.Schema{Ref: "#/$defs/" + name}
}

// allowYamlFunctions rewrites the schema so any constrained value may
// alternatively be an Atmos YAML function invocation (e.g.
// `logs: !include shared.yaml`): every subschema that would reject the authored
// string form gains an anyOf alternative referencing the yamlFunction
// definition. This mirrors the atmos-manifest schema's `^!include` pattern
// approach and works both for `atmos validate schema` (which stringifies custom
// tags) and for editors (yaml-language-server treats custom-tagged nodes as
// scalars).
func allowYamlFunctions(root *jsonschema.Schema) {
	root.Definitions[yamlFunctionDef] = &jsonschema.Schema{
		Type:        "string",
		Pattern:     yamlFunctionPattern(),
		Description: "Atmos YAML function invocation whose result replaces this value when atmos.yaml is loaded (e.g. `!include`, `!env`, `!exec`).",
	}
	for _, def := range root.Definitions {
		wrapChildren(def)
	}
	wrapChildren(root)
}

// yamlFunctionPattern builds a regular expression matching any supported YAML
// function invocation in its stringified form ("!include cfg.yaml"). Longer
// names sort first so prefixes ("!include") cannot shadow extensions
// ("!include.raw") in engines that report the first alternative.
func yamlFunctionPattern() string {
	tags := make([]string, len(atmosConfigYamlFunctions))
	copy(tags, atmosConfigYamlFunctions)
	sort.Slice(tags, func(i, j int) bool {
		if len(tags[i]) != len(tags[j]) {
			return len(tags[i]) > len(tags[j])
		}
		return tags[i] < tags[j]
	})
	escaped := make([]string, 0, len(tags))
	for _, tag := range tags {
		escaped = append(escaped, regexp.QuoteMeta(tag))
	}
	return "^(?:" + strings.Join(escaped, "|") + ")(?:\\s|$)"
}

// wrapChildren recursively rewrites every constrained child subschema into an
// anyOf of itself and the authored alternatives (null, and a YAML function
// where the original would reject its string form). Definitions are wrapped at
// their reference sites, never at the definition root, so `$ref` targets stay
// plain objects. Pre-existing anyOf wrappers (polymorphic overrides) gain a
// null branch in place instead of being nested.
func wrapChildren(s *jsonschema.Schema) {
	if s == nil {
		return
	}
	if s.Properties != nil {
		for pair := s.Properties.Oldest(); pair != nil; pair = pair.Next() {
			child := pair.Value
			wrapChildren(child)
			s.Properties.Set(pair.Key, wrapped(child))
		}
	}
	if s.Items != nil {
		wrapChildren(s.Items)
		s.Items = wrapped(s.Items)
	}
	if s.AdditionalProperties != nil {
		wrapChildren(s.AdditionalProperties)
		s.AdditionalProperties = wrapped(s.AdditionalProperties)
	}
	for key, sub := range s.PatternProperties {
		wrapChildren(sub)
		s.PatternProperties[key] = wrapped(sub)
	}
	for _, sub := range s.AnyOf {
		wrapChildren(sub)
	}
	for _, sub := range s.OneOf {
		wrapChildren(sub)
	}
	for _, sub := range s.AllOf {
		wrapChildren(sub)
	}
}

// wrapped returns the subschema rewritten to accept its authored alternatives:
// null (an empty value like `env:` decodes to null and means "unset" to Viper)
// and, where the original would reject it, the string form of a YAML function
// invocation. Unconstrained subschemas are returned as-is; a pre-existing anyOf
// wrapper gains a null branch in place.
func wrapped(s *jsonschema.Schema) *jsonschema.Schema {
	switch {
	case s == nil:
		return nil
	case isAnyOfWrapper(s):
		if !anyOfAcceptsNull(s.AnyOf) {
			s.AnyOf = append(s.AnyOf, &jsonschema.Schema{Type: typeNull})
		}
		if !anyOfAcceptsYamlFunction(s.AnyOf) {
			s.AnyOf = append(s.AnyOf, &jsonschema.Schema{Ref: yamlFunctionRef})
		}
		return s
	case s.Ref == "" && s.Type == "" || s.Type == typeNull:
		return s
	}
	return anyOfWith(s, authoredAlternatives(s)...)
}

// isAnyOfWrapper reports whether the subschema is a bare anyOf wrapper (a
// polymorphic override or a wrapper produced by this pass).
func isAnyOfWrapper(s *jsonschema.Schema) bool {
	return len(s.AnyOf) > 0 && s.Type == "" && s.Ref == ""
}

// authoredAlternatives returns the alternative shapes a constrained value also
// accepts when authored in atmos.yaml.
func authoredAlternatives(s *jsonschema.Schema) []*jsonschema.Schema {
	alternatives := []*jsonschema.Schema{{Type: typeNull}}
	if rejectsYamlFunctionString(s) {
		alternatives = append(alternatives, &jsonschema.Schema{Ref: yamlFunctionRef})
	}
	// String-list fields also accept a scalar string: the loader's
	// StringToSliceHookFunc coerces `import: "path"` into a one-element list.
	if s.Type == typeArray {
		if scalar := stringListScalar(s.Items); scalar != nil {
			alternatives = append(alternatives, scalar)
		}
	}
	return alternatives
}

// stringListScalar describes the comma-separated form accepted by StringToSliceHookFunc.
// For enumerated items each token must match exactly. An empty string decodes to an empty list.
func stringListScalar(items *jsonschema.Schema) *jsonschema.Schema {
	if items == nil {
		return nil
	}
	if items.Type != typeString {
		for _, branch := range items.AnyOf {
			if branch != nil && branch.Type == typeString {
				return stringListScalar(branch)
			}
		}
		return nil
	}
	scalar := &jsonschema.Schema{Type: typeString}
	if len(items.Enum) > 0 {
		var names []string
		for _, value := range items.Enum {
			if name, ok := value.(string); ok {
				names = append(names, regexp.QuoteMeta(name))
			}
		}
		token := "(?:" + strings.Join(names, "|") + ")"
		scalar.Pattern = "^(?:" + token + "(?:," + token + ")*)?$"
	}
	return scalar
}

// anyOfAcceptsNull reports whether one of the branches already admits null.
func anyOfAcceptsNull(branches []*jsonschema.Schema) bool {
	for _, branch := range branches {
		if branch != nil && branch.Type == typeNull {
			return true
		}
	}
	return false
}

// anyOfAcceptsYamlFunction reports whether one of the branches already admits
// the authored string form of a YAML function invocation (an unconstrained
// string branch, or the yamlFunction reference itself).
func anyOfAcceptsYamlFunction(branches []*jsonschema.Schema) bool {
	for _, branch := range branches {
		if branch == nil {
			continue
		}
		if branch.Ref == yamlFunctionRef {
			return true
		}
		if branch.Type == typeString && !rejectsYamlFunctionString(branch) {
			return true
		}
	}
	return false
}

// rejectsYamlFunctionString reports whether a subschema would reject the
// authored string form of a YAML function invocation. Unconstrained strings
// already accept it.
func rejectsYamlFunctionString(s *jsonschema.Schema) bool {
	if s.Ref != "" {
		return s.Ref != yamlFunctionRef
	}
	switch s.Type {
	case typeObject, typeArray, typeBoolean, typeInteger, typeNumber:
		return true
	case typeString:
		return len(s.Enum) > 0 || s.Pattern != "" || s.Format != "" || s.Const != nil
	default:
		return false
	}
}

// Dynamic configuration-provider names are map keys beside built-in Terraform
// fields. Reflection skips inline maps, so describe their value schema explicitly.
func overrideComponentConfigurations(r *jsonschema.Reflector, root *jsonschema.Schema) {
	terraform := root.Definitions["Terraform"]
	if terraform == nil {
		return
	}
	reflected := r.Reflect(&schema.ComponentConfiguration{})
	for name, definition := range reflected.Definitions {
		root.Definitions[name] = definition
	}
	reflected.Definitions = nil
	reflected.Version = ""
	reflected.ID = ""
	root.Definitions["ComponentConfiguration"] = reflected
	// A mapping opts in when either marker is present. Express presence as the
	// negation of both markers being absent, without requiring fields in partial
	// configuration fragments.
	unclaimed := jsonschema.NewProperties()
	unclaimed.Set("enabled", jsonschema.FalseSchema)
	unclaimed.Set("provider", jsonschema.FalseSchema)
	terraform.AdditionalProperties = &jsonschema.Schema{
		If:   &jsonschema.Schema{Type: typeObject, Not: &jsonschema.Schema{Properties: unclaimed}},
		Then: &jsonschema.Schema{Ref: "#/$defs/ComponentConfiguration"},
	}
}

// readySchema models a background step's `ready:` readiness check: a pattern matched against
// the combined output, or a mapping of stdout/stderr/output to a pattern or a list of patterns.
// It accepts what the decoder accepts (see schema.StepReady): a scalar pattern must not be blank,
// and a mapping must list at least one pattern across its streams, so `{stdout: [], stderr: ready}`
// is valid while `{stdout: []}` is not.
func readySchema() *jsonschema.Schema {
	minOne := uint64(1)
	patterns := func(description string) *jsonschema.Schema {
		return &jsonschema.Schema{Description: description, AnyOf: []*jsonschema.Schema{
			{Type: typeString},
			{Type: typeArray, Items: &jsonschema.Schema{Type: typeString}},
		}}
	}
	streams := []string{"stdout", "stderr", "output"}
	properties := jsonschema.NewProperties()
	properties.Set(streams[0], patterns("Patterns; stdout must match at least one."))
	properties.Set(streams[1], patterns("Patterns; stderr must match at least one."))
	properties.Set(streams[2], patterns("Patterns; stdout followed by stderr must match at least one."))
	// The mapping must list a pattern: not every stream it sets may be an empty list or null. The
	// check is a `not` without `required` (partial configs validate standalone), which the
	// nullable-authoring pass leaves as written, so a null stream never counts as a pattern.
	maxZero := uint64(0)
	allEmpty := jsonschema.NewProperties()
	for _, stream := range streams {
		allEmpty.Set(stream, &jsonschema.Schema{AnyOf: []*jsonschema.Schema{
			{Type: typeArray, MaxItems: &maxZero},
			{Type: typeNull},
		}})
	}
	return &jsonschema.Schema{AnyOf: []*jsonschema.Schema{
		{Type: typeString, Pattern: `\S`, Description: "Pattern matched against the combined output (stdout then stderr)."},
		{Type: typeObject, Properties: properties, AdditionalProperties: jsonschema.FalseSchema, MinProperties: &minOne, Not: &jsonschema.Schema{Properties: allEmpty}},
	}}
}
