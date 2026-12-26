package exec

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	stderrors "errors"
	"fmt"
	"hash/fnv"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"text/template"
	"unicode"

	cockroachErrors "github.com/cockroachdb/errors"
	"github.com/pkg/errors"
	"github.com/santhosh-tekuri/jsonschema/v5"
	"gopkg.in/yaml.v3"

	errUtils "github.com/cloudposse/atmos/errors"
	configurationadapter "github.com/cloudposse/atmos/pkg/component/configuration"
	"github.com/cloudposse/atmos/pkg/condition"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/function/literalsource"
	"github.com/cloudposse/atmos/pkg/function/starlarksource"
	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	log "github.com/cloudposse/atmos/pkg/logger"
	m "github.com/cloudposse/atmos/pkg/merge"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/policy/guard"
	"github.com/cloudposse/atmos/pkg/schema"
	stackimports "github.com/cloudposse/atmos/pkg/stack/imports"
	"github.com/cloudposse/atmos/pkg/stack/manifest"
	atmostmpl "github.com/cloudposse/atmos/pkg/template"
	"github.com/cloudposse/atmos/pkg/template/delimiters"
	templatepolicy "github.com/cloudposse/atmos/pkg/template/policy"
	"github.com/cloudposse/atmos/pkg/template/position"
	u "github.com/cloudposse/atmos/pkg/utils"
	"github.com/cloudposse/atmos/pkg/version/manager"
)

// Mutex to serialize writes to importsConfig maps during parallel import processing.
var importsConfigLock = &sync.Mutex{}

// extractLocalsResult holds the results of parsing raw YAML and extracting locals.
type extractLocalsResult struct {
	locals       map[string]any // Resolved locals.
	settings     map[string]any // Settings section (for template context).
	vars         map[string]any // Vars section (for template context).
	env          map[string]any // Env section (for template context).
	versionTrack string         // Stack-asserted version track.
	hasLocals    bool           // Whether any locals section exists in the file (including empty locals).
}

// localsExtractionCache memoizes extractLocalsFromRawYAML results keyed by a
// composite of the file path and a content fingerprint. Within a single command
// execution against a real filesystem, file content is immutable (and is itself
// cached via getFileContentSyncMap), so the parse + locals resolution is fully
// deterministic and may be served from cache on repeat imports of the same file.
//
// On the customer workload, extractLocalsFromRawYAML was called 22,181 times for
// ~836 unique files (~26 calls per file via transitive imports), accumulating 13s
// of cumulative CPU time. ~7s of that was UnmarshalYAMLFromFile re-parsing the
// same YAML content for the same file path. This cache eliminates the repeat work.
//
// The cache key includes a 64-bit FNV-1a hash of the YAML content so that test
// callers reusing the same logical file path with different content (a common
// pattern in stack_processor_utils_test.go) do not see stale results, and so that
// a future caller doing dynamic content generation cannot trip on a stale parse.
// FNV-1a was chosen for speed and stdlib availability; collisions on map-key
// strings are not a security concern here because the cache only feeds back to
// the same function under the same atmosConfig.
//
// Cached entries are deep-copied on retrieval (the result struct contains four
// maps: locals/settings/vars/env, all of which downstream consumers store into
// shared template contexts; mutating them would corrupt the cache). Deep-copy
// cost is dominated by map allocation and is typically <50µs per call — well
// below the 533µs avg of the un-cached path.
var localsExtractionCache sync.Map // map[string]*extractLocalsResult (immutable post-insert).

// hexBase is the base argument passed to strconv.FormatUint when building the
// hex-encoded portion of localsCacheKey.
const hexBase = 16

// localsCacheKey builds a stable cache key from the absolute file path and a
// content fingerprint. The fingerprint is a 64-bit FNV-1a hash of yamlContent
// so that the same file path used with two different contents (mostly a test
// pattern) yields two distinct cache entries.
func localsCacheKey(filePath, yamlContent string) string {
	h := fnv.New64a()
	_, _ = h.Write([]byte(yamlContent))
	return filePath + "@" + strconv.FormatUint(h.Sum64(), hexBase)
}

// cloneExtractLocalsResult deep-copies an extractLocalsResult so the cache value
// remains immutable across concurrent retrievals. Returns the same nil hint when
// the source is nil.
func cloneExtractLocalsResult(src *extractLocalsResult) *extractLocalsResult {
	if src == nil {
		return nil
	}
	dst := &extractLocalsResult{
		hasLocals:    src.hasLocals,
		versionTrack: src.versionTrack,
	}
	if src.locals != nil {
		if cloned, err := m.DeepCopyMap(src.locals); err == nil {
			dst.locals = cloned
		}
	}
	if src.settings != nil {
		if cloned, err := m.DeepCopyMap(src.settings); err == nil {
			dst.settings = cloned
		}
	}
	if src.vars != nil {
		if cloned, err := m.DeepCopyMap(src.vars); err == nil {
			dst.vars = cloned
		}
	}
	if src.env != nil {
		if cloned, err := m.DeepCopyMap(src.env); err == nil {
			dst.env = cloned
		}
	}
	return dst
}

// ClearLocalsExtractionCache clears the locals extraction cache.
// This should be called between independent operations (like tests) to ensure
// fresh processing of files whose on-disk content may have changed.
func ClearLocalsExtractionCache() {
	defer perf.Track(nil, "exec.ClearLocalsExtractionCache")()

	localsExtractionCache.Range(func(key, _ any) bool {
		localsExtractionCache.Delete(key)
		return true
	})
}

// extractLocalsFromRawYAML parses raw YAML content and extracts/resolves file-scoped locals.
// This function is called BEFORE template processing to make locals available during template execution.
// The raw YAML may contain unresolved templates like {{ .locals.X }}, which YAML treats as strings.
// The locals resolver handles resolving self-references between locals.
// Returns the resolved locals and other sections (settings, vars, env) that should be available during template processing.
//
// Locals are extracted and merged in order of specificity:
// 1. Global locals (root level)
// 2. Section-specific locals (terraform, helmfile, packer sections)
//
// Section-specific locals inherit from and can override global locals.
// All resolved locals are flattened into a single map for template processing.
//
// Results are memoized in localsExtractionCache keyed by filePath. See the cache
// declaration for rationale and the deep-copy contract.
func extractLocalsFromRawYAML(atmosConfig *schema.AtmosConfiguration, yamlContent string, filePath string) (*extractLocalsResult, error) {
	defer perf.Track(atmosConfig, "exec.extractLocalsFromRawYAML")()

	// Fast path: result is cached for this (file path, content fingerprint)
	// pair. Deep-copy on retrieval to keep the cache value immutable across
	// concurrent callers.
	cacheKey := localsCacheKey(filePath, yamlContent)
	if atmosConfig != nil {
		cacheKey += "\x00edition=" + atmosConfig.Edition
	}
	if atmosConfig != nil && atmosConfig.PreserveStackLiterals {
		cacheKey += "\x00stack-literals"
	}
	if raw, found := localsExtractionCache.Load(cacheKey); found {
		if cached, ok := raw.(*extractLocalsResult); ok {
			return cloneExtractLocalsResult(cached), nil
		}
	}

	// Parse raw YAML to extract the structure.
	// YAML treats template expressions like {{ .locals.X }} as plain strings,
	// so parsing succeeds even with unresolved templates.
	// Use Atmos's YAML unmarshaling which properly handles custom tags like !terraform.state
	// by converting them to strings (e.g., "!terraform.state component .output").
	// Create a default config if nil (UnmarshalYAMLFromFile requires non-nil config).
	configToUse := atmosConfig
	if configToUse == nil {
		configToUse = &schema.AtmosConfiguration{}
	}
	rawConfig, err := u.UnmarshalYAMLFromFile[map[string]any](configToUse, yamlContent, filePath)
	if err != nil {
		// Provide a helpful hint if the file might contain Go template directives
		// that aren't valid YAML. Files with .yaml.tmpl extension are processed
		// as templates first, which allows non-YAML-valid Go template syntax.
		// A tag the walker already explained (e.g. a Rain directive with its
		// migration hint) keeps that guidance; the generic ".yaml.tmpl" advice
		// is only for parse failures with no better explanation.
		if hints := cockroachErrors.GetAllHints(err); len(hints) > 0 {
			wrapped := fmt.Errorf("%w: failed to parse YAML for locals extraction: %w", errUtils.ErrInvalidStackManifest, err)
			for _, h := range hints {
				wrapped = cockroachErrors.WithHint(wrapped, h)
			}
			return nil, wrapped
		}
		// A bad YAML function argument is not a template problem, so it gets no hint.
		hint := ""
		if !strings.HasSuffix(filePath, u.TemplateExtension) && !stderrors.Is(err, errUtils.ErrInvalidArguments) {
			hint = " (hint: if this file contains Go template directives, rename it to .yaml.tmpl)"
		}
		return nil, fmt.Errorf("%w: failed to parse YAML for locals extraction%s: %w", errUtils.ErrInvalidStackManifest, hint, err)
	}

	if rawConfig == nil {
		empty := &extractLocalsResult{}
		localsExtractionCache.Store(cacheKey, empty)
		return cloneExtractLocalsResult(empty), nil
	}

	// Derive the stack name from the file path so that YAML functions like
	// !terraform.state (2-arg form) can resolve their implicit stack reference.
	// Previously, an empty string was passed here, which caused !terraform.state
	// to fail with "stack is required" (see GitHub issue #2080).
	currentStack := deriveStackNameForLocals(atmosConfig, rawConfig, filePath)

	localsCtx, err := ProcessStackLocals(atmosConfig, rawConfig, filePath, currentStack)
	if err != nil {
		return nil, fmt.Errorf("%w: failed to process stack locals: %w", errUtils.ErrInvalidStackManifest, err)
	}

	result := buildLocalsResult(rawConfig, localsCtx)
	// Cache the canonical result and return a deep copy so the cache remains
	// the single immutable source of truth. Concurrent goroutines that race
	// on the first cache miss for a given file path will both run the parse
	// (cheap given the cache hit on subsequent calls), and the later Store
	// silently wins — both results are identical for the same input.
	localsExtractionCache.Store(cacheKey, result)
	return cloneExtractLocalsResult(result), nil
}

// deriveStackNameForLocals derives the stack name from the file path and raw config
// so that YAML functions in locals (like !terraform.state) can use stack context.
// This uses the same logic as describe_locals.go (deriveStackName) to compute the
// stack name from the file path, vars section, and atmos config.
// Returns empty string if the stack name cannot be determined.
func deriveStackNameForLocals(atmosConfig *schema.AtmosConfiguration, rawConfig map[string]any, filePath string) string {
	if atmosConfig == nil {
		return ""
	}

	// Extract vars section for stack name derivation.
	var varsSection map[string]any
	if vs, ok := rawConfig[cfg.VarsSectionName].(map[string]any); ok {
		varsSection = vs
	}

	// Compute relative stack file name from file path.
	stackFileName := computeStackFileName(atmosConfig, filePath)
	if stackFileName == "" {
		return ""
	}

	return deriveStackName(atmosConfig, stackFileName, varsSection, rawConfig)
}

// computeStackFileName computes the relative stack file name from an absolute file path
// by stripping the stacks base path prefix and the file extension.
// This produces a name like "deploy/dev" or "orgs/acme/plat/dev/us-east-1".
func computeStackFileName(atmosConfig *schema.AtmosConfiguration, filePath string) string {
	if atmosConfig == nil {
		return ""
	}

	// Get the absolute stacks base path.
	stacksBasePath := filepath.Join(atmosConfig.BasePath, atmosConfig.Stacks.BasePath)
	absStacksBasePath, err := filepath.Abs(stacksBasePath)
	if err != nil {
		return ""
	}

	absFilePath, err := filepath.Abs(filePath)
	if err != nil {
		return ""
	}

	// Strip the base path prefix.
	rel, err := filepath.Rel(absStacksBasePath, absFilePath)
	if err != nil {
		return ""
	}

	// Remove known stack/template suffixes (longest first to handle .yaml.tmpl correctly).
	return trimStackSuffix(rel, u.YamlTemplateExtension, u.YmlTemplateExtension, u.YamlFileExtension, u.YmlFileExtension, manifest.HCLExtension, manifest.StarExtension)
}

// buildLocalsResult builds an extractLocalsResult from raw config and resolved locals context.
func buildLocalsResult(rawConfig map[string]any, localsCtx *LocalsContext) *extractLocalsResult {
	result := &extractLocalsResult{
		locals: localsCtx.MergeForTemplateContext(),
	}

	// Detect locals section presence (including empty locals).
	// This allows empty locals: {} to still enable template context.
	if _, ok := rawConfig[cfg.LocalsSectionName]; ok {
		result.hasLocals = true
	}
	if localsCtx.HasTerraformLocals || localsCtx.HasHelmfileLocals || localsCtx.HasPackerLocals {
		result.hasLocals = true
	}

	// Ensure locals map is never nil when hasLocals is true.
	if result.hasLocals && result.locals == nil {
		result.locals = make(map[string]any)
	}

	// Extract settings, vars, env sections for template context.
	if settings, ok := rawConfig[cfg.SettingsSectionName].(map[string]any); ok {
		result.settings = settings
	}
	if vars, ok := rawConfig[cfg.VarsSectionName].(map[string]any); ok {
		result.vars = vars
	}
	if env, ok := rawConfig[cfg.EnvSectionName].(map[string]any); ok {
		result.env = env
	}
	if versionSection, ok := rawConfig["version"].(map[string]any); ok {
		if track, ok := versionSection["track"].(string); ok {
			result.versionTrack = track
		}
	}

	return result
}

// processTemplatesInSection processes Go templates in a section (settings, vars, or env) using the provided context.
// This allows sections to reference resolved locals and other processed sections.
// Returns the processed section or an error if template processing fails.
// IMPORTANT: Uses ignoreMissingTemplateValues=false so that templates referencing values not in the
// current context (like {{ .atmos_component }}) will fail, and the caller can fall back to raw values.
// This preserves those templates for later processing when the full context is available.
func processTemplatesInSection(atmosConfig *schema.AtmosConfiguration, section map[string]any, context map[string]any, filePath string) (map[string]any, error) {
	defer perf.Track(atmosConfig, "exec.processTemplatesInSection")()

	if len(section) == 0 {
		return section, nil
	}

	delims, err := delimiters.Parse(atmosConfig.Templates.Settings.Delimiters)
	if err != nil {
		return nil, err
	}
	resolver := structuredTemplateRefResolver{atmosConfig: atmosConfig, context: context, delims: delims, filePath: filePath, section: true}
	processedSection, err := resolver.process(section, 0)
	if err != nil {
		return nil, stderrors.Join(errUtils.ErrInvalidStackManifest, fmt.Errorf("failed to process templates in section: %w", err))
	}
	sectionMap := processedSection.(map[string]any)
	deferredPlaceholder := resolver.placeholder

	// Convert section to YAML for template processing.
	yamlStr, err := u.ConvertToYAML(sectionMap)
	if err != nil {
		return nil, stderrors.Join(errUtils.ErrInvalidStackManifest, fmt.Errorf("failed to convert section to YAML: %w", err))
	}

	// Quick check: if no template markers, return as-is.
	// Deferred context values keep their '{{' behind a placeholder, so restore it
	// when this section has nothing left for the template pass to execute.
	if !delims.Contains(yamlStr) && resolver.inPlace.empty() {
		restored := restoreDeferredTemplateValue(sectionMap, delims, deferredPlaceholder).(map[string]any)
		rememberSectionSources(restored)
		return restored, nil
	}

	// Process templates in the YAML string.
	// Use ignoreMissingTemplateValues=false so templates with missing values fail
	// (e.g., {{ .atmos_component }} when component context isn't available yet).
	// The caller will fall back to raw values, preserving templates for later processing.
	processed, err := processTmpl(atmosConfig, &tmplInput{name: filePath, value: yamlStr, data: context, delims: delims, manifestLoadFile: filePath, sourceFile: filePath, yamlSource: true, inPlace: &resolver.inPlace})
	if err != nil {
		return nil, stderrors.Join(errUtils.ErrInvalidStackManifest, fmt.Errorf("failed to process templates in section: %w", err))
	}

	// Parse the processed YAML back to a map.
	var result map[string]any
	if err := yaml.Unmarshal([]byte(processed), &result); err != nil {
		return nil, stderrors.Join(errUtils.ErrInvalidStackManifest, fmt.Errorf("failed to parse processed section YAML: %w", err))
	}
	if deferredPlaceholder != "" && result != nil {
		result = restoreDeferredTemplateValue(result, delims, deferredPlaceholder).(map[string]any)
	}
	rememberSectionSources(result)

	return result, nil
}

// newDeferredTemplatePlaceholder returns a per-call placeholder that stands in for the left
// template delimiter while a context value that is still a template goes through YAML serialization
// and the manifest template pass. It starts with '*' so the encoder quotes the scalar; restoring
// the delimiter afterwards stays inside that quoting.
func newDeferredTemplatePlaceholder() string {
	return newTemplatePlaceholder("DEFERTMPL")
}

func newTemplatePlaceholder(kind string) string {
	var buf [16]byte
	_, _ = rand.Read(buf[:])
	return "*ATMOS" + kind + hex.EncodeToString(buf[:])
}

type structuredTemplateRefResolver struct {
	atmosConfig *schema.AtmosConfiguration
	context     map[string]any
	delims      delimiters.Delimiters
	filePath    string
	placeholder string
	inPlace     inPlaceTemplates
	// section is set for the contents of settings, vars or env, which arrive without their key. They are
	// data, even when they contain auth-shaped keys.
	section bool
}

func processStructuredTemplateRefs(atmosConfig *schema.AtmosConfiguration, value any, context map[string]any, delims delimiters.Delimiters, filePath string) (any, *structuredTemplateRefResolver, error) {
	resolver := &structuredTemplateRefResolver{
		atmosConfig: atmosConfig,
		context:     context,
		delims:      delims,
		filePath:    filePath,
	}
	processed, err := resolver.process(value, 0)
	return processed, resolver, err
}

// credentialPath locates the templates only authentication may render (see templatesource.Protect).
// The "*" stands for the identity name.
var credentialPath = []string{cfg.AuthSectionName, "identities", "*", "spec", "env"}

// notCredentials marks vars and settings, which are data even when they contain auth-shaped keys.
const notCredentials = -1

// credentialStep returns how many leading keys of credentialPath are matched after descending into
// key from a parent that matched depth of them.
func credentialStep(depth int, key string) int {
	switch {
	case depth == notCredentials || depth == len(credentialPath):
		return depth
	case depth > 0 && (credentialPath[depth] == "*" || credentialPath[depth] == key):
		return depth + 1
	case key == credentialPath[0]:
		return 1
	case key == cfg.VarsSectionName || key == cfg.SettingsSectionName:
		return notCredentials
	default:
		return 0
	}
}

func (r *structuredTemplateRefResolver) process(value any, depth int) (any, error) {
	switch typed := value.(type) {
	case map[string]any:
		result := make(map[string]any, len(typed))
		for k, v := range typed {
			processed, err := r.process(v, credentialStep(depth, k))
			if err != nil {
				return nil, err
			}
			result[k] = processed
		}
		return result, nil
	case []any:
		result := make([]any, len(typed))
		for i, v := range typed {
			processed, err := r.process(v, depth)
			if err != nil {
				return nil, err
			}
			result[i] = processed
		}
		return result, nil
	case string:
		ref, ok, err := atmostmpl.ExtractPlainFieldRefWithDelimiters(typed, r.delims)
		if err != nil || !ok {
			return typed, nil
		}
		if resolved, found := atmostmpl.LookupFieldPath(r.context, ref.Path); found {
			value, err := r.resolveContextValue(resolved, depth)
			if err != nil {
				// Name the reference, not the value: actions rendered earlier can have put a secret in it.
				return nil, fmt.Errorf("value of %q: %w", typed, err)
			}
			return value, nil
		}
		return typed, nil
	default:
		return value, nil
	}
}

// resolveContextValue substitutes a resolved import-context value.
// Maps and slices are copied and their items handled like scalar values.
// A string that is still a template is rendered when this context can resolve it, so a
// settings value such as "{{ .locals.stage }}" stays available to a later vars template.
// When it cannot be resolved, the template text is kept for the later full-context pass,
// with the left delimiter neutralized so it is not executed here and YAML quoting survives an apostrophe.
// Credential templates are always kept, because only authentication may render them.
func (r *structuredTemplateRefResolver) resolveContextValue(resolved any, depth int) (any, error) {
	switch typed := resolved.(type) {
	case map[string]any:
		result := make(map[string]any, len(typed))
		for key, item := range typed {
			val, err := r.resolveContextValue(item, credentialStep(depth, key))
			if err != nil {
				return nil, err
			}
			result[key] = val
		}
		return result, nil
	case []any:
		result := make([]any, len(typed))
		for i, item := range typed {
			val, err := r.resolveContextValue(item, depth)
			if err != nil {
				return nil, err
			}
			result[i] = val
		}
		return result, nil
	case string:
		if depth == len(credentialPath) && !r.section {
			return r.deferContextString(typed), nil
		}
		return r.resolveContextString(typed, depth)
	default:
		return resolved, nil
	}
}

func (r *structuredTemplateRefResolver) renderContextString(str string) (string, error) {
	manifestLoadFile := r.filePath
	if manifestLoadFile == "" {
		manifestLoadFile = "import-context-value"
	}
	return processTmpl(r.atmosConfig, &tmplInput{
		name:          "import-context-value",
		value:         str,
		data:          r.context,
		delims:        r.delims,
		ignoreMissing: false,
		// Context values are rendered during stack loading, so atmos.Component stays guarded.
		manifestLoadFile: manifestLoadFile,
		sourceFile:       r.filePath,
	})
}

// runsInPlace reports whether the pass that follows executes a template left at this depth. That pass
// skips auth-shaped values, and for a whole manifest it only knows the default delimiters.
func (r *structuredTemplateRefResolver) runsInPlace(depth int) bool {
	if r.section {
		return depth != len(credentialPath)
	}
	left, right := r.delimiterPair()
	return left == delimiters.DefaultLeft && right == delimiters.DefaultRight
}

// leaveInPlace leaves str for the pass that follows, which runs it in document order. If that pass
// does not execute templates left at this depth, str is deferred to the components.
func (r *structuredTemplateRefResolver) leaveInPlace(str string, depth int) (string, error) {
	if !r.runsInPlace(depth) {
		return r.deferToComponents(str)
	}
	// Decoding a processed section drops native tags, so a function in a section stays encoded.
	if source, ok := yamlsource.Decode(str); ok && !r.section {
		return r.inPlace.addSource(source), nil
	}
	return r.inPlace.add(str), nil
}

func (r *structuredTemplateRefResolver) resolveContextString(str string, depth int) (string, error) {
	// A loader-encoded !starlark body is left for the manifest pass, which shields it from templates.
	if !r.delims.Contains(str) || starlarksource.IsEncoded(str) {
		return str, nil
	}
	// A value with nothing to defer is left there too, so its actions run in document order, with the
	// manifest's datasources and policy decisions.
	if r.notRenderedAlone(str, depth) || (r.runsInPlace(depth) && r.fieldsResolve(str)) {
		return r.leaveInPlace(str, depth)
	}
	// Render either the whole string or its separate actions, never both, so no action runs twice here.
	if actions, tail, ok := r.splitContextActions(str); ok {
		return r.resolveContextActions(actions, tail, depth)
	}
	rendered, err := r.renderContextString(str)
	switch {
	case err == nil:
		return r.deferToComponents(rendered)
	case guard.IsPolicyError(err):
		return "", err
	case contextTemplateUnresolved(err):
		return r.deferToComponents(str)
	default:
		// The pass that executes the value reports the error.
		return r.leaveInPlace(str, depth)
	}
}

// fieldsResolve reports whether every field str references is known to exist in this context.
// The keys of an index call are not field references, so a template that uses one is not known to resolve.
func (r *structuredTemplateRefResolver) fieldsResolve(str string) bool {
	left, right := r.delimiterPair()
	refs, static := atmostmpl.StaticFieldRefs(str, left, right)
	if names, ok := atmostmpl.StaticFunctionNames(str, left, right); !ok || slices.Contains(names, "index") {
		return false
	}
	return static && !slices.ContainsFunc(refs, func(ref atmostmpl.FieldRef) bool {
		_, found := atmostmpl.LookupFieldPath(r.context, ref.Path)
		return !found
	})
}

// notRenderedAlone reports whether str has to be left whole for a later pass. One reason is a syntax
// error, which that pass reports before any action runs. The other is a call that reads or changes
// something outside the stack configuration, or uses the datasources registered so far. Rendering such a
// value on its own would run the call even in a branch the manifest skips, and without the manifest's
// datasources. If the value also needs a field the manifest does not have, the manifest pass reports it.
//
// When the pass that follows does not execute the value, only two kinds of calls are left. Those that
// define or inspect datasources would lose the definition or give a wrong answer. An atmos.Component
// call is deferred with the default delimiters, so with others the component pass would not execute it.
func (r *structuredTemplateRefResolver) notRenderedAlone(str string, depth int) bool {
	left, right := r.delimiterPair()
	names, ok := atmostmpl.StaticFunctionNames(str, left, right)
	if !ok {
		return true
	}
	if r.runsInPlace(depth) {
		return slices.ContainsFunc(names, templatepolicy.IsLiveFunction)
	}
	if slices.ContainsFunc(names, templatepolicy.IsDatasourceRegistryFunction) {
		return true
	}
	calls, _ := atmostmpl.StaticCallNames(str, left, right)
	customDelims := left != delimiters.DefaultLeft || right != delimiters.DefaultRight
	return customDelims && slices.Contains(calls, "atmos.Component")
}

func (r *structuredTemplateRefResolver) delimiterPair() (string, string) {
	left, right := r.delims.Left, r.delims.Right
	if left == "" {
		left = delimiters.DefaultLeft
	}
	if right == "" {
		right = delimiters.DefaultRight
	}
	return left, right
}

// deferToComponents keeps str for the component pass. That pass renders configuration merged from
// several manifests, so a policy rule that matches a source file is applied here, to this manifest.
func (r *structuredTemplateRefResolver) deferToComponents(str string) (string, error) {
	left, right := r.delimiterPair()
	if calls, ok := atmostmpl.StaticCallNames(str, left, right); ok {
		sprig := r.atmosConfig != nil && r.atmosConfig.Templates.Settings.Sprig.Enabled
		if slices.Contains(calls, "env") && !sprig {
			// Without Sprig, env is Gomplate's namespace, here held in a variable. The method it calls is unknown.
			calls = append(calls, "env.Getenv", "env.ExpandEnv")
		}
		if err := templatepolicy.AdmitFunctions(calls, r.filePath); err != nil {
			return "", err
		}
	}
	return r.deferContextString(str), nil
}

// deferContextString neutralizes the left delimiter of a string that is still a template.
func (r *structuredTemplateRefResolver) deferContextString(str string) string {
	if !r.delims.Contains(str) || starlarksource.IsEncoded(str) {
		return str
	}
	if r.placeholder == "" {
		r.placeholder = newDeferredTemplatePlaceholder()
	}
	return r.delims.Protect(str, r.placeholder)
}

// contextAction is one template action and the literal text before it.
type contextAction struct {
	literal string
	action  string
}

// splitContextActions splits a template into its actions and the text after the last one. It reports
// false when the actions cannot be rendered separately: control structures, variables and syntax errors.
func (r *structuredTemplateRefResolver) splitContextActions(str string) ([]contextAction, string, bool) {
	left, right := r.delimiterPair()
	var actions []contextAction
	pos := 0
	for {
		rel := strings.Index(str[pos:], left)
		if rel < 0 {
			return actions, str[pos:], true
		}
		start := pos + rel
		end := findTemplateActionEnd(str, start+len(left), right)
		if end < 0 {
			return nil, "", false
		}
		body := str[start+len(left) : end]
		if isTemplateControlAction(strings.TrimSpace(body)) {
			return nil, "", false
		}
		// Trim markers apply to the literal text only, so apply them now: a marker left on a
		// deferred action would later also trim the output of a rendered neighbor.
		body, trimBefore, trimAfter := cutTrimMarkers(body)
		literal := str[pos:start]
		if trimBefore {
			literal = strings.TrimRight(literal, templateTrimSpace)
		}
		actions = append(actions, contextAction{literal: literal, action: left + body + right})
		pos = end + len(right)
		if trimAfter {
			pos = len(str) - len(strings.TrimLeft(str[pos:], templateTrimSpace))
		}
	}
}

// resolveContextActions renders each action once and defers the ones this context cannot resolve.
// When one fails for another reason, it is left with the rest of the value for the manifest pass, which
// reports that error first because the actions before it are already rendered or deferred.
func (r *structuredTemplateRefResolver) resolveContextActions(actions []contextAction, tail string, depth int) (string, error) {
	var out strings.Builder
	for i, item := range actions {
		out.WriteString(item.literal)
		rendered, err := r.renderContextString(item.action)
		switch {
		case err == nil:
			out.WriteString(rendered)
		case guard.IsPolicyError(err):
			return "", err
		case contextTemplateUnresolved(err):
			out.WriteString(item.action)
		default:
			rest := item.action
			for _, next := range actions[i+1:] {
				rest += next.literal + next.action
			}
			deferred, err := r.deferToComponents(out.String())
			if err != nil {
				return "", err
			}
			return r.leaveInPlace(deferred+rest+tail, depth)
		}
	}
	out.WriteString(tail)
	return r.deferToComponents(out.String())
}

// templateTrimSpace is the whitespace Go template trim markers remove.
const templateTrimSpace = " \t\r\n"

// trimMarkerLen is the length of a trim marker: a dash and the whitespace separating it from the action.
const trimMarkerLen = 2

// cutTrimMarkers removes the trim markers from an action body and reports which sides had one.
func cutTrimMarkers(body string) (string, bool, bool) {
	// A marker is a dash separated from the action by whitespace; `{{-1}}` is a number.
	before := len(body) >= trimMarkerLen && body[0] == '-' && strings.IndexByte(templateTrimSpace, body[1]) >= 0
	if before {
		body = body[trimMarkerLen:]
	}
	n := len(body)
	after := n >= trimMarkerLen && body[n-1] == '-' && strings.IndexByte(templateTrimSpace, body[n-2]) >= 0
	if after {
		body = body[:n-trimMarkerLen]
	}
	return body, before, after
}

func skipQuotedLiteral(str string, start int) int {
	quote := str[start]
	supportsEscape := quote == '"' || quote == '\''
	escaped := false
	for i := start + 1; i < len(str); i++ {
		if supportsEscape && escaped {
			escaped = false
			continue
		}
		if supportsEscape && str[i] == '\\' {
			escaped = true
			continue
		}
		if str[i] == quote {
			return i
		}
	}
	return len(str) - 1
}

func skipTemplateComment(str string, start int) (int, bool) {
	i := start
	if i < len(str) && str[i] == '-' {
		i++
		for i < len(str) && (str[i] == ' ' || str[i] == '\t' || str[i] == '\r' || str[i] == '\n') {
			i++
		}
	}
	if !strings.HasPrefix(str[i:], "/*") {
		return start, false
	}
	end := strings.Index(str[i+2:], "*/")
	if end < 0 {
		return len(str), true
	}
	return i + 2 + end + 2, true
}

func findTemplateActionEnd(str string, start int, right string) int {
	if next, isComment := skipTemplateComment(str, start); isComment {
		if idx := strings.Index(str[next:], right); idx >= 0 {
			return next + idx
		}
		return -1
	}
	for i := start; i < len(str); i++ {
		if strings.HasPrefix(str[i:], right) {
			return i
		}
		if str[i] == '"' || str[i] == '\'' || str[i] == '`' {
			i = skipQuotedLiteral(str, i)
			continue
		}
	}
	return -1
}

func isTemplateControlAction(inner string) bool {
	trimmed := strings.TrimSpace(strings.TrimPrefix(inner, "-"))
	if isTemplateVariableAction(trimmed) {
		return true
	}
	fields := strings.Fields(trimmed)
	if len(fields) == 0 {
		return false
	}
	switch fields[0] {
	case "if", "else", "end", "range", "with", "define", "block", "template":
		return true
	default:
		return false
	}
}

func isTemplateVariableAction(trimmed string) bool {
	if !strings.HasPrefix(trimmed, "$") {
		return false
	}
	// Same identifier characters as the text/template lexer, which accepts Unicode letters.
	afterName := strings.TrimLeftFunc(trimmed[1:], func(c rune) bool {
		return c == '_' || unicode.IsLetter(c) || unicode.IsDigit(c)
	})
	if len(afterName) == len(trimmed)-1 {
		return false
	}
	rest := strings.TrimLeft(afterName, " \t\r\n")
	return strings.HasPrefix(rest, ":=") || strings.HasPrefix(rest, "=")
}

func templateExecDiagnostic(err error) string {
	var execErr template.ExecError
	msg := err.Error()
	if stderrors.As(err, &execErr) && execErr.Err != nil {
		msg = execErr.Err.Error()
	}
	if idx := strings.LastIndex(msg, ">: "); idx >= 0 {
		return msg[idx+len(">: "):]
	}
	return msg
}

func contextTemplateUnresolved(err error) bool {
	if err == nil {
		return false
	}
	diag := templateExecDiagnostic(err)
	return strings.Contains(diag, "map has no entry for key") ||
		strings.Contains(diag, "nil pointer evaluating") ||
		strings.Contains(diag, "can't evaluate field") ||
		strings.Contains(diag, "index of nil pointer")
}

func restoreDeferredTemplateString(value string, delims delimiters.Delimiters, placeholder string) string {
	if placeholder == "" {
		return value
	}
	return delims.Unprotect(value, placeholder)
}

// restoreDeferredTemplateValue returns a restored copy. Maps and slices can come from an import
// context that sibling imports share across goroutines, so they are never written in place.
func restoreDeferredTemplateValue(value any, delims delimiters.Delimiters, placeholder string) any {
	if placeholder == "" {
		return value
	}
	switch typed := value.(type) {
	case string:
		return restoreDeferredTemplateString(typed, delims, placeholder)
	case map[string]any:
		result := make(map[string]any, len(typed))
		for key, item := range typed {
			result[restoreDeferredTemplateString(key, delims, placeholder)] = restoreDeferredTemplateValue(item, delims, placeholder)
		}
		return result
	case []any:
		result := make([]any, len(typed))
		for i, item := range typed {
			result[i] = restoreDeferredTemplateValue(item, delims, placeholder)
		}
		return result
	default:
		return value
	}
}

// canDeferManifestTemplateError reports whether a template error raised while rendering a stack
// manifest at load time can be deferred to the later, per-component template pass (which has the
// full component context) by keeping the raw manifest content.
//
// It cannot when the context was provided from outside (an import `context`), because the rendered
// result is final. It also cannot for an atmos.Component call in a template file (`.tmpl`): that
// file is only ever rendered at load time, so deferring would only hide the clear error behind a
// YAML parse error of the raw template. A regular manifest defers atmos.Component to the component
// sections, where it is evaluated after all manifests are loaded.
func canDeferManifestTemplateError(originalContextProvided bool, filePath string, err error) bool {
	// A policy decision is final: deferring would run the template again without the guard.
	if originalContextProvided || guard.IsPolicyError(err) {
		return false
	}
	return !stderrors.Is(err, errUtils.ErrComponentFuncDuringManifestLoad) || !u.IsTemplateFile(filePath)
}

// extractAndAddLocalsToContext extracts locals from YAML and adds them to the template context.
// Returns the updated context and any error encountered during locals extraction.
// Note: The "locals" key in context is reserved for file-scoped locals and will override
// any user-provided "locals" key in the import context.
// Settings, vars, and env sections are also added to the context so templates can reference them.
// For template files (.tmpl), YAML parse errors are logged and the function continues
// without locals, since template files may contain Go template syntax that isn't valid YAML
// until after template processing.
func extractAndAddLocalsToContext(
	atmosConfig *schema.AtmosConfiguration,
	yamlContent string,
	filePath string,
	relativeFilePath string,
	context map[string]any,
) (map[string]any, error) {
	defer perf.Track(atmosConfig, "exec.extractAndAddLocalsToContext")()

	// Clone the input context so concurrent goroutines processing sibling imports
	// (in processYAMLConfigFileWithContextInternal, which fans out to one goroutine
	// per import while sharing mergedContext) cannot race on the file-scoped
	// delete + assign below. Without the clone, the parent context was mutated
	// directly, producing a data race surfaced by `go test -race` on
	// TestHierarchicalImports_*. Cloning is a shallow copy: the values are shared
	// references but the map header is per-goroutine, which is the only mutation
	// surface inside this function.
	clonedContext := make(map[string]any, len(context))
	for k, v := range context {
		if k == cfg.LocalsSectionName {
			// Enforce file-scoped locals: drop inherited locals during the
			// clone. This replaces the previous in-place delete on the shared
			// parent context.
			continue
		}
		clonedContext[k] = v
	}
	context = clonedContext

	extractResult, localsErr := extractLocalsFromRawYAML(atmosConfig, yamlContent, filePath)
	if localsErr != nil {
		// For template files (.tmpl), YAML parse errors are expected since the raw content
		// may contain Go template syntax that isn't valid YAML until after processing.
		// Log the error and continue without locals - template processing will happen next.
		if strings.HasSuffix(filePath, u.TemplateExtension) {
			log.Trace("Skipping locals extraction for template file with invalid YAML", "file", relativeFilePath, "error", localsErr)
			return context, nil
		}
		// Circular dependencies in locals are a stack misconfiguration error.
		// Return a helpful error with hints on how to fix it.
		if stderrors.Is(localsErr, errUtils.ErrLocalsCircularDep) {
			return context, errUtils.Build(errUtils.ErrLocalsCircularDep).
				WithCause(localsErr).
				WithContext("file", relativeFilePath).
				WithHintf("Fix the circular dependency in '%s'", relativeFilePath).
				WithHint("Ensure locals don't reference each other in a cycle").
				WithHintf("Use 'atmos describe locals --stack %s' to inspect locals", relativeFilePath).
				WithExitCode(1).
				Err()
		}
		return context, localsErr
	}

	// Only modify context if a locals section exists in the file.
	// This preserves the original behavior where files without locals don't trigger
	// template processing (see the len(context) > 0 check in ProcessBaseStackConfig).
	// We check hasLocals instead of len(locals) to support empty locals: {} sections,
	// which should still enable template context.
	if !extractResult.hasLocals {
		return manager.AddTemplateContext(atmosConfig, yamlContent, context, extractResult.versionTrack)
	}

	// context is never nil here: the clone above always allocates a fresh map
	// (make returns a non-nil empty map when len(input)==0). The historical
	// `if context == nil { context = make(...) }` initializer is now dead.

	// Add resolved locals to the template context first.
	// This allows settings/vars/env templates to reference locals.
	context[cfg.LocalsSectionName] = extractResult.locals
	var versionContextErr error
	context, versionContextErr = manager.AddTemplateContext(atmosConfig, yamlContent, context, extractResult.versionTrack)
	if versionContextErr != nil {
		return context, versionContextErr
	}
	log.Trace("Extracted and resolved locals", "file", relativeFilePath, "count", len(extractResult.locals))

	// Process templates in settings, vars, env sections using the resolved locals.
	// This enables bidirectional references between locals and settings:
	//   locals:
	//     stage: dev
	//   settings:
	//     context:
	//       stage_from_local: '{{ .locals.stage }}'  # Now resolves to "dev"
	//   vars:
	//     setting_value: '{{ .settings.context.stage_from_local }}'  # Now resolves to "dev"
	//
	// Note: We need to process these sections AFTER locals are resolved so they can reference .locals,
	// but BEFORE adding them to the context so vars can reference the resolved settings values.
	// Seed section context with any external import context so that settings/vars/env
	// templates referencing import-provided values can resolve during section processing.
	// Locals are always overridden to ensure file-scoped locality.
	localsOnlyContext := map[string]any{}
	for k, v := range context {
		localsOnlyContext[k] = v
	}
	localsOnlyContext[cfg.LocalsSectionName] = extractResult.locals

	// Process templates in settings if it contains template expressions.
	if extractResult.settings != nil {
		processedSettings, err := processTemplatesInSection(atmosConfig, extractResult.settings, localsOnlyContext, filePath)
		if err != nil {
			log.Debug("Failed to process templates in settings section", "file", relativeFilePath, "error", err)
			// Fall back to raw settings on error.
			context[cfg.SettingsSectionName] = extractResult.settings
		} else {
			context[cfg.SettingsSectionName] = processedSettings
		}
	}
	if extractResult.vars != nil {
		// For vars, we need locals, external context, and processed settings available.
		varsContext := map[string]any{}
		for k, v := range localsOnlyContext {
			varsContext[k] = v
		}
		if processedSettings, ok := context[cfg.SettingsSectionName].(map[string]any); ok {
			varsContext[cfg.SettingsSectionName] = processedSettings
		}
		processedVars, err := processTemplatesInSection(atmosConfig, extractResult.vars, varsContext, filePath)
		if err != nil {
			log.Debug("Failed to process templates in vars section", "file", relativeFilePath, "error", err)
			// Fall back to raw vars on error.
			context[cfg.VarsSectionName] = extractResult.vars
		} else {
			context[cfg.VarsSectionName] = processedVars
		}
	}
	if extractResult.env != nil {
		// For env, we need locals, external context, processed settings, and processed vars.
		envContext := map[string]any{}
		for k, v := range localsOnlyContext {
			envContext[k] = v
		}
		if processedSettings, ok := context[cfg.SettingsSectionName].(map[string]any); ok {
			envContext[cfg.SettingsSectionName] = processedSettings
		}
		if processedVars, ok := context[cfg.VarsSectionName].(map[string]any); ok {
			envContext[cfg.VarsSectionName] = processedVars
		}
		processedEnv, err := processTemplatesInSection(atmosConfig, extractResult.env, envContext, filePath)
		if err != nil {
			log.Debug("Failed to process templates in env section", "file", relativeFilePath, "error", err)
			// Fall back to raw env on error.
			context[cfg.EnvSectionName] = extractResult.env
		} else {
			context[cfg.EnvSectionName] = processedEnv
		}
	}

	return context, nil
}

// stackProcessResult holds the result of processing a single stack in parallel.
type stackProcessResult struct {
	index            int
	stackFileName    string
	yamlConfig       string
	finalConfig      map[string]any
	stackConfig      map[string]any
	importsConfig    map[string]map[string]any
	uniqueImports    []string
	mergeContext     *m.MergeContext
	deferredContexts StackComponentDeferredContexts
	err              error
}

// StackDocument pairs a rendered manifest with its key in the processed stack map.
type StackDocument struct {
	Name string
	YAML string
}

// ProcessYAMLConfigFiles takes a list of paths to stack manifests, processes and deep-merges all imports, and returns a list of stack configs.
func ProcessYAMLConfigFiles(
	atmosConfig *schema.AtmosConfiguration,
	stacksBasePath string,
	terraformComponentsBasePath string,
	helmfileComponentsBasePath string,
	packerComponentsBasePath string,
	ansibleComponentsBasePath string,
	filePaths []string,
	processStackDeps bool,
	processComponentDeps bool,
	ignoreMissingFiles bool,
) (
	[]StackDocument,
	map[string]any,
	map[string]map[string]any,
	AllStacksDeferredContexts,
	error,
) {
	defer perf.Track(atmosConfig, "exec.ProcessYAMLConfigFiles")()

	return processYAMLConfigFilesWithOptions(atmosConfig, stacksBasePath, terraformComponentsBasePath,
		helmfileComponentsBasePath, packerComponentsBasePath, ansibleComponentsBasePath, filePaths,
		processStackDeps, processComponentDeps, ignoreMissingFiles, nil)
}

// processYAMLConfigFilesWithOptions shares the ordinary merge pipeline while propagating loader restrictions to every import.
//
//nolint:revive,gocognit,cyclop,funlen // Shared existing concurrent merge pipeline preserves its arguments, return shape, and processing order.
func processYAMLConfigFilesWithOptions(
	atmosConfig *schema.AtmosConfiguration,
	stacksBasePath, terraformComponentsBasePath, helmfileComponentsBasePath, packerComponentsBasePath, ansibleComponentsBasePath string,
	filePaths []string,
	processStackDeps, processComponentDeps, ignoreMissingFiles bool,
	loadOptions *StackLoadOptions,
) ([]StackDocument, map[string]any, map[string]map[string]any, AllStacksDeferredContexts, error) {
	defer perf.Track(atmosConfig, "exec.processYAMLConfigFilesWithOptions")()

	inputs, err := expandManifestInputs(filePaths, atmosConfig != nil && atmosConfig.TrackProvenance, ignoreMissingFiles, loadOptions)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	inputs, err = addScriptStackInputs(inputs, stacksBasePath, atmosConfig, loadOptions)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	if loadOptions != nil && loadOptions.selectedStack != "" {
		inputs = slices.DeleteFunc(inputs, func(input stackManifestInput) bool {
			if input.document == nil || input.document.Name == "" {
				return false
			}
			name, err := cfg.StaticStackManifestName(atmosConfig, input.path, input.document.Name)
			relative := u.TrimBasePathFromPath(stacksBasePath+"/", input.path)
			physical := trimStackSuffix(relative, manifest.HCLExtension, manifest.StarExtension)
			return err == nil && input.key(stacksBasePath) != loadOptions.selectedStack && name != loadOptions.selectedStack && relative != loadOptions.selectedStack && physical != loadOptions.selectedStack
		})
	}
	keys, err := manifestKeys(inputs, stacksBasePath)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	count := len(inputs)
	listResult := make([]StackDocument, count)
	mapResult := make(map[string]any, count)
	rawStackConfigs := make(map[string]map[string]any, count)
	deferredContextsResult := make(AllStacksDeferredContexts, count)

	// Create channel for results - no locks needed with channels.
	results := make(chan stackProcessResult, count)
	var wg sync.WaitGroup
	wg.Add(count)
	// Workers must finish before callers can change shared state, including on error.
	// The results buffer holds every worker's result even if collection stops early.
	defer wg.Wait()

	for i, input := range inputs {
		go func(i int, input stackManifestInput) {
			p := input.path
			loadOptions := input.options(loadOptions)
			defer wg.Done()

			stackBasePath := stacksBasePath
			if len(stackBasePath) < 1 {
				stackBasePath = filepath.Dir(p)
			}

			stackFileName := keys[i]

			// Each goroutine gets its own merge context to avoid data races.
			// For single-file operations (like describe component), use the
			// SetLastMergeContext/GetLastMergeContext mechanism instead.
			mergeContext := m.NewMergeContext()
			if atmosConfig != nil && atmosConfig.TrackProvenance {
				mergeContext.EnableProvenance()
			}

			processingResult, mergeContext, err := processYAMLConfigFileWithContextInternal(
				atmosConfig,
				stackBasePath,
				p,
				stackBasePath,
				schema.StackImportNestedImportsLocal,
				map[string]map[string]any{},
				nil,
				nil,
				stackimports.MetadataScope{Config: atmosConfig},
				ignoreMissingFiles,
				loadOptions != nil && loadOptions.SkipTemplates,
				atmosConfig != nil && atmosConfig.Templates.Settings.IgnoreMissingTemplateValues,
				false,
				map[string]any{},
				map[string]any{},
				map[string]any{},
				map[string]any{},
				"",
				mergeContext,
				loadOptions,
			)
			if err != nil {
				results <- stackProcessResult{index: i, err: err}
				return
			}

			if mergeContext != nil {
				if len(mergeContext.ImportChain) > 0 {
					log.Trace("After processing file, merge context has import chain", "file", stackFileName, "import_chain_length", len(mergeContext.ImportChain), "import_chain", mergeContext.ImportChain)
				} else {
					log.Trace("After processing file, merge context has empty import chain", "file", stackFileName)
				}
			}

			var imports []string
			for k := range processingResult.ImportsConfig {
				imports = append(imports, k)
			}

			uniqueImports := u.UniqueStrings(imports)
			sort.Strings(uniqueImports)

			componentStackMap := map[string]map[string][]string{}

			finalConfig, deferredContexts, err := ProcessStackConfig(
				atmosConfig,
				stackBasePath,
				terraformComponentsBasePath,
				helmfileComponentsBasePath,
				packerComponentsBasePath,
				ansibleComponentsBasePath,
				p,
				processingResult.DeepMergedConfig,
				processStackDeps,
				processComponentDeps,
				"",
				componentStackMap,
				processingResult.ImportsConfig,
				true,
			)
			if err != nil {
				results <- stackProcessResult{index: i, err: err}
				return
			}

			var namingInputs []staticTemplateVars
			if loadOptions != nil && loadOptions.StaticOnly {
				namingInputs = finishStaticVariableLayers(atmosConfig, finalConfig, true)
				// Retain merged globals so an empty stack can still resolve its logical name.
				for _, section := range []string{cfg.VarsSectionName, cfg.SettingsSectionName, cfg.EnvSectionName} {
					finalConfig[section] = processingResult.DeepMergedConfig[section]
				}
			}
			finalConfig["imports"] = uniqueImports

			yamlConfig, err := u.ConvertToYAML(finalConfig)
			if err != nil {
				results <- stackProcessResult{index: i, err: err}
				return
			}

			// Only the in-memory static name resolver needs to know a vars map
			// is incomplete. The serialized document above contains public vars.
			for _, input := range namingInputs {
				input.component[cfg.VarsSectionName] = input.vars
			}

			// Send result via channel (lock-free).
			results <- stackProcessResult{
				index:            i,
				stackFileName:    stackFileName,
				yamlConfig:       yamlConfig,
				finalConfig:      finalConfig,
				stackConfig:      processingResult.StackConfig,
				importsConfig:    processingResult.ImportsConfig,
				uniqueImports:    uniqueImports,
				mergeContext:     mergeContext,
				deferredContexts: deferredContexts,
				err:              nil,
			}
		}(i, input)
	}

	// Close results channel when all goroutines complete.
	go func() {
		wg.Wait()
		close(results)
	}()

	// Collect all results from channel (no lock contention).
	for result := range results {
		if result.err != nil {
			return nil, nil, nil, nil, result.err
		}

		if atmosConfig != nil && len(atmosConfig.ScriptStacks) > 0 && !inputs[result.index].computed {
			name, _ := result.finalConfig[cfg.NameSectionName].(string)
			name, _ = literalsource.Decode(name)
			if _, shadowed := atmosConfig.ScriptStacks[name]; shadowed {
				continue
			}
		}

		// Store merge context for this stack file if provenance tracking is enabled.
		if atmosConfig != nil && atmosConfig.TrackProvenance && result.mergeContext != nil && result.mergeContext.IsProvenanceEnabled() {
			SetMergeContextForStack(result.stackFileName, result.mergeContext)
			// Also set as last merge context for backward compatibility (note: may be overwritten by other results)
			SetLastMergeContext(result.mergeContext)
		}

		listResult[result.index] = StackDocument{Name: result.stackFileName, YAML: result.yamlConfig}
		mapResult[result.stackFileName] = result.finalConfig
		rawStackConfigs[result.stackFileName] = map[string]any{
			"stack":        result.stackConfig,
			"imports":      result.importsConfig,
			"import_files": result.uniqueImports,
		}
		deferredContextsResult[result.stackFileName] = result.deferredContexts
	}

	if atmosConfig != nil && len(atmosConfig.ScriptStacks) != 0 {
		listResult = slices.DeleteFunc(listResult, func(doc StackDocument) bool { return doc.YAML == "" })
	}
	return listResult, mapResult, rawStackConfigs, deferredContextsResult, nil
}

// ProcessYAMLConfigFile takes a path to a YAML stack manifest,
// recursively processes and deep-merges all the imports,
// and returns the final stack config.
func ProcessYAMLConfigFile(
	atmosConfig *schema.AtmosConfiguration,
	basePath string,
	filePath string,
	importsConfig map[string]map[string]any,
	context map[string]any,
	ignoreMissingFiles bool,
	skipTemplatesProcessingInImports bool,
	ignoreMissingTemplateValues bool,
	skipIfMissing bool,
	parentTerraformOverridesInline map[string]any,
	parentTerraformOverridesImports map[string]any,
	parentHelmfileOverridesInline map[string]any,
	parentHelmfileOverridesImports map[string]any,
	atmosManifestJsonSchemaFilePath string,
) (*schema.StackManifestProcessingResult, error) {
	defer perf.Track(atmosConfig, "exec.ProcessYAMLConfigFile")()

	// Create merge context for single-file operations
	var mergeContext *m.MergeContext
	if atmosConfig != nil && atmosConfig.TrackProvenance {
		mergeContext = m.NewMergeContext()
		mergeContext.EnableProvenance()
	}

	// Call the context-aware version
	result, mergeContext, err := ProcessYAMLConfigFileWithContext(
		atmosConfig,
		basePath,
		filePath,
		importsConfig,
		context,
		ignoreMissingFiles,
		skipTemplatesProcessingInImports,
		ignoreMissingTemplateValues,
		skipIfMissing,
		parentTerraformOverridesInline,
		parentTerraformOverridesImports,
		parentHelmfileOverridesInline,
		parentHelmfileOverridesImports,
		atmosManifestJsonSchemaFilePath,
		mergeContext,
	)

	// Store merge context if provenance tracking is enabled (for single-file operations like describe component)
	if atmosConfig != nil && atmosConfig.TrackProvenance && mergeContext != nil && mergeContext.IsProvenanceEnabled() {
		SetLastMergeContext(mergeContext)
	}

	return result, err
}

// StackSourceReader reads the content of a stack manifest.
type StackSourceReader interface {
	ReadFile(path string) ([]byte, error)
}

// StackLoadOptions tunes how ProcessYAMLConfigFileWithOptions loads a manifest and its imports.
// The zero value matches ProcessYAMLConfigFile with empty parent context.
type StackLoadOptions struct {
	// Context cancels declaration evaluation, including loaded libraries.
	Context       context.Context
	selectedStack string
	input         stackManifestInput
	// Reader supplies the content of the manifest and of every manifest it imports, in place of the
	// cached read from disk. Import resolution, such as glob expansion, still looks at the file system.
	Reader StackSourceReader
	// IgnoreMissingFiles treats a manifest that cannot be read as empty.
	IgnoreMissingFiles bool
	// SkipTemplates keeps Go templates unevaluated in the manifest and in everything it imports,
	// whatever each import declares.
	SkipTemplates bool
	// StaticOnly rejects remote imports rather than downloading or authenticating to resolve them.
	StaticOnly bool
}

// ProcessYAMLConfigFileWithOptions is ProcessYAMLConfigFile for callers that only need to choose where
// manifests are read from and whether templates are evaluated. It recursively processes and deep-merges
// all the imports of the manifest and returns the final stack config.
func ProcessYAMLConfigFileWithOptions(
	atmosConfig *schema.AtmosConfiguration,
	basePath string,
	filePath string,
	options StackLoadOptions,
) (*schema.StackManifestProcessingResult, error) {
	defer perf.Track(atmosConfig, "exec.ProcessYAMLConfigFileWithOptions")()

	return processManifestWithOptions(atmosConfig, basePath, filePath, &options, "")
}

func processManifestWithOptions(atmosConfig *schema.AtmosConfiguration, basePath, filePath string, options *StackLoadOptions, schemaPath string) (*schema.StackManifestProcessingResult, error) {
	result, _, err := processYAMLConfigFileWithContextInternal(
		atmosConfig,
		basePath,
		filePath,
		basePath,
		schema.StackImportNestedImportsLocal,
		map[string]map[string]any{},
		nil,
		nil,
		stackimports.MetadataScope{Config: atmosConfig},
		options.IgnoreMissingFiles,
		options.SkipTemplates,
		atmosConfig != nil && atmosConfig.Templates.Settings.IgnoreMissingTemplateValues,
		false,
		map[string]any{},
		map[string]any{},
		map[string]any{},
		map[string]any{},
		schemaPath,
		nil,
		options,
	)
	if err == nil && options.StaticOnly && atmosConfig.DeferStackIncludes {
		finishStaticVariableLayers(atmosConfig, result.DeepMergedConfig, false)
		finishStaticVariableLayers(atmosConfig, result.YAMLConfig, false)
	}
	return result, err
}

// ProcessYAMLConfigFileWithContext takes a path to a YAML stack manifest,
// recursively processes and deep-merges all the imports with context tracking,
// and returns the final stack config.
func ProcessYAMLConfigFileWithContext(
	atmosConfig *schema.AtmosConfiguration,
	basePath string,
	filePath string,
	importsConfig map[string]map[string]any,
	context map[string]any,
	ignoreMissingFiles bool,
	skipTemplatesProcessingInImports bool,
	ignoreMissingTemplateValues bool,
	skipIfMissing bool,
	parentTerraformOverridesInline map[string]any,
	parentTerraformOverridesImports map[string]any,
	parentHelmfileOverridesInline map[string]any,
	parentHelmfileOverridesImports map[string]any,
	atmosManifestJsonSchemaFilePath string,
	mergeContext *m.MergeContext,
) (*schema.StackManifestProcessingResult, *m.MergeContext, error) {
	defer perf.Track(atmosConfig, "exec.ProcessYAMLConfigFileWithContext")()

	return processYAMLConfigFileWithContextInternal(
		atmosConfig,
		basePath,
		filePath,
		basePath,
		schema.StackImportNestedImportsLocal,
		importsConfig,
		context,
		// Top-level call: no accumulated import-path context yet. It is built up
		// from earlier imports as the manifest's import list is processed.
		nil,
		stackimports.MetadataScope{Config: atmosConfig},
		ignoreMissingFiles,
		skipTemplatesProcessingInImports,
		ignoreMissingTemplateValues,
		skipIfMissing,
		parentTerraformOverridesInline,
		parentTerraformOverridesImports,
		parentHelmfileOverridesInline,
		parentHelmfileOverridesImports,
		atmosManifestJsonSchemaFilePath,
		mergeContext,
		nil,
	)
}

// importFileResult holds the result of processing a single import file in parallel.
type importFileResult struct {
	unitFragments                []map[string]any
	yamlOnlyConfig               map[string]any
	importedUnitSources          map[string]string
	importMetadata               schema.StackImportMetadata
	index                        int
	importFile                   string
	yamlConfig                   map[string]any
	yamlConfigRaw                map[string]any
	terraformOverridesInline     map[string]any
	terraformOverridesImports    map[string]any
	helmfileOverridesInline      map[string]any
	helmfileOverridesImports     map[string]any
	importRelativePathWithoutExt string
	mergeContext                 *m.MergeContext
	err                          error
}

// jsonPointerToPositionKey converts a JSON Pointer (RFC 6901, e.g.
// "/components/terraform/0/vars") as returned by
// jsonschema.BasicError.InstanceLocation into the dot/bracket path format
// u.PositionMap keys use (built via u.AppendJSONPathKey/AppendJSONPathIndex),
// so a position lookup by path succeeds.
func jsonPointerToPositionKey(pointer string) string {
	if pointer == "" {
		return ""
	}
	segments := strings.Split(strings.TrimPrefix(pointer, "/"), "/")
	path := ""
	for _, seg := range segments {
		seg = strings.ReplaceAll(seg, "~1", "/")
		seg = strings.ReplaceAll(seg, "~0", "~")
		if idx, err := strconv.Atoi(seg); err == nil {
			path = u.AppendJSONPathIndex(path, idx)
			continue
		}
		path = u.AppendJSONPathKey(path, seg)
	}
	return path
}

// isSchemaBranchWrapperMessage reports whether a jsonschema.BasicError.Error
// is a structural "one of these sub-schemas should have matched" wrapper
// (from oneOf/anyOf/$ref indirection) rather than an actionable leaf
// violation: oneOf/anyOf constructs report every failed candidate branch, so
// a single mistake (e.g. a wrong type) can otherwise produce many redundant
// lines at the same location; dropping wrapper messages keeps only the
// specific ones (e.g. "expected object, but got string").
func isSchemaBranchWrapperMessage(msg string) bool {
	return strings.HasPrefix(msg, "doesn't validate with") ||
		msg == "oneOf failed" ||
		msg == "anyOf failed"
}

// formatManifestSchemaValidationErrors renders a jsonschema.ValidationError as
// a Markdown list of GCC-style diagnostic lines ("file:line:col: error:
// path: message" per item), matching the convention `atmos validate
// editorconfig --format=gcc` already uses, instead of a raw BasicOutput JSON
// dump. BasicOutput's first entry is always a generic "doesn't validate with
// <schema>" wrapper around the whole document (empty KeywordLocation);
// wrapper entries throughout (including nested oneOf/anyOf branch failures
// and message-less nodes that only group several failed keywords) are dropped
// in favor of the specific leaf violations.
//
// Markdown list syntax (not plain lines) is deliberate: the CLI's error box
// renders this as CommonMark, which treats a lone "\n" between plain
// paragraph text as a soft break (collapsed to a space) rather than a line
// break -- only list items reliably keep one diagnostic per rendered line.
// The leading "\n" pushes every item, including the first, onto its own
// line rather than running into the box's own "Error:" label inline.
func formatManifestSchemaValidationErrors(relativeFilePath string, e *jsonschema.ValidationError, positions u.PositionMap) string {
	items := collectManifestSchemaErrorItems(e, positions)
	if len(items) == 0 {
		return fmt.Sprintf("\n- %s: error: %s", relativeFilePath, e.Error())
	}
	rendered := renderManifestSchemaErrorItems(relativeFilePath, items)
	return "\n" + strings.Join(rendered, "\n")
}

// manifestSchemaTypeAlternatives coalesces the distinct expected types that
// failed a shared oneOf/anyOf branch for the same instance location and
// actual value, so they render as one "expected X or Y, but got Z" finding
// instead of one line per failed branch.
type manifestSchemaTypeAlternatives struct {
	path        string
	position    u.Position
	got         string
	expected    []string
	expectedSet map[string]struct{}
}

// manifestSchemaErrorItem is one candidate finding collected from a
// jsonschema.ValidationError's BasicOutput -- either a concrete leaf message,
// or a coalesced type-alternatives entry.
type manifestSchemaErrorItem struct {
	path     string
	position u.Position
	message  string
	types    *manifestSchemaTypeAlternatives
	// includeRef marks a failed `^!include` pattern branch: the value is not a file reference.
	// It is merged into a type mismatch at the same path (see renderManifestSchemaErrorItems).
	includeRef bool
}

// collectManifestSchemaErrorItems walks a jsonschema.ValidationError's
// BasicOutput and builds one item per actionable leaf finding, coalescing
// oneOf/anyOf type-mismatch branches for the same instance location and
// actual value into a single manifestSchemaTypeAlternatives entry.
func collectManifestSchemaErrorItems(e *jsonschema.ValidationError, positions u.PositionMap) []manifestSchemaErrorItem {
	items := make([]manifestSchemaErrorItem, 0)
	alternatives := make(map[string]*manifestSchemaTypeAlternatives)
	for _, basicErr := range e.BasicOutput().Errors {
		if basicErr.KeywordLocation == "" || isSchemaBranchWrapperMessage(basicErr.Error) {
			continue
		}
		// A schema node with several failing keywords is reported as a wrapper
		// with an empty message; its causes carry the real findings, so printing
		// it would only produce a bullet with a location and no explanation.
		if strings.TrimSpace(basicErr.Error) == "" {
			continue
		}
		path := jsonPointerToPositionKey(basicErr.InstanceLocation)
		if path == "" {
			path = "(root)"
		}
		pos := u.GetYAMLPosition(positions, jsonPointerToPositionKey(basicErr.InstanceLocation))
		if expected, got, ok := schemaTypeAlternative(basicErr.Error); ok {
			key := path + "\x00" + got
			alternative := alternatives[key]
			if alternative == nil {
				alternative = &manifestSchemaTypeAlternatives{
					path: path, position: pos, got: got,
					expectedSet: make(map[string]struct{}),
				}
				alternatives[key] = alternative
				items = append(items, manifestSchemaErrorItem{types: alternative})
			}
			if _, seen := alternative.expectedSet[expected]; !seen {
				alternative.expectedSet[expected] = struct{}{}
				alternative.expected = append(alternative.expected, expected)
			}
			continue
		}
		items = append(items, manifestSchemaErrorItem{
			path: path, position: pos, message: manifestSchemaErrorMessage(basicErr.Error),
			includeRef: isManifestSchemaIncludePattern(basicErr.Error),
		})
	}
	return items
}

// manifestSchemaItemHasDescendant reports whether some other item's path is a
// nested child of path (a JSON object/array descendant), which makes path's
// own type-mismatch finding a redundant cascade rather than the actionable
// error.
func manifestSchemaItemHasDescendant(items []manifestSchemaErrorItem, current int, path string) bool {
	for index, candidate := range items {
		if index == current {
			continue
		}
		candidatePath := candidate.path
		if candidate.types != nil {
			candidatePath = candidate.types.path
		}
		if strings.HasPrefix(candidatePath, path+".") || strings.HasPrefix(candidatePath, path+"[") {
			return true
		}
	}
	return false
}

// manifestSchemaItemHasSpecificFinding reports whether some other item names
// exactly path with a specific (non-type-alternative) finding, which makes
// path's own type-mismatch finding a redundant cascade.
func manifestSchemaItemHasSpecificFinding(items []manifestSchemaErrorItem, current int, path string) bool {
	for index, candidate := range items {
		if index != current && candidate.types == nil && !candidate.includeRef && candidate.path == path {
			return true
		}
	}
	return false
}

// renderManifestSchemaErrorItems renders each collected item as a GCC-style
// diagnostic line, dropping type-mismatch items that are cascades of a more
// specific sibling finding.
func renderManifestSchemaErrorItems(relativeFilePath string, items []manifestSchemaErrorItem) []string {
	rendered := make([]string, 0, len(items))
	// Distinct failing branches of an outer oneOf/anyOf (e.g. the manifest's
	// top-level "workflows vs. everything else" split) can each independently
	// surface the very same leaf violation; dedupe by the exact rendered line
	// so a single mistake still reads as a single finding.
	seen := make(map[string]struct{}, len(items))
	for index, item := range items {
		var line string
		if item.types != nil {
			// A type mismatch from a sibling oneOf branch is only a cascade when
			// another branch explains the same value (for example, a string that
			// misses the !include pattern) or identifies a more-specific child
			// finding. Keep the type diagnostic when every branch failed only on
			// type, since then it is the actionable error.
			if manifestSchemaItemHasSpecificFinding(items, index, item.types.path) || manifestSchemaItemHasDescendant(items, index, item.types.path) {
				continue
			}
			message := fmt.Sprintf("expected %s, but got %s", strings.Join(item.types.expected, " or "), item.types.got)
			// The value also failed the file-reference (`!include`) branch: name the expected
			// type first, since a misspelled value is far more common than a missing tag.
			if note := manifestSchemaIncludeNote(items, item.types.path); note != "" {
				message += "; " + note
			}
			line = fmt.Sprintf("- %s:%d:%d: error: %s: %s", relativeFilePath, item.types.position.Line, item.types.position.Column, item.types.path, message)
		} else {
			if item.includeRef && manifestSchemaTypeRenderedAt(items, item.path) {
				continue
			}
			line = fmt.Sprintf("- %s:%d:%d: error: %s: %s", relativeFilePath, item.position.Line, item.position.Column, item.path, item.message)
		}
		if _, ok := seen[line]; ok {
			continue
		}
		seen[line] = struct{}{}
		rendered = append(rendered, line)
	}
	return rendered
}

// manifestSchemaErrorMessage replaces implementation-detail regex failures
// with guidance that matches the stack manifest's YAML syntax.
func manifestSchemaErrorMessage(message string) string {
	switch message {
	case "does not match pattern '^!include'":
		return "file references must use the !include YAML tag"
	case "does not match pattern '^!(include|unset)'":
		return "file references must use the !include YAML tag, or !unset to remove the section"
	}
	return message
}

// schemaTypeAlternative identifies equivalent oneOf type branches. A value
// such as an array can fail both `type: object` and `type: string`; rendering
// each branch separately adds noise without adding an actionable finding.
func schemaTypeAlternative(message string) (expected string, got string, ok bool) {
	const (
		prefix = "expected "
		marker = ", but got "
	)
	if !strings.HasPrefix(message, prefix) {
		return "", "", false
	}
	parts := strings.SplitN(strings.TrimPrefix(message, prefix), marker, 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", false
	}
	return parts[0], parts[1], true
}

// processYAMLConfigFileWithContextInternal is the internal recursive implementation.
//
//nolint:gocognit,revive,cyclop,funlen,nestif
func processYAMLConfigFileWithContextInternal(
	atmosConfig *schema.AtmosConfiguration,
	basePath string,
	filePath string,
	localBasePath string,
	inheritedNestedImports string,
	importsConfig map[string]map[string]any,
	context map[string]any,
	importPathContext map[string]any,
	metadataScope stackimports.MetadataScope,
	ignoreMissingFiles bool,
	skipTemplatesProcessingInImports bool,
	ignoreMissingTemplateValues bool,
	skipIfMissing bool,
	parentTerraformOverridesInline map[string]any,
	parentTerraformOverridesImports map[string]any,
	parentHelmfileOverridesInline map[string]any,
	parentHelmfileOverridesImports map[string]any,
	atmosManifestJsonSchemaFilePath string,
	mergeContext *m.MergeContext,
	loadOptions *StackLoadOptions,
) (*schema.StackManifestProcessingResult, *m.MergeContext, error) {
	// Keep literal preservation local to stack loading; generic/config/workflow decoders
	// retain their existing plain-string contract. Includes inherit this copy.
	stackConfig := *atmosConfig
	stackConfig.PreserveStackLiterals = true
	atmosConfig = &stackConfig
	var stackConfigs []map[string]any
	// Units imported from a configuration provider are the base layer of the manifest: any YAML
	// component of the same name, wherever it is imported, merges over the unit's own data.
	var unitFragments []map[string]any
	importedUnitSources := map[string]string{}
	inheritedNestedImports = normalizeNestedImports(inheritedNestedImports)
	if localBasePath == "" {
		localBasePath = basePath
	}
	relativeFilePath := u.TrimBasePathFromPath(basePath+"/", filePath)

	log.Trace("Processing YAML config file", "file", relativeFilePath)

	// Initialize or update merge context with current file.
	if mergeContext == nil {
		mergeContext = m.NewMergeContext()
		// Enable provenance if configured.
		if atmosConfig != nil && atmosConfig.TrackProvenance {
			mergeContext.EnableProvenance()
		}
	}
	mergeContext = mergeContext.WithFile(relativeFilePath)
	log.Trace("Merge context updated with file", "file", relativeFilePath, "import_chain_length", len(mergeContext.ImportChain), "track_provenance", atmosConfig != nil && atmosConfig.TrackProvenance)

	globalTerraformSection := map[string]any{}
	globalHelmfileSection := map[string]any{}
	globalOverrides := map[string]any{}
	terraformOverrides := map[string]any{}
	helmfileOverrides := map[string]any{}
	finalTerraformOverrides := map[string]any{}
	finalHelmfileOverrides := map[string]any{}

	// Use uncached file reads when provenance tracking is enabled to ensure YAML position tracking works correctly.
	stackYamlConfig, hclPositions, err := manifestSource(filePath, atmosConfig.TrackProvenance, loadOptions)
	// If the file does not exist (`err != nil`), and `ignoreMissingFiles = true`, don't return the error.
	//
	// `ignoreMissingFiles = true` is used when executing `atmos describe affected` command.
	// If we add a new stack manifest with some component configurations to the current branch, then the new file will not be present in
	// the remote branch (with which the current branch is compared), and Atmos would throw an error.
	//
	// `skipIfMissing` is used in Atmos imports (https://atmos.tools/core-concepts/stacks/imports).
	// Set it to `true` to ignore the imported manifest if it does not exist, and don't throw an error.
	// This is useful when generating Atmos manifests using other tools, but the imported files are not present yet at the generation time.
	if err != nil {
		if !guard.IsPolicyError(err) && !errors.Is(err, errUtils.ErrInvalidStackManifest) && (ignoreMissingFiles || skipIfMissing) {
			return emptyStackManifestProcessingResult(), nil, nil
		} else {
			return nil, nil, err
		}
	}
	if stackYamlConfig == "" {
		return emptyStackManifestProcessingResult(), nil, nil
	}

	// Track whether context was originally provided from outside (e.g., via import context).
	// This is important because we should only process templates during import when:
	// 1. The file has a .tmpl extension, OR
	// 2. Context was explicitly passed from outside (not just extracted from the file itself).
	// Without this check, files with locals/settings/vars/env sections would have their templates
	// processed prematurely, before component-specific context (like atmos_component) is available.
	originalContextProvided := len(context) > 0

	// Extract and resolve file-scoped locals before template processing.
	// Locals can reference other locals using {{ .locals.X }} syntax.
	// The resolved locals are added to the template context so they're available during template processing.
	// This enables patterns like:
	//   locals:
	//     stage: prod
	//     name_prefix: "{{ .locals.stage }}-app"
	//   components:
	//     terraform:
	//       myapp:
	//         vars:
	//           name: "{{ .locals.name_prefix }}"
	if !skipTemplatesProcessingInImports {
		var localsErr error
		context, localsErr = extractAndAddLocalsToContext(atmosConfig, stackYamlConfig, filePath, relativeFilePath, context)
		if localsErr != nil {
			if mergeContext != nil {
				return nil, nil, mergeContext.FormatError(localsErr, fmt.Sprintf("stack manifest %q", relativeFilePath))
			}
			return nil, nil, fmt.Errorf("stack manifest %q: %w", relativeFilePath, localsErr)
		}
	}

	stackManifestTemplatesProcessed := stackYamlConfig
	stackManifestTemplatesErrorMessage := ""

	// Process `Go` templates in the imported stack manifest if it has a template extension.
	// Files with .yaml.tmpl or .yml.tmpl extensions are always processed as templates.
	// Other .tmpl files are processed only when context is provided (backward compatibility).
	// https://atmos.tools/core-concepts/stacks/imports#go-templates-in-imports
	// The zero value is the default "{{" and "}}" pair.
	var delims delimiters.Delimiters
	var deferredPlaceholder string
	if !skipTemplatesProcessingInImports && (u.IsTemplateFile(filePath) || len(context) > 0) { //nolint:nestif // Template processing error handling requires conditional formatting based on context
		stackManifestTemplateInput := stackYamlConfig
		var inPlace *inPlaceTemplates
		if len(context) > 0 {
			// Preserve explicit YAML function tags while evaluating structured template references.
			// A plain yaml.Unmarshal drops a scalar's custom tag and leaves only its arguments,
			// which would prevent the later YAML-function resolver from recognizing it.
			parsedDelims, err := delimiters.Parse(atmosConfig.Templates.Settings.Delimiters)
			if err != nil {
				return nil, nil, err
			}
			delims = parsedDelims
			if rawStackConfig, err := u.UnmarshalYAMLFromFile[map[string]any](atmosConfig, stackYamlConfig, filePath); err == nil {
				processedRaw, resolver, err := processStructuredTemplateRefs(atmosConfig, rawStackConfig, context, delims, filePath)
				if err != nil {
					if atmosConfig.Logs.Level == u.LogLevelTrace || atmosConfig.Logs.Level == u.LogLevelDebug {
						stackManifestTemplatesErrorMessage = fmt.Sprintf("\n\n%s", stackYamlConfig)
					}
					wrappedErr := fmt.Errorf("%w: %w", errUtils.ErrInvalidStackManifest, err)
					if mergeContext != nil {
						return nil, nil, mergeContext.FormatError(wrappedErr, fmt.Sprintf("stack manifest %q%s", relativeFilePath, stackManifestTemplatesErrorMessage))
					}
					return nil, nil, fmt.Errorf("%w: stack manifest %q\n%w%s", errUtils.ErrInvalidStackManifest, relativeFilePath, err, stackManifestTemplatesErrorMessage)
				}
				if processedStructured, ok := processedRaw.(map[string]any); ok {
					if renderedStructured, err := u.ConvertToYAML(processedStructured); err == nil {
						stackManifestTemplateInput = renderedStructured
						deferredPlaceholder = resolver.placeholder
						inPlace = &resolver.inPlace
					}
				}
			}
		}

		var tmplErr error
		var parsedTemplate string
		stackManifestTemplatesProcessed, parsedTemplate, tmplErr = renderTemplate(atmosConfig, &tmplInput{name: relativeFilePath, value: stackManifestTemplateInput, data: context, ignoreMissing: ignoreMissingTemplateValues, manifestLoadFile: relativeFilePath, sourceFile: filePath, yamlSource: true, inPlace: inPlace})
		if tmplErr != nil {
			// The parsed text may be the re-serialized or protected manifest, not the file; report positions in the file.
			tmplErr = position.Remap(tmplErr, relativeFilePath, position.Texts{Source: stackYamlConfig, Input: inPlace.insert(stackManifestTemplateInput), Parsed: parsedTemplate})
			// If template processing failed and the only context is from file extraction
			// (locals/settings/vars/env, not from an explicit import context), this is likely
			// due to templates referencing component context (like {{ .atmos_component }}) that
			// isn't available during import. Fall back to the raw content — these templates will
			// be processed later in ProcessStacks when the full component context is available.
			if canDeferManifestTemplateError(originalContextProvided, filePath, tmplErr) {
				log.Debug("Template processing deferred for file with file-extracted context only",
					"file", relativeFilePath, "error", tmplErr)
				stackManifestTemplatesProcessed, tmplErr = inPlace.quoteOutput(inPlace.insert(stackManifestTemplateInput))
				if tmplErr != nil {
					return nil, nil, fmt.Errorf("%w: stack manifest %q\n%w", errUtils.ErrInvalidStackManifest, relativeFilePath, tmplErr)
				}
			} else {
				if atmosConfig.Logs.Level == u.LogLevelTrace || atmosConfig.Logs.Level == u.LogLevelDebug {
					stackManifestTemplatesErrorMessage = fmt.Sprintf("\n\n%s", stackYamlConfig)
				}
				wrappedErr := fmt.Errorf("%w: %w", errUtils.ErrInvalidStackManifest, tmplErr)
				if mergeContext != nil {
					return nil, nil, mergeContext.FormatError(wrappedErr, fmt.Sprintf("stack manifest %q%s", relativeFilePath, stackManifestTemplatesErrorMessage))
				}
				return nil, nil, fmt.Errorf("%w: stack manifest %q\n%w%s", errUtils.ErrInvalidStackManifest, relativeFilePath, tmplErr, stackManifestTemplatesErrorMessage)
			}
		}
	}

	stackConfigMap, positions, err := u.UnmarshalYAMLFromFileWithPositions[schema.AtmosSectionMapType](atmosConfig, stackManifestTemplatesProcessed, filePath)
	if err != nil {
		if atmosConfig.Logs.Level == u.LogLevelTrace || atmosConfig.Logs.Level == u.LogLevelDebug {
			stackManifestTemplatesErrorMessage = fmt.Sprintf("\n\n%s", stackYamlConfig)
		}
		// Check if we have merge context to provide enhanced error formatting
		if mergeContext != nil {
			// Wrap the error with the sentinel first to preserve it
			// %w keeps the cause's hints (such as where a missing !include was resolved) reachable.
			wrappedErr := fmt.Errorf("%w: %w", errUtils.ErrInvalidStackManifest, err)
			// Then format it with context information
			e := mergeContext.FormatError(wrappedErr, fmt.Sprintf("stack manifest %q%s", relativeFilePath, stackManifestTemplatesErrorMessage))
			return nil, nil, e
		} else {
			e := fmt.Errorf("%w: stack manifest %q\n%w%s", errUtils.ErrInvalidStackManifest, relativeFilePath, err, stackManifestTemplatesErrorMessage)
			return nil, nil, e
		}
	}
	// Restore deferred delimiters on the decoded map so quote-containing delimiters cannot break YAML syntax.
	if deferredPlaceholder != "" && stackConfigMap != nil {
		stackConfigMap = restoreDeferredTemplateValue(stackConfigMap, delims, deferredPlaceholder).(schema.AtmosSectionMapType)
	}

	// Evaluated callers consume the declared name after manifest rendering.
	// Static callers retain its literal marker until static name resolution.
	if loadOptions != nil && !loadOptions.StaticOnly && loadOptions.input.computed && loadOptions.input.path == filePath {
		stackConfigMap[cfg.NameSectionName], _ = literalsource.Decode(loadOptions.input.document.Name)
	}
	// A selected document belongs only to this root load. Imports, including an
	// indirect import of this same path, must resolve the whole physical file.
	if loadOptions != nil && loadOptions.input.document != nil {
		childOptions := *loadOptions
		childOptions.input = stackManifestInput{}
		loadOptions = &childOptions
	}
	if hclPositions != nil {
		positions = hclPositions
	}

	deferredLayers, err := normalizeVariableLayers(stackConfigMap, relativeFilePath, atmosConfig)
	if err != nil {
		return nil, nil, err
	}

	// A null mapping key (`null:` or `~:`) would panic JSON Schema validation and merging below.
	if err := checkStackManifestNullKeys(stackConfigMap, relativeFilePath); err != nil {
		return nil, nil, err
	}

	// Store resolved file-level sections in stackConfigMap so they're available during describe_stacks.
	// The context contains resolved values from extractAndAddLocalsToContext, but the YAML content
	// (and thus stackConfigMap) may still have unresolved template expressions.
	// By updating stackConfigMap with resolved values, we ensure templates like {{ .locals.X }}
	// and {{ .vars.X }} can be resolved correctly.
	if resolvedLocals, ok := context[cfg.LocalsSectionName].(map[string]any); ok && len(resolvedLocals) > 0 {
		stackConfigMap[cfg.LocalsSectionName] = resolvedLocals
	}
	if resolvedVars, ok := context[cfg.VarsSectionName].(map[string]any); ok && len(resolvedVars) > 0 {
		stackConfigMap[cfg.VarsSectionName] = resolvedVars
	}
	if resolvedSettings, ok := context[cfg.SettingsSectionName].(map[string]any); ok && len(resolvedSettings) > 0 {
		stackConfigMap[cfg.SettingsSectionName] = resolvedSettings
	}
	if resolvedEnv, ok := context[cfg.EnvSectionName].(map[string]any); ok && len(resolvedEnv) > 0 {
		stackConfigMap[cfg.EnvSectionName] = resolvedEnv
	}

	// Enable provenance tracking in merge context if tracking is enabled
	if atmosConfig.TrackProvenance && mergeContext != nil && len(positions) > 0 {
		mergeContext.EnableProvenance()
		mergeContext.Positions = positions // Store positions for merge operations
	}

	// If the path to the Atmos manifest JSON Schema is provided, validate the stack manifest against it
	if atmosManifestJsonSchemaFilePath != "" {
		dataFromJson, err := jsonSchemaInstance(stackConfigMap)
		if err != nil {
			return nil, nil, err
		}

		atmosManifestJsonSchemaValidationErrorFormat := "Atmos manifest JSON Schema validation error in the file '%s':\n%v"

		// Check cache first to avoid re-compiling the same schema for every stack file.
		compiledSchema, found := getCachedCompiledSchema(atmosManifestJsonSchemaFilePath)

		if !found {
			// Schema not in cache - compile it and cache the result.
			compiler := jsonschema.NewCompiler()

			atmosManifestJsonSchemaFileReader, err := os.Open(atmosManifestJsonSchemaFilePath)
			if err != nil {
				return nil, nil, errors.Errorf(atmosManifestJsonSchemaValidationErrorFormat, relativeFilePath, err)
			}
			defer func() {
				_ = atmosManifestJsonSchemaFileReader.Close()
			}()

			if err := compiler.AddResource(atmosManifestJsonSchemaFilePath, atmosManifestJsonSchemaFileReader); err != nil {
				return nil, nil, errors.Errorf(atmosManifestJsonSchemaValidationErrorFormat, relativeFilePath, err)
			}

			compiler.Draft = jsonschema.Draft2020

			compiledSchema, err = compiler.Compile(atmosManifestJsonSchemaFilePath)
			if err != nil {
				return nil, nil, errors.Errorf(atmosManifestJsonSchemaValidationErrorFormat, relativeFilePath, err)
			}

			// Store compiled schema in cache for reuse.
			cacheCompiledSchema(atmosManifestJsonSchemaFilePath, compiledSchema)
		}

		// Validate using the compiled schema (whether cached or newly compiled).
		if err = compiledSchema.Validate(dataFromJson); err != nil {
			switch e := err.(type) {
			case *jsonschema.ValidationError:
				// Position lookup is best-effort: re-parse the manifest content
				// into a yaml.Node here (independent of the `positions` above,
				// which is only populated when atmosConfig.TrackProvenance is
				// on) so line/column are always available for a validation
				// failure, regardless of that unrelated global setting.
				var manifestNode yaml.Node
				var errorPositions u.PositionMap
				if hclPositions != nil {
					errorPositions = hclPositions
				} else if yaml.Unmarshal([]byte(stackManifestTemplatesProcessed), &manifestNode) == nil {
					errorPositions = u.ExtractYAMLPositions(&manifestNode, true)
				}
				// GCC-style lines already carry the file path per violation, so
				// no outer "validation error in the file '%s'" wrapper sentence
				// is needed here (unlike the setup-error cases below, which are
				// each a single, file-level problem).
				return nil, nil, errors.New(formatManifestSchemaValidationErrors(relativeFilePath, e, errorPositions))
			default:
				return nil, nil, errors.Errorf(atmosManifestJsonSchemaValidationErrorFormat, relativeFilePath, err)
			}
		}
		// Event names depend on the effective edition and registered integrations,
		// so validate them alongside the static schema (including unused catalogs).
		if err := validateStackHookEvents(atmosConfig.Edition, stackConfigMap); err != nil {
			return nil, nil, fmt.Errorf("stack manifest %q: %w", relativeFilePath, err)
		}
	}

	// Check if the `overrides` sections exist and if we need to process overrides for the components in this stack manifest and its imports

	// Global overrides in this stack manifest
	if i, ok := stackConfigMap[cfg.OverridesSectionName]; ok {
		if globalOverrides, ok = i.(map[string]any); !ok {
			return nil, nil, fmt.Errorf("%w in the stack manifest '%s'", errUtils.ErrInvalidOverridesSection, relativeFilePath)
		}
	}

	// Terraform overrides in this stack manifest
	if o, ok := stackConfigMap[cfg.TerraformSectionName]; ok {
		if globalTerraformSection, ok = o.(map[string]any); !ok {
			return nil, nil, fmt.Errorf("%w in the stack manifest '%s'", errUtils.ErrInvalidTerraformSection, relativeFilePath)
		}

		if i, ok := globalTerraformSection[cfg.OverridesSectionName]; ok {
			if terraformOverrides, ok = i.(map[string]any); !ok {
				return nil, nil, fmt.Errorf("%w in the stack manifest '%s'", errUtils.ErrInvalidTerraformOverridesSection, relativeFilePath)
			}
		}
	}

	// Helmfile overrides in this stack manifest
	if o, ok := stackConfigMap[cfg.HelmfileSectionName]; ok {
		if globalHelmfileSection, ok = o.(map[string]any); !ok {
			return nil, nil, fmt.Errorf("%w in the stack manifest '%s'", errUtils.ErrInvalidHelmfileSection, relativeFilePath)
		}

		if i, ok := globalHelmfileSection[cfg.OverridesSectionName]; ok {
			if helmfileOverrides, ok = i.(map[string]any); !ok {
				return nil, nil, fmt.Errorf("%w in the stack manifest '%s'", errUtils.ErrInvalidHelmfileOverridesSection, relativeFilePath)
			}
		}
	}

	parentTerraformOverridesInline, err = m.MergeWithContext(
		atmosConfig,
		[]map[string]any{globalOverrides, terraformOverrides, parentTerraformOverridesInline},
		mergeContext,
	)
	if err != nil {
		return nil, nil, err
	}

	parentHelmfileOverridesInline, err = m.MergeWithContext(
		atmosConfig,
		[]map[string]any{globalOverrides, helmfileOverrides, parentHelmfileOverridesInline},
		mergeContext,
	)
	if err != nil {
		return nil, nil, err
	}

	// Find and process all imports
	importStructs, err := ProcessImportSection(stackConfigMap, relativeFilePath)
	if err != nil {
		return nil, nil, err
	}

	// Conditions use literal metadata so early authentication discovery sees the same facts.
	localMetadata := stackimports.ReadMetadata(stackYamlConfig, atmosConfig.Templates.Settings.Delimiters)
	var importedMetadata schema.StackImportMetadata
	var importWhenCtx *condition.Context

	// accumulatedImportContext carries the `settings`/`vars`/`env` sections defined by
	// EARLIER imports in this manifest so that LATER imports can reference them in their
	// import path (e.g. a Git `?ref={{ .settings.context.deployment_repo_version }}`).
	// It is seeded from the context propagated by the parent import and grows as each
	// import in this manifest is processed (see the accumulation after the merge block).
	// This context is used ONLY for templating import path strings — it does not affect
	// file-content template processing/deferral, nor the authoritative deep-merge order.
	accumulatedImportContext := importPathContext
	if accumulatedImportContext == nil {
		accumulatedImportContext = map[string]any{}
	}

	log.Trace("Processing import structs", "count", len(importStructs), "file", relativeFilePath, "track_provenance", atmosConfig != nil && atmosConfig.TrackProvenance)
	for _, importStruct := range importStructs {
		if importStruct.When.MentionsCELIdentifier("labels") || importStruct.When.MentionsCELIdentifier("tags") {
			if importWhenCtx == nil {
				ctx := stackimports.WhenContext()
				importWhenCtx = &ctx
			}
			if err := metadataScope.Activate(importWhenCtx, importedMetadata, localMetadata); err != nil {
				return nil, nil, err
			}
			if !stackimports.IsActive(&importStruct, importWhenCtx) {
				continue
			}
		}
		childMetadataScope, scopeErr := metadataScope.Child(importedMetadata, localMetadata)
		if scopeErr != nil {
			return nil, nil, scopeErr
		}
		// Record provenance for each import if provenance tracking is enabled.
		// Use the import path as the key so we can look it up later when building the final array.
		if atmosConfig.TrackProvenance && mergeContext != nil && mergeContext.IsProvenanceEnabled() {
			// Look up position for this import array element.
			arrayPath := fmt.Sprintf("import[%d]", importStruct.SourceIndex)
			if pos, exists := positions[arrayPath]; exists {
				// Get depth from merge context using the dedicated method.
				depth := mergeContext.GetImportDepth()

				entry := m.ProvenanceEntry{
					File:   relativeFilePath,
					Line:   pos.Line,
					Column: pos.Column,
					Type:   mergeContext.GetProvenanceType(),
					Depth:  depth,
				}

				// Store provenance using a special key format that includes the import path.
				// This allows us to look it up later when building the final flattened array.
				// Format: "__import__:<import-path>" (e.g., "__import__:mixins/region/us-east-2")
				importKey := fmt.Sprintf("__import__:%s", importStruct.Path)

				// Only record if not already recorded (first occurrence wins).
				if !mergeContext.HasProvenance(importKey) {
					mergeContext.RecordProvenance(importKey, entry)
				}
			}
		}

		imp := importStruct.Path
		nestedImports := importStruct.NestedImports
		if nestedImports == "" {
			nestedImports = inheritedNestedImports
		}
		nestedImports = normalizeNestedImports(nestedImports)

		if imp == "" {
			return nil, nil, fmt.Errorf("%w in the manifest '%s'", errUtils.ErrInvalidImport, relativeFilePath)
		}

		if loadOptions != nil && loadOptions.StaticOnly {
			if err := stackimports.ValidateStaticImportPath(atmosConfig, imp, relativeFilePath); err != nil {
				return nil, nil, err
			}
		}

		// Render Go templates in the import path so an import can reference values
		// (`settings`/`vars`/`env`) defined by earlier imports in this manifest, plus
		// this import's own `context`. Only the path string is rendered here; the
		// imported file's content templating (and its deferral logic) is left untouched.
		renderedImp, impErr := renderImportPath(atmosConfig, relativeFilePath, filePath, imp, accumulatedImportContext, importStruct)
		if impErr != nil {
			return nil, nil, impErr
		}
		imp = renderedImp
		if fragment, handled, importErr := importConfigurationComponents(atmosConfig, imp, &importStruct, loadOptions); handled || importErr != nil {
			if importErr != nil {
				return nil, nil, importErr
			}
			if err := configurationadapter.MergeImportUnitSources(fmt.Sprintf("%s, import %s", relativeFilePath, imp), importedUnitSources, configurationadapter.ImportUnitSources(fragment)); err != nil {
				return nil, nil, err
			}
			unitFragments = append(unitFragments, fragment)
			// Report the provider import with the stack's other imports, keyed by its URI as
			// remote imports are. It contributes no YAML, so its recorded configuration is empty.
			importsConfigLock.Lock()
			if _, recorded := importsConfig[imp]; !recorded {
				importsConfig[imp] = map[string]any{}
			}
			importsConfigLock.Unlock()
			continue
		}

		// Snapshot the accumulated context for the child import. The outer loop is
		// sequential, so this captures only the sections from earlier siblings.
		childImportContext := accumulatedImportContext

		var importMatches []stackimports.RemoteImportMatch

		// Capture remote status and original import key before resolution.
		// For remote imports, the original URI must be preserved as the import key
		// so that downstream lookups and imports output use the user-specified URI
		// rather than the local cache path.
		isRemote := stackimports.IsRemote(imp)

		// Check if the import is a remote URL.
		if isRemote && loadOptions != nil && loadOptions.StaticOnly {
			return nil, nil, fmt.Errorf("%w: cannot inspect remote import %q in %q without fetching it", errUtils.ErrInvalidImport, imp, relativeFilePath)
		}
		if isRemote {
			// Resolve the per-import cache TTL, falling back to the global default.
			importTTL := importStruct.TTL
			if importTTL == "" && atmosConfig != nil {
				importTTL = atmosConfig.Imports.TTL
			}
			// Download the remote import.
			log.Debug("Downloading remote stack import", "uri", imp, "file", relativeFilePath, "nested_imports", nestedImports, "ttl", importTTL)
			remoteMatches, err := stackimports.ResolveRemoteImportNested(atmosConfig, imp, nestedImports, importTTL)
			if err != nil {
				if importStruct.SkipIfMissing {
					log.Debug("Skipping missing remote import", "uri", imp)
					continue
				}
				return nil, nil, fmt.Errorf("%w '%s' in file '%s': %w",
					errUtils.ErrDownloadRemoteImport, imp, relativeFilePath, err)
			}
			importMatches = remoteMatches
		} else {
			// Local import - handle extension resolution and glob matching.
			impWithExt := stackimports.WithImportExtension(basePath, imp)

			impWithExtPath := filepath.Join(basePath, impWithExt)

			if impWithExtPath == filePath {
				return nil, nil, fmt.Errorf("%w: manifest '%s' imports itself via '%s'",
					errUtils.ErrStackImportSelf, relativeFilePath, imp)
			}

			// Find all import matches in the glob.
			var err error
			localMatches, err := localStackImportMatches(impWithExtPath)
			if err != nil || len(localMatches) == 0 {
				// Retry (b/c we are using `doublestar` library and it sometimes has issues reading many files in a Docker container).
				// TODO: review `doublestar` library.

				localMatches, err = localStackImportMatches(impWithExtPath)
				if err != nil || len(localMatches) == 0 {
					// The import was not found -> check if the import is a Go template; if not, return the error.
					isGolangTemplate, err2 := IsGolangTemplate(atmosConfig, imp)
					if err2 != nil {
						return nil, nil, err2
					}

					// If the import is not a Go template and SkipIfMissing is false, return the error.
					// The wrapped `err` from GetGlobMatches already carries ErrFailedToFindImport, so
					// callers using errors.Is (see describe_affected_utils.go) keep matching. When
					// err is nil but localMatches is empty (defensive guard for unexpected empty/nil
					// results from u.GetGlobMatches), we wrap ErrFailedToFindImport explicitly.
					if !isGolangTemplate && !importStruct.SkipIfMissing {
						if err != nil {
							return nil, nil, fmt.Errorf("%w: import '%s' in file '%s': %w",
								errUtils.ErrStackImportNotFound, imp, relativeFilePath, err)
						}
						if len(localMatches) == 0 {
							return nil, nil, fmt.Errorf(
								"%w: import '%s' in file '%s': %w",
								errUtils.ErrStackImportNotFound,
								imp,
								relativeFilePath,
								errUtils.ErrFailedToFindImport,
							)
						}
					}
				}
			}
			importMatches = make([]stackimports.RemoteImportMatch, len(localMatches))
			for i, match := range localMatches {
				importMatches[i] = stackimports.RemoteImportMatch{Path: match}
			}
		}

		// Process `context` in hierarchical imports.
		// Deep-merge the parent `context` with the current `context` and propagate the result to the entire chain of imports.
		// The parent `context` takes precedence over the current (imported) `context` and will override items with the same keys.
		// TODO: instead of calling the conversion functions, we need to switch to generics and update everything to support it
		listOfMaps := []map[string]any{importStruct.Context, context}
		mergedContext, err := m.MergeWithContext(atmosConfig, listOfMaps, mergeContext)
		if err != nil {
			return nil, nil, err
		}

		// Initialize provenance storage before parallel processing to avoid data races.
		// All goroutines will share the same ProvenanceStorage (which is thread-safe).
		// This prevents multiple goroutines from racing to initialize the Provenance pointer.
		if atmosConfig != nil && atmosConfig.TrackProvenance && mergeContext != nil {
			mergeContext.EnableProvenance()
		}

		// Process the imports in the current manifest in parallel.
		// While the file I/O, parsing, and recursive import processing can be done in parallel,
		// the merge operations must be sequential to preserve Atmos inheritance order.
		results := make([]importFileResult, len(importMatches))
		var wg sync.WaitGroup

		for i, importMatch := range importMatches {
			wg.Add(1)
			go func(index int, match stackimports.RemoteImportMatch) {
				defer wg.Done()
				file := match.Path
				childBasePath := basePath
				if nestedImports == schema.StackImportNestedImportsLocal {
					childBasePath = localBasePath
				}
				if nestedImports == schema.StackImportNestedImportsRemote && match.BasePath != "" {
					childBasePath = match.BasePath
				}

				// Process the import file (expensive I/O + parsing + recursive imports).
				importResult, importMergeContext, processErr := processYAMLConfigFileWithContextInternal(
					atmosConfig,
					childBasePath,
					file,
					localBasePath,
					nestedImports,
					importsConfig,
					mergedContext,
					childImportContext,
					childMetadataScope,
					ignoreMissingFiles,
					importStruct.SkipTemplatesProcessing || (loadOptions != nil && loadOptions.SkipTemplates),
					importStruct.IgnoreMissingTemplateValues || (atmosConfig != nil && atmosConfig.Templates.Settings.IgnoreMissingTemplateValues),
					importStruct.SkipIfMissing,
					parentTerraformOverridesInline,
					parentTerraformOverridesImports,
					parentHelmfileOverridesInline,
					parentHelmfileOverridesImports,
					// Forward the schema path (empty unless the caller, e.g. `atmos validate
					// stacks`, explicitly requested schema validation) so imported files are
					// schema-checked too, not just the top-level entry file. Without this, a
					// schema violation living entirely inside an imported mixin was invisible:
					// `ValidateStacks`' own best-effort first pass discards its errors, and its
					// second pass skips imported files, trusting recursive import processing
					// (here) to catch them — which it couldn't while this was hardcoded to "".
					atmosManifestJsonSchemaFilePath,
					mergeContext,
					loadOptions,
				)
				if processErr != nil {
					results[index] = importFileResult{index: index, err: processErr}
					return
				}

				// Calculate import relative path.
				importRelativePathWithExt := strings.Replace(filepath.ToSlash(file), filepath.ToSlash(basePath)+"/", "", 1)
				ext2 := filepath.Ext(importRelativePathWithExt)
				if ext2 == "" {
					ext2 = u.DefaultStackConfigFileExtension
				}
				importRelativePathWithoutExt := strings.TrimSuffix(importRelativePathWithExt, ext2)

				// For remote imports, use the original URI as the import key
				// instead of the cache-derived path.
				if match.Key != "" {
					importRelativePathWithoutExt = match.Key
				}

				// Store result with all necessary data for sequential merging.
				results[index] = importFileResult{
					index:                        index,
					importFile:                   file,
					yamlConfig:                   importResult.DeepMergedConfig,
					yamlOnlyConfig:               importResult.YAMLConfig,
					unitFragments:                importResult.UnitFragments,
					importMetadata:               importResult.ImportMetadata,
					importedUnitSources:          importResult.ImportedUnitSources,
					yamlConfigRaw:                importResult.StackConfig,
					terraformOverridesInline:     importResult.TerraformOverridesInline,
					terraformOverridesImports:    importResult.TerraformOverridesImports,
					helmfileOverridesInline:      importResult.HelmfileOverridesInline,
					helmfileOverridesImports:     importResult.HelmfileOverridesImports,
					importRelativePathWithoutExt: importRelativePathWithoutExt,
					mergeContext:                 importMergeContext,
					err:                          nil,
				}
			}(i, importMatch)
		}

		// Wait for all parallel processing to complete.
		wg.Wait()

		// Sequentially merge results in the original import order to preserve Atmos inheritance.
		log.Trace("Processing import results", "count", len(results), "track_provenance", atmosConfig != nil && atmosConfig.TrackProvenance)
		for _, result := range results {
			if result.err != nil {
				return nil, nil, result.err
			}

			if err := configurationadapter.MergeImportUnitSources(relativeFilePath, importedUnitSources, result.importedUnitSources); err != nil {
				return nil, nil, err
			}

			importedMetadata, err = metadataScope.Merge(importedMetadata, result.importMetadata)
			if err != nil {
				return nil, nil, err
			}

			// Store merge context for imported files if provenance tracking is enabled.
			processImportProvenanceTracking(atmosConfig, &result, mergeContext)

			// From the imported manifest, get the `overrides` sections and merge them with the parent `overrides` section.
			// The inline `overrides` section takes precedence over the imported `overrides` section inside the imported manifest.
			parentTerraformOverridesImports, err = m.MergeWithContext(
				atmosConfig,
				[]map[string]any{parentTerraformOverridesImports, result.terraformOverridesImports, result.terraformOverridesInline},
				mergeContext,
			)
			if err != nil {
				return nil, nil, err
			}

			// From the imported manifest, get the `overrides` sections and merge them with the parent `overrides` section.
			// The inline `overrides` section takes precedence over the imported `overrides` section inside the imported manifest.
			parentHelmfileOverridesImports, err = m.MergeWithContext(
				atmosConfig,
				[]map[string]any{parentHelmfileOverridesImports, result.helmfileOverridesImports, result.helmfileOverridesInline},
				mergeContext,
			)
			if err != nil {
				return nil, nil, err
			}

			// Keep provider defaults below all YAML layers, even when a unit arrives
			// through a nested mixin after an earlier catalog override.
			unitFragments = append(unitFragments, result.unitFragments...)
			stackConfigs = append(stackConfigs, result.yamlOnlyConfig)

			// Record metadata for this import.
			// We record every time we encounter an import to track all files that import it,
			// but we use the path as a unique key so only the first entry is kept per import path.
			if atmosConfig.TrackProvenance && mergeContext != nil && mergeContext.IsProvenanceEnabled() {
				// Get depth from merge context using the dedicated method.
				depth := mergeContext.GetImportDepth()

				// Store metadata using special key format: "__import_meta__:<import-path>".
				// Note: We don't have line number info here since this is during recursive processing,
				// not YAML parsing. We'll use line 1 as a placeholder.
				metaKey := fmt.Sprintf("__import_meta__:%s", result.importRelativePathWithoutExt)

				// Only record if not already recorded (first occurrence wins for the metadata)
				if !mergeContext.HasProvenance(metaKey) {
					mergeContext.RecordProvenance(metaKey, m.ProvenanceEntry{
						File:   mergeContext.CurrentFile, // The file that's importing this file
						Line:   1,                        // Placeholder - we don't have exact line info here
						Column: 1,
						Type:   mergeContext.GetProvenanceType(),
						Depth:  depth,
					})
				}
			}

			// Protect concurrent writes to importsConfig map.
			// When processing imports in parallel at nested levels, multiple goroutines
			// may reach this point simultaneously for different imports.
			importsConfigLock.Lock()
			importsConfig[result.importRelativePathWithoutExt] = result.yamlConfigRaw
			importsConfigLock.Unlock()

			// Fold this import's resolved `settings`/`vars`/`env` into the running
			// import-path context so that LATER imports in this manifest can reference
			// them in their import paths. Template-only: does not change merge order.
			sections := extractImportPathSections(result.yamlConfig)
			if len(sections) > 0 {
				accumulatedImportContext, err = m.MergeWithContext(
					atmosConfig,
					[]map[string]any{accumulatedImportContext, sections},
					mergeContext,
				)
				if err != nil {
					return nil, nil, err
				}
			}
		}
	}

	// Terraform `overrides`
	finalTerraformOverrides, err = m.MergeWithContext(
		atmosConfig,
		[]map[string]any{parentTerraformOverridesImports, parentTerraformOverridesInline},
		mergeContext,
	)
	if err != nil {
		return nil, nil, err
	}

	// Helmfile `overrides`
	finalHelmfileOverrides, err = m.MergeWithContext(
		atmosConfig,
		[]map[string]any{parentHelmfileOverridesImports, parentHelmfileOverridesInline},
		mergeContext,
	)
	if err != nil {
		return nil, nil, err
	}

	// Add the `overrides` section to all components in this stack manifest
	if len(finalTerraformOverrides) > 0 || len(finalHelmfileOverrides) > 0 {
		if componentsSection, ok := stackConfigMap[cfg.ComponentsSectionName].(map[string]any); ok {
			// Terraform
			if len(finalTerraformOverrides) > 0 {
				if terraformSection, ok := componentsSection[cfg.TerraformSectionName].(map[string]any); ok {
					for _, compSection := range terraformSection {
						if componentSection, ok := compSection.(map[string]any); ok {
							componentSection[cfg.OverridesSectionName] = finalTerraformOverrides
						}
					}
				}
			}

			// Helmfile
			if len(finalHelmfileOverrides) > 0 {
				if helmfileSection, ok := componentsSection[cfg.HelmfileSectionName].(map[string]any); ok {
					for _, compSection := range helmfileSection {
						if componentSection, ok := compSection.(map[string]any); ok {
							componentSection[cfg.OverridesSectionName] = finalHelmfileOverrides
						}
					}
				}
			}
		}
	}

	if len(stackConfigMap) > 0 {
		stackConfigs = append(stackConfigs, stackConfigMap)
	}

	var yamlConfig map[string]any
	// Imported units are the lowest layer, so the imports and the manifest itself deep-merge over
	// them with the usual rules. Only two different units that share a component name conflict,
	// including units that arrive through different YAML imports, so every manifest checks.
	if len(unitFragments) > 0 {
		// Preserve YAML separately before adding defaults, without recording provenance twice.
		yamlConfig, err = m.Merge(atmosConfig, stackConfigs)
		if err != nil {
			return nil, nil, err
		}
		if err := applyHelmTypeOverrides(atmosConfig, yamlConfig, relativeFilePath); err != nil {
			return nil, nil, err
		}
		configurationadapter.ApplyUnitOverrides(unitFragments, finalTerraformOverrides)
		stackConfigs = append(slices.Clone(unitFragments), stackConfigs...)
	}

	// Deep-merge the stack manifest and all the imports
	stackConfigsDeepMerged, err := m.MergeWithContext(atmosConfig, stackConfigs, mergeContext)
	if err != nil {
		// The error already contains context information from MergeWithContext
		return nil, nil, err
	}
	if err := applyHelmTypeOverrides(atmosConfig, stackConfigsDeepMerged, relativeFilePath); err != nil {
		return nil, nil, err
	}
	if len(unitFragments) == 0 {
		yamlConfig = stackConfigsDeepMerged
	}

	// NOTE: We don't store merge context here because ProcessYAMLConfigFileWithContext
	// can be called from parallel goroutines in ProcessYAMLConfigFiles, which would create
	// a race condition. Instead, the caller should store the merge context if needed.

	finalMetadata, err := metadataScope.Merge(importedMetadata, localMetadata)
	if err != nil {
		return nil, nil, err
	}
	rawStackConfig, err := rawVariableLayerManifest(stackConfigMap, deferredLayers)
	if err != nil {
		return nil, nil, err
	}
	return &schema.StackManifestProcessingResult{
		DeepMergedConfig:          stackConfigsDeepMerged,
		YAMLConfig:                yamlConfig,
		UnitFragments:             unitFragments,
		ImportedUnitSources:       importedUnitSources,
		ImportMetadata:            finalMetadata,
		ImportsConfig:             importsConfig,
		StackConfig:               rawStackConfig,
		TerraformOverridesInline:  parentTerraformOverridesInline,
		TerraformOverridesImports: parentTerraformOverridesImports,
		HelmfileOverridesInline:   parentHelmfileOverridesInline,
		HelmfileOverridesImports:  parentHelmfileOverridesImports,
	}, mergeContext, nil
}

// readStackSource reads a manifest through an injected reader, reporting failures like GetFileContent does.
func readStackSource(reader StackSourceReader, filePath string) (string, error) {
	content, err := reader.ReadFile(filePath)
	if err != nil {
		return "", errUtils.Build(errUtils.ErrReadFile).
			WithCause(err).
			WithContext("path", filePath).
			Err()
	}
	return string(content), nil
}

// applyHelmTypeOverrides applies the effective stack-level helm.overrides block
// after imports have been deep-merged. Applying it here makes the override cover
// native Helm components declared by the current manifest and by any import,
// with the closest manifest's values taking precedence.
func applyHelmTypeOverrides(atmosConfig *schema.AtmosConfiguration, stackConfig map[string]any, relativeFilePath string) error {
	helmSection, ok := stackConfig[cfg.HelmSectionName].(map[string]any)
	if !ok {
		return nil
	}
	overridesValue, exists := helmSection[cfg.OverridesSectionName]
	if !exists || overridesValue == nil {
		return nil
	}
	helmOverrides, ok := overridesValue.(map[string]any)
	if !ok {
		return fmt.Errorf("%w in the stack manifest '%s'", errUtils.ErrInvalidHelmOverridesSection, relativeFilePath)
	}
	// A bare `helm.overrides.values:` key is an accidental YAML null, not an
	// instruction to erase component-level values.
	if helmOverrides[cfg.ValuesSectionName] == nil {
		delete(helmOverrides, cfg.ValuesSectionName)
	}
	if len(helmOverrides) == 0 {
		return nil
	}

	components, ok := stackConfig[cfg.ComponentsSectionName].(map[string]any)
	if !ok {
		return nil
	}
	helmComponents, ok := components[cfg.HelmComponentType].(map[string]any)
	if !ok {
		return nil
	}

	for name, value := range helmComponents {
		component, ok := value.(map[string]any)
		if !ok {
			continue
		}
		componentOverrides := map[string]any{}
		if overridesValue, exists := component[cfg.OverridesSectionName]; exists && overridesValue != nil {
			componentOverrides, ok = overridesValue.(map[string]any)
			if !ok {
				return fmt.Errorf("%w for component %q in the stack manifest '%s'", errUtils.ErrInvalidHelmOverridesSection, name, relativeFilePath)
			}
		}
		merged, err := m.Merge(atmosConfig, []map[string]any{componentOverrides, helmOverrides})
		if err != nil {
			return err
		}
		component[cfg.OverridesSectionName] = merged
	}
	return nil
}

// emptyStackManifestProcessingResult returns a result with initialized empty
// maps, used when a missing or empty manifest is deliberately skipped.
func emptyStackManifestProcessingResult() *schema.StackManifestProcessingResult {
	return &schema.StackManifestProcessingResult{
		DeepMergedConfig:          map[string]any{},
		ImportsConfig:             map[string]map[string]any{},
		StackConfig:               map[string]any{},
		TerraformOverridesInline:  map[string]any{},
		TerraformOverridesImports: map[string]any{},
		HelmfileOverridesInline:   map[string]any{},
		HelmfileOverridesImports:  map[string]any{},
	}
}

// renderImportPath renders Go templates embedded in a stack import path.
//
// This lets an import reference values defined by EARLIER imports in the same manifest,
// for example pinning a remote import's Git ref from a globally-defined variable:
//
//	import:
//	  - ./_defaults    # sets settings.context.deployment_repo_version
//	  - "github.com/org/repo//stacks/catalog/foo?ref={{ .settings.context.deployment_repo_version }}"
//
// The template data is the accumulated `settings`/`vars`/`env` from earlier imports,
// overlaid with this import's own explicit `context` (which takes precedence). Only the
// path string is rendered; the imported file's content templating is untouched.
//
// Rendering is skipped when the path has no `{{`, when `skip_templates_processing` is set,
// or when templating is disabled in `atmos.yaml`. A missing value produces a hard error
// (with a hint) unless `ignore_missing_template_values` is set on the import or globally.
func renderImportPath(
	atmosConfig *schema.AtmosConfiguration,
	relativeFilePath string,
	filePath string,
	imp string,
	accumulatedImportContext map[string]any,
	importStruct schema.StackImport,
) (string, error) {
	defer perf.Track(atmosConfig, "exec.renderImportPath")()

	if importStruct.SkipTemplatesProcessing || !strings.Contains(imp, "{{") {
		return imp, nil
	}
	// Honor the global templating switch so disabling templates also disables import-path
	// templating (and preserves raw `{{ ... }}` paths for callers that rely on that).
	if atmosConfig != nil && !atmosConfig.Templates.Settings.Enabled {
		return imp, nil
	}

	ignoreMissing := importStruct.IgnoreMissingTemplateValues ||
		(atmosConfig != nil && atmosConfig.Templates.Settings.IgnoreMissingTemplateValues)

	// Overlay the import's explicit `context` on top of the accumulated context.
	tmplData := accumulatedImportContext
	if len(importStruct.Context) > 0 {
		merged, err := m.Merge(atmosConfig, []map[string]any{accumulatedImportContext, importStruct.Context})
		if err != nil {
			return "", err
		}
		tmplData = merged
	}

	// Pass the manifest's real path as the policy source so function and source rules see its
	// provenance (local/remote) instead of the synthetic template name resolving to "unknown".
	rendered, err := processTmpl(atmosConfig, &tmplInput{
		name:                  fmt.Sprintf("import-path(%s)", relativeFilePath),
		value:                 imp,
		data:                  tmplData,
		ignoreMissing:         ignoreMissing,
		manifestLoadFile:      relativeFilePath,
		skipComponentDeferral: true,
		sourceFile:            filePath,
	})
	if err != nil {
		wrapped := fmt.Errorf("%w: import path '%s' in file '%s': %w",
			errUtils.ErrImportPathTemplate, imp, relativeFilePath, err)
		return "", errUtils.Build(wrapped).
			WithHint("Define the referenced variable in an earlier import (e.g. a `_defaults` file) or in this import's `context:`.").
			WithHint("Set `ignore_missing_template_values: true` on the import (or `templates.settings.ignore_missing_template_values` in atmos.yaml) to leave unresolved values as-is.").
			Err()
	}

	return rendered, nil
}

// extractImportPathSections returns a shallow map containing only the `settings`, `vars`,
// and `env` sections present in an imported manifest's merged config. These are the sections
// that can be referenced when templating subsequent imports' paths in the same manifest.
func extractImportPathSections(cfgMap map[string]any) map[string]any {
	out := map[string]any{}
	for _, section := range []string{cfg.SettingsSectionName, cfg.VarsSectionName, cfg.EnvSectionName} {
		if v, ok := cfgMap[section]; ok && v != nil {
			out[section] = v
		}
	}
	return out
}

// processSettingsIntegrationsGithub deep-merges the `settings.integrations.github` section from stack manifests with the `integrations.github` section from `atmos.yaml`.
func processSettingsIntegrationsGithub(atmosConfig *schema.AtmosConfiguration, settings map[string]any) (map[string]any, error) {
	defer perf.Track(atmosConfig, "exec.processSettingsIntegrationsGithub")()

	settingsIntegrationsSection := make(map[string]any)
	settingsIntegrationsGithubSection := make(map[string]any)

	// Find `settings.integrations.github` section from stack manifests
	//nolint:nestif // Nested type assertions for settings.integrations.github extraction.
	if settingsIntegrations, ok := settings[cfg.IntegrationsSectionName]; ok {
		if settingsIntegrationsMap, ok := settingsIntegrations.(map[string]any); ok {
			settingsIntegrationsSection = settingsIntegrationsMap
			if settingsIntegrationsGithub, ok := settingsIntegrationsMap[cfg.GithubSectionName]; ok {
				if settingsIntegrationsGithubMap, ok := settingsIntegrationsGithub.(map[string]any); ok {
					settingsIntegrationsGithubSection = settingsIntegrationsGithubMap
				}
			}
		}
	}

	// deep-merge the `settings.integrations.github` section from stack manifests with  the `integrations.github` section from `atmos.yaml`
	settingsIntegrationsGithubMerged, err := m.Merge(
		atmosConfig,
		[]map[string]any{
			atmosConfig.Integrations.GitHub,
			settingsIntegrationsGithubSection,
		},
	)
	if err != nil {
		return nil, err
	}

	// Update the `settings.integrations.github` section
	if len(settingsIntegrationsGithubMerged) > 0 {
		if settings == nil {
			settings = make(map[string]any)
		}
		settingsIntegrationsSection[cfg.GithubSectionName] = settingsIntegrationsGithubMerged
		settings[cfg.IntegrationsSectionName] = settingsIntegrationsSection
	}

	return settings, nil
}

// FindComponentStacks finds all infrastructure stack manifests where the component or the base component is defined.
func FindComponentStacks(
	componentType string,
	component string,
	baseComponent string,
	componentStackMap map[string]map[string][]string,
) ([]string, error) {
	defer perf.Track(nil, "exec.FindComponentStacks")()

	var stacks []string

	//nolint:nestif // Nested lookups for component and base component stack configurations.
	if componentStackConfig, componentStackConfigExists := componentStackMap[componentType]; componentStackConfigExists {
		if componentStacks, componentStacksExist := componentStackConfig[component]; componentStacksExist {
			stacks = append(stacks, componentStacks...)
		}

		if baseComponent != "" {
			if baseComponentStacks, baseComponentStacksExist := componentStackConfig[baseComponent]; baseComponentStacksExist {
				stacks = append(stacks, baseComponentStacks...)
			}
		}
	}

	unique := u.UniqueStrings(stacks)
	sort.Strings(unique)
	return unique, nil
}

// FindComponentDependenciesLegacy finds all imports where the component or the base component(s) are defined.
// Component depends on the imported config file if any of the following conditions is true:
//  1. The imported config file has any of the global `backend`, `backend_type`, `env`, `remote_state_backend`, `remote_state_backend_type`,
//     `settings` or `vars` sections which are not empty.
//  2. The imported config file has the component type section, which has any of the `backend`, `backend_type`, `env`, `remote_state_backend`,
//     `remote_state_backend_type`, `settings` or `vars` sections which are not empty.
//  3. The imported config file has the cfg.ComponentsSectionName section, which has the component type section, which has the component section.
//  4. The imported config file has the cfg.ComponentsSectionName section, which has the component type section, which has the base component(s) section,
//     and the base component section is defined inline (not imported).
//
//nolint:gocognit,revive,cyclop,funlen // Complex legacy dependency resolution logic.
func FindComponentDependenciesLegacy(
	stack string,
	componentType string,
	component string,
	baseComponents []string,
	stackImports map[string]map[string]any,
) ([]string, error) {
	defer perf.Track(nil, "exec.FindComponentDependenciesLegacy")()

	var deps []string

	sectionsToCheck := []string{
		cfg.BackendSectionName,
		cfg.BackendTypeSectionName,
		cfg.EnvSectionName,
		cfg.RemoteStateBackendSectionName,
		cfg.RemoteStateBackendTypeSectionName,
		cfg.SettingsSectionName,
		cfg.VarsSectionName,
	}

	for stackImportName, stackImportMap := range stackImports {
		if sectionContainsAnyNotEmptySections(stackImportMap, sectionsToCheck) {
			deps = append(deps, stackImportName)
			continue
		}

		if sectionContainsAnyNotEmptySections(stackImportMap, []string{componentType}) {
			if sectionContainsAnyNotEmptySections(stackImportMap[componentType].(map[string]any), sectionsToCheck) {
				deps = append(deps, stackImportName)
				continue
			}
		}

		stackImportMapComponentsSection, ok := stackImportMap[cfg.ComponentsSectionName].(map[string]any)
		if !ok {
			continue
		}

		stackImportMapComponentTypeSection, ok := stackImportMapComponentsSection[componentType].(map[string]any)
		if !ok {
			continue
		}

		if stackImportMapComponentSection, ok := stackImportMapComponentTypeSection[component].(map[string]any); ok {
			if len(stackImportMapComponentSection) > 0 {
				deps = append(deps, stackImportName)
				continue
			}
		}

		// Process base component(s)
		// Only include the imported config file into "deps" if all the following conditions are `true`:
		// 1. The imported config file has the base component(s) section(s)
		// 2. The imported config file does not import other config files (which means that instead it defined the base component sections inline)
		// 3. If the imported config file does import other config files, check that the base component sections in them are different by using
		// `reflect.DeepEqual`. If they are the same, don't include the imported config file since it does not specify anything for the base component
		for _, baseComponent := range baseComponents {
			baseComponentSection, ok := stackImportMapComponentTypeSection[baseComponent].(map[string]any)

			if !ok || len(baseComponentSection) == 0 {
				continue
			}

			importOfStackImportStructs, err := ProcessImportSection(stackImportMap, stack)
			if err != nil {
				return nil, err
			}

			if len(importOfStackImportStructs) == 0 {
				deps = append(deps, stackImportName)
				continue
			}

			for _, importOfStackImportStruct := range importOfStackImportStructs {
				importOfStackImportMap, ok := stackImports[importOfStackImportStruct.Path]
				if !ok {
					continue
				}

				importOfStackImportComponentsSection, ok := importOfStackImportMap[cfg.ComponentsSectionName].(map[string]any)
				if !ok {
					continue
				}

				importOfStackImportComponentTypeSection, ok := importOfStackImportComponentsSection[componentType].(map[string]any)
				if !ok {
					continue
				}

				importOfStackImportBaseComponentSection, ok := importOfStackImportComponentTypeSection[baseComponent].(map[string]any)
				if !ok {
					continue
				}

				if !reflect.DeepEqual(baseComponentSection, importOfStackImportBaseComponentSection) {
					deps = append(deps, stackImportName)
					break
				}
			}
		}
	}

	deps = append(deps, stack)
	unique := u.UniqueStrings(deps)
	sort.Strings(unique)
	return unique, nil
}

// ProcessImportSection processes the `import` section in stack manifests.
// The `import` section can contain:
// 1. Project-relative paths (e.g. "mixins/region/us-east-2")
// 2. Paths relative to the current stack file (e.g. "./_defaults")
// 3. StackImport structs containing either of the above path types (e.g. "path: mixins/region/us-east-2").
func ProcessImportSection(stackMap map[string]any, filePath string) ([]schema.StackImport, error) {
	defer perf.Track(nil, "exec.ProcessImportSection")()

	stackImports, ok := stackMap[cfg.ImportSectionName]

	// If the stack file does not have the `import` section, return
	if !ok || stackImports == nil {
		return nil, nil
	}

	// Check if the `import` section is a list of objects
	importsList, ok := stackImports.([]any)
	if !ok {
		return nil, fmt.Errorf("%w in the file '%s'", errUtils.ErrInvalidImportSection, filePath)
	}
	if len(importsList) == 0 {
		return nil, nil
	}

	var result []schema.StackImport

	// The runtime facts for `when` conditions are gathered on first use, because most manifests
	// have no conditional imports and this function runs once per manifest.
	var whenCtx *condition.Context

	for sourceIndex, imp := range importsList {
		if imp == nil {
			return nil, fmt.Errorf("%w in the file '%s'", errUtils.ErrInvalidImport, filePath)
		}

		// 1. Try to decode the import as the `StackImport` struct
		importObj, err := stackimports.DecodeObject(imp)
		if err == nil {
			if importObj.NestedImports != "" {
				importObj.NestedImports = normalizeNestedImports(importObj.NestedImports)
				if err := validateNestedImports(importObj.NestedImports); err != nil {
					return nil, fmt.Errorf("%w in the file '%s'", err, filePath)
				}
			}
			// Metadata conditions need the ordered import scope, available only during traversal.
			if !importObj.When.IsZero() && !importObj.When.MentionsCELIdentifier("labels") && !importObj.When.MentionsCELIdentifier("tags") {
				if whenCtx == nil {
					ctx := stackimports.WhenContext()
					whenCtx = &ctx
				}
				if !stackimports.IsActive(&importObj, whenCtx) {
					log.Debug("Skipping stack import (when condition not met)", "path", importObj.Path, "file", filePath)
					continue
				}
			}
			importObj.Path = u.ResolveRelativePath(importObj.Path, filePath)
			importObj.SourceIndex = sourceIndex
			result = append(result, importObj)
			continue
		}
		if _, isObject := imp.(map[string]any); isObject {
			return nil, fmt.Errorf("%w '%v' in the file '%s': %w", errUtils.ErrInvalidImport, imp, filePath, err)
		}

		// 2. Try to cast the import to a string
		s, ok := imp.(string)
		if !ok {
			return nil, fmt.Errorf("%w '%v' in the file '%s'", errUtils.ErrInvalidImport, imp, filePath)
		}
		if s == "" {
			return nil, fmt.Errorf("%w (empty) in the file '%s'", errUtils.ErrInvalidImport, filePath)
		}

		s = u.ResolveRelativePath(s, filePath)
		result = append(result, schema.StackImport{Path: s, SourceIndex: sourceIndex})
	}

	return result, nil
}

func normalizeNestedImports(value string) string {
	if value == "" {
		return schema.StackImportNestedImportsLocal
	}
	return strings.ToLower(strings.TrimSpace(value))
}

func validateNestedImports(value string) error {
	switch normalizeNestedImports(value) {
	case schema.StackImportNestedImportsLocal, schema.StackImportNestedImportsRemote:
		return nil
	default:
		return fmt.Errorf("%w: nested_imports must be either 'local' or 'remote'", errUtils.ErrInvalidImport)
	}
}

// sectionContainsAnyNotEmptySections checks if a section contains any of the provided low-level sections, and it's not empty.
func sectionContainsAnyNotEmptySections(section map[string]any, sectionsToCheck []string) bool {
	for _, s := range sectionsToCheck {
		if len(s) > 0 {
			if v, ok := section[s]; ok {
				if v2, ok2 := v.(map[string]any); ok2 && len(v2) > 0 {
					return true
				}
				if v2, ok2 := v.(string); ok2 && len(v2) > 0 {
					return true
				}
			}
		}
	}
	return false
}

// ProcessBaseComponentConfig processes base component(s) config.
//
// initialMergeConfig is the effective AtmosConfiguration for the target component, pre-computed
// from the component's own settings layers (including settings.list_merge_strategy). When nil,
// the global atmosConfig is used. Passing an effective config here ensures that
// settings.list_merge_strategy set at the component level governs how base-component
// lists are merged across the metadata.inherits chain (issue #2396, see also PR #2480).
func ProcessBaseComponentConfig(
	atmosConfig *schema.AtmosConfiguration,
	initialMergeConfig *schema.AtmosConfiguration,
	baseComponentConfig *schema.BaseComponentConfig,
	allComponentsMap map[string]any,
	component string,
	stack string,
	baseComponent string,
	componentBasePath string,
	checkBaseComponentExists bool,
	baseComponents *[]string,
) error {
	defer perf.Track(atmosConfig, "exec.ProcessBaseComponentConfig")()

	if initialMergeConfig == nil {
		initialMergeConfig = atmosConfig
	}

	// Include the effective list_merge_strategy in the cache key so that components
	// with different per-component strategies do not share a cache entry whose merged
	// list values were produced with a different strategy.
	cacheKey := fmt.Sprintf("%s:%s:%s:%s:%s", stack, component, baseComponent, initialMergeConfig.Settings.ListMergeStrategy, initialMergeConfig.Edition)

	// Skip cache when provenance tracking is enabled, as we need to record provenance entries during processing.
	if !atmosConfig.TrackProvenance {
		// Check cache first.
		if cachedConfig, cachedBaseComponents, found := getCachedBaseComponentConfig(cacheKey); found {
			*baseComponentConfig = *cachedConfig
			*baseComponents = *cachedBaseComponents
			return nil
		}
	}

	// Process normally if not cached.
	visited := make(map[string]bool)
	err := processBaseComponentConfigInternal(
		atmosConfig,
		initialMergeConfig,
		baseComponentConfig,
		allComponentsMap,
		component,
		stack,
		baseComponent,
		componentBasePath,
		checkBaseComponentExists,
		baseComponents,
		visited,
	)
	if err != nil {
		return err
	}

	// Store result in cache after processing.
	cacheBaseComponentConfig(cacheKey, baseComponentConfig)
	return nil
}

// processBaseComponentConfigInternal is the internal recursive implementation.
//
// initialMergeConfig carries the effective AtmosConfiguration for the target component.
// At each level the function updates it with the current base component's settings so
// that settings.list_merge_strategy declared on any component in the inheritance chain
// is applied when merging that component's lists (issue #2396).
//
//nolint:gocognit,revive,cyclop,funlen
func processBaseComponentConfigInternal(
	atmosConfig *schema.AtmosConfiguration,
	initialMergeConfig *schema.AtmosConfiguration,
	baseComponentConfig *schema.BaseComponentConfig,
	allComponentsMap map[string]any,
	component string,
	stack string,
	baseComponent string,
	componentBasePath string,
	checkBaseComponentExists bool,
	baseComponents *[]string,
	visited map[string]bool,
) error {
	if component == baseComponent {
		return nil
	}

	// Cycle detection: check if we've already visited this (component, baseComponent) pair
	// on the current DFS path. The defer delete ensures entries are cleaned up on backtrack,
	// so diamond inheritance (shared ancestor reached via sibling branches) is not falsely
	// flagged as circular.
	visitKey := component + ":" + baseComponent
	if visited[visitKey] {
		return fmt.Errorf("%w: '%s' -> '%s' in the stack '%s'",
			errUtils.ErrCircularComponentInheritance, component, baseComponent, stack)
	}
	visited[visitKey] = true
	defer delete(visited, visitKey)

	var baseComponentVars map[string]any
	var baseComponentSettings map[string]any
	var baseComponentEnv map[string]any
	var baseComponentAuth map[string]any
	var baseComponentSecrets map[string]any
	var baseComponentDependencies map[string]any
	var baseComponentLocals map[string]any
	var baseComponentProviders map[string]any
	var baseComponentHooks map[string]any
	var baseComponentTest map[string]any
	var baseComponentMocks map[string]any
	var baseComponentGenerate map[string]any
	var baseComponentFlags map[string]any
	var baseComponentCommand string
	var baseComponentProvider string
	var baseComponentPaths any
	var baseComponentManifests any
	var baseComponentValidate any
	var baseComponentPlugins any
	var baseComponentRender map[string]any
	var baseComponentHelm map[string]any
	var baseComponentCloudFormation map[string]any
	var baseComponentBackendType string
	var baseComponentBackendSection map[string]any
	var baseComponentRemoteStateBackendType string
	var baseComponentRemoteStateBackendSection map[string]any
	var baseComponentSourceSection map[string]any
	var baseComponentProvisionSection map[string]any
	var baseComponentRetry map[string]any
	var baseComponentMap map[string]any
	var ok bool

	*baseComponents = append(*baseComponents, baseComponent)

	if baseComponentSection, baseComponentSectionExist := allComponentsMap[baseComponent]; baseComponentSectionExist {
		baseComponentMap, ok = baseComponentSection.(map[string]any)
		if !ok {
			// Depending on the code and libraries, the section can have different map types: map[string]any or map[string]any
			// We try to convert to both
			baseComponentMapOfStrings, ok := baseComponentSection.(map[string]any)
			if !ok {
				return fmt.Errorf("%w for the base component '%s' of the component '%s' in the stack '%s'",
					errUtils.ErrInvalidBaseComponentConfig, baseComponent, component, stack)
			}
			baseComponentMap = baseComponentMapOfStrings
		}

		// Sections set to `!unset` are treated as absent at this level, and the values
		// accumulated from lower levels are dropped after the ancestors are processed below.
		var unsetSections []string
		explicitTags, policyErr := u.ExplicitYAMLTags(atmosConfig)
		if policyErr != nil {
			return policyErr
		}
		baseComponentMap, unsetSections = splitUnsetSections(baseComponentMap, explicitTags)

		// First, process the base component(s) of this base component.
		// Skip component chain resolution for abstract components — their metadata.component
		// is a pointer to the Terraform directory but should not trigger inheritance traversal.
		// Following it on processed data (where mergeComponentConfigurations has promoted
		// metadata.component to a top-level "component" key) can create circular references.
		isAbstract := isAbstractComponent(baseComponentMap)
		if !isAbstract {
			if baseComponentOfBaseComponent, baseComponentOfBaseComponentExist := baseComponentMap["component"]; baseComponentOfBaseComponentExist {
				baseComponentOfBaseComponentString, ok := baseComponentOfBaseComponent.(string)
				if !ok {
					return fmt.Errorf("%w 'component:' of the component '%s' in the stack '%s'",
						errUtils.ErrInvalidComponentAttribute, baseComponent, stack)
				}

				err := processBaseComponentConfigInternal(
					atmosConfig,
					initialMergeConfig,
					baseComponentConfig,
					allComponentsMap,
					baseComponent,
					stack,
					baseComponentOfBaseComponentString,
					componentBasePath,
					checkBaseComponentExists,
					baseComponents,
					visited,
				)
				if err != nil {
					return err
				}
			}
		}

		// Base component metadata.
		// This is per component, not deep-merged and not inherited from base components and globals.
		componentMetadata := map[string]any{}
		if i, ok := baseComponentMap["metadata"]; ok {
			componentMetadata, ok = i.(map[string]any)
			if !ok {
				return fmt.Errorf("%w '%s.metadata' in the stack '%s'", errUtils.ErrInvalidComponentMetadata, component, stack)
			}

			if inheritList, inheritListExist := componentMetadata[cfg.InheritsSectionName].([]any); inheritListExist {
				for _, v := range inheritList {
					baseComponentFromInheritList, ok := v.(string)
					if !ok {
						return fmt.Errorf("%w '%s.metadata.inherits' in the stack '%s'", errUtils.ErrInvalidComponentMetadataInherits, component, stack)
					}

					if _, ok := allComponentsMap[baseComponentFromInheritList]; !ok {
						if checkBaseComponentExists {
							errorMessage := fmt.Sprintf(
								"The component '%[1]s' in the stack manifest '%[2]s' inherits from '%[3]s' "+
									"(using 'metadata.inherits'), but '%[3]s' is not defined in any of the config files for the stack '%[2]s'",
								component,
								stack,
								baseComponentFromInheritList,
							)
							return errors.New(errorMessage)
						}
					}

					// Process the baseComponentFromInheritList components recursively to find `componentInheritanceChain`.
					err := processBaseComponentConfigInternal(
						atmosConfig,
						initialMergeConfig,
						baseComponentConfig,
						allComponentsMap,
						component,
						stack,
						baseComponentFromInheritList,
						componentBasePath,
						checkBaseComponentExists,
						baseComponents,
						visited,
					)
					if err != nil {
						return err
					}
				}
			}
		}

		if baseComponentVarsSection, baseComponentVarsSectionExist := baseComponentMap[cfg.VarsSectionName]; baseComponentVarsSectionExist {
			baseComponentVars, ok = baseComponentVarsSection.(map[string]any)
			if !ok {
				return fmt.Errorf("%w: '%s.vars' in the stack '%s'", errUtils.ErrInvalidVarsSection, baseComponent, stack)
			}
		}

		if baseComponentSettingsSection, baseComponentSettingsSectionExist := baseComponentMap[cfg.SettingsSectionName]; baseComponentSettingsSectionExist {
			baseComponentSettings, ok = baseComponentSettingsSection.(map[string]any)
			if !ok {
				return fmt.Errorf("%w: '%s.settings' in the stack '%s'", errUtils.ErrInvalidSettingsSection, baseComponent, stack)
			}
		}

		if baseComponentEnvSection, baseComponentEnvSectionExist := baseComponentMap[cfg.EnvSectionName]; baseComponentEnvSectionExist {
			baseComponentEnv, ok = baseComponentEnvSection.(map[string]any)
			if !ok {
				return fmt.Errorf("%w: '%s.env' in the stack '%s'", errUtils.ErrInvalidEnvSection, baseComponent, stack)
			}
		}

		if baseComponentAuthSection, baseComponentAuthSectionExist := baseComponentMap[cfg.AuthSectionName]; baseComponentAuthSectionExist {
			baseComponentAuth, ok = baseComponentAuthSection.(map[string]any)
			if !ok {
				return fmt.Errorf("%w: '%s.auth' in the stack '%s'", errUtils.ErrInvalidAuthSection, baseComponent, stack)
			}
		}

		if baseComponentSecretsSection, baseComponentSecretsSectionExist := baseComponentMap[cfg.SecretsSectionName]; baseComponentSecretsSectionExist {
			baseComponentSecrets, ok = baseComponentSecretsSection.(map[string]any)
			if !ok {
				return fmt.Errorf("%w: '%s.secrets' in the stack '%s'", errUtils.ErrInvalidComponentSecrets, baseComponent, stack)
			}
		}

		if baseComponentDependenciesSection, baseComponentDependenciesSectionExist := baseComponentMap[cfg.DependenciesSectionName]; baseComponentDependenciesSectionExist {
			baseComponentDependencies, ok = baseComponentDependenciesSection.(map[string]any)
			if !ok {
				return fmt.Errorf("%w: '%s.dependencies' in the stack '%s'", errUtils.ErrInvalidComponentDependencies, baseComponent, stack)
			}
		}

		if baseComponentLocalsSection, baseComponentLocalsSectionExist := baseComponentMap[cfg.LocalsSectionName]; baseComponentLocalsSectionExist {
			baseComponentLocals, ok = baseComponentLocalsSection.(map[string]any)
			if !ok {
				return fmt.Errorf("%w: '%s.locals' in the stack '%s'", errUtils.ErrInvalidComponentLocals, baseComponent, stack)
			}
		}

		if baseComponentProvidersSection, baseComponentProvidersSectionExist := baseComponentMap[cfg.ProvidersSectionName]; baseComponentProvidersSectionExist {
			baseComponentProviders, ok = baseComponentProvidersSection.(map[string]any)
			if !ok {
				return fmt.Errorf("%w '%s.providers' in the stack '%s'", errUtils.ErrInvalidComponentProviders, baseComponent, stack)
			}
		}

		// Base component required_providers (DEV-3124).
		var baseComponentRequiredProviders map[string]any
		if baseComponentRequiredProvidersSection, baseComponentRequiredProvidersSectionExist := baseComponentMap[cfg.RequiredProvidersSectionName]; baseComponentRequiredProvidersSectionExist {
			baseComponentRequiredProviders, ok = baseComponentRequiredProvidersSection.(map[string]any)
			if !ok {
				return fmt.Errorf("%w '%s.required_providers' in the stack '%s'", errUtils.ErrInvalidComponentRequiredProviders, baseComponent, stack)
			}
		}

		// Base component required_version (DEV-3124).
		var baseComponentRequiredVersion string
		if baseComponentRequiredVersionSection, baseComponentRequiredVersionSectionExist := baseComponentMap[cfg.RequiredVersionSectionName]; baseComponentRequiredVersionSectionExist {
			baseComponentRequiredVersion, ok = baseComponentRequiredVersionSection.(string)
			if !ok {
				return fmt.Errorf("%w '%s.required_version' in the stack '%s'", errUtils.ErrInvalidComponentRequiredVersion, baseComponent, stack)
			}
		}

		if baseComponentHooksSection, baseComponentHooksSectionExist := baseComponentMap[cfg.HooksSectionName]; baseComponentHooksSectionExist {
			baseComponentHooks, ok = baseComponentHooksSection.(map[string]any)
			if !ok {
				return fmt.Errorf("%w '%s.hooks' in the stack '%s'", errUtils.ErrInvalidComponentHooks, baseComponent, stack)
			}
		}

		if baseComponentTestSection, baseComponentTestSectionExist := baseComponentMap[cfg.TestSectionName]; baseComponentTestSectionExist {
			baseComponentTest, ok = baseComponentTestSection.(map[string]any)
			if !ok {
				return fmt.Errorf("%w '%s.test' in the stack '%s'", errUtils.ErrInvalidConfig, baseComponent, stack)
			}
		}

		if baseComponentMocksSection, baseComponentMocksSectionExist := baseComponentMap[cfg.MocksSectionName]; baseComponentMocksSectionExist {
			baseComponentMocks, ok = baseComponentMocksSection.(map[string]any)
			if !ok {
				return fmt.Errorf("%w '%s.mocks' in the stack '%s'", errUtils.ErrInvalidConfig, baseComponent, stack)
			}
		}

		if baseComponentGenerateSection, baseComponentGenerateSectionExist := baseComponentMap[cfg.GenerateSectionName]; baseComponentGenerateSectionExist {
			baseComponentGenerate, ok = baseComponentGenerateSection.(map[string]any)
			if !ok {
				return fmt.Errorf("%w '%s.generate' in the stack '%s'", errUtils.ErrInvalidComponentGenerate, baseComponent, stack)
			}
		}

		if baseComponentFlagsSection, baseComponentFlagsSectionExist := baseComponentMap[cfg.FlagsSectionName]; baseComponentFlagsSectionExist {
			baseComponentFlags, ok = baseComponentFlagsSection.(map[string]any)
			if !ok {
				return fmt.Errorf("%w '%s.flags' in the stack '%s'", errUtils.ErrInvalidComponentFlags, baseComponent, stack)
			}
		}

		if baseComponentProviderSection, baseComponentProviderSectionExist := baseComponentMap[cfg.ProviderSectionName]; baseComponentProviderSectionExist {
			baseComponentProvider, ok = baseComponentProviderSection.(string)
			if !ok {
				return fmt.Errorf("%w '%s.provider' in the stack '%s'", errUtils.ErrInvalidConfig, baseComponent, stack)
			}
		}

		if baseComponentPathsSection, baseComponentPathsSectionExist := baseComponentMap[cfg.PathsSectionName]; baseComponentPathsSectionExist {
			baseComponentPaths = baseComponentPathsSection
		}

		if baseComponentManifestsSection, baseComponentManifestsSectionExist := baseComponentMap[cfg.ManifestsSectionName]; baseComponentManifestsSectionExist {
			baseComponentManifests = baseComponentManifestsSection
		}

		if baseComponentValidateSection, baseComponentValidateSectionExist := baseComponentMap[cfg.ValidateSectionName]; baseComponentValidateSectionExist {
			baseComponentValidate = baseComponentValidateSection
		}

		if baseComponentPluginsSection, baseComponentPluginsSectionExist := baseComponentMap[cfg.PluginsSectionName]; baseComponentPluginsSectionExist {
			baseComponentPlugins = baseComponentPluginsSection
		}

		if baseComponentRenderSection, baseComponentRenderSectionExist := baseComponentMap[cfg.RenderSectionName]; baseComponentRenderSectionExist {
			baseComponentRender, ok = baseComponentRenderSection.(map[string]any)
			if !ok {
				return fmt.Errorf("%w '%s.render' in the stack '%s'", errUtils.ErrInvalidConfig, baseComponent, stack)
			}
		}

		// Base component native Helm fields (chart, values, etc.).
		baseComponentHelm = extractHelmComponentSection(baseComponentMap)

		// Base component native aws/cloudformation fields (template, parameters, etc.).
		baseComponentCloudFormation = extractCloudFormationComponentSection(baseComponentMap)

		// Base component backend
		if i, ok2 := baseComponentMap[cfg.BackendTypeSectionName]; ok2 {
			baseComponentBackendType, ok = i.(string)
			if !ok {
				return fmt.Errorf("%w '%s.backend_type' in the stack '%s'", errUtils.ErrInvalidComponentBackendType, baseComponent, stack)
			}
		}

		if i, ok2 := baseComponentMap[cfg.BackendSectionName]; ok2 {
			baseComponentBackendSection, ok = i.(map[string]any)
			if !ok {
				return fmt.Errorf("%w '%s.backend' in the stack '%s'", errUtils.ErrInvalidComponentBackend, baseComponent, stack)
			}
		}

		// Base component remote state backend
		if i, ok2 := baseComponentMap[cfg.RemoteStateBackendTypeSectionName]; ok2 {
			baseComponentRemoteStateBackendType, ok = i.(string)
			if !ok {
				return fmt.Errorf("%w '%s.remote_state_backend_type' in the stack '%s'", errUtils.ErrInvalidComponentRemoteStateBackendType, baseComponent, stack)
			}
		}

		if i, ok2 := baseComponentMap[cfg.RemoteStateBackendSectionName]; ok2 {
			baseComponentRemoteStateBackendSection, ok = i.(map[string]any)
			if !ok {
				return fmt.Errorf("%w '%s.remote_state_backend' in the stack '%s'", errUtils.ErrInvalidComponentRemoteStateBackend, baseComponent, stack)
			}
		}

		// Base component source (when source inheritance is enabled).
		if atmosConfig.Stacks.Inherit.IsSourceInheritanceEnabled() {
			if i, ok2 := baseComponentMap[cfg.SourceSectionName]; ok2 {
				baseComponentSourceSection, ok = normalizeComponentSourceSection(i)
				if !ok {
					return fmt.Errorf("%w '%s.source' in the stack '%s'", errUtils.ErrInvalidComponentSource, baseComponent, stack)
				}
			}
		}

		// Base component provision (when source inheritance is enabled).
		// Provision follows the same inheritance rules as source.
		if atmosConfig.Stacks.Inherit.IsSourceInheritanceEnabled() {
			if i, ok2 := baseComponentMap[cfg.ProvisionSectionName]; ok2 {
				baseComponentProvisionSection, ok = i.(map[string]any)
				if !ok {
					return fmt.Errorf("%w '%s.provision' in the stack '%s'", errUtils.ErrInvalidComponentProvision, baseComponent, stack)
				}
			}
		}

		// Base component `command`
		if baseComponentCommandSection, baseComponentCommandSectionExist := baseComponentMap[cfg.CommandSectionName]; baseComponentCommandSectionExist {
			baseComponentCommand, ok = baseComponentCommandSection.(string)
			if !ok {
				return fmt.Errorf("%w '%s.command' in the stack '%s'", errUtils.ErrInvalidComponentCommand, baseComponent, stack)
			}
		}

		// Base component `retry` — abstract components can define defaults that concrete
		// components inherit and override.
		if i, ok2 := baseComponentMap[cfg.RetrySectionName]; ok2 {
			baseComponentRetry, ok = i.(map[string]any)
			if !ok {
				return fmt.Errorf("%w '%s.retry' in the stack '%s'", errUtils.ErrInvalidConfig, baseComponent, stack)
			}
		}

		if len(baseComponentConfig.FinalBaseComponentName) == 0 {
			baseComponentConfig.FinalBaseComponentName = baseComponent
		}

		// Determine the effective merge config for this inheritance level.
		// settings.list_merge_strategy declared on the base component (or passed in via
		// initialMergeConfig from the target component) controls how list-valued sections
		// are merged when accumulating the inheritance chain (issue #2396, PR #2480).
		// The raw baseComponentSettings are consulted here — before they are themselves
		// merged — so the strategy always comes from the original YAML, not a previously
		// merged value that may have been overwritten.
		levelMergeConfig := effectiveAtmosConfig(initialMergeConfig, baseComponentSettings)

		clearUnsetBaseComponentSections(baseComponentConfig, unsetSections)

		// Base component `vars`
		merged, err := m.Merge(levelMergeConfig, []map[string]any{baseComponentConfig.BaseComponentVars, baseComponentVars})
		if err != nil {
			return err
		}
		baseComponentConfig.BaseComponentVars = merged

		// Base component `settings`
		merged, err = m.Merge(levelMergeConfig, []map[string]any{baseComponentConfig.BaseComponentSettings, baseComponentSettings})
		if err != nil {
			return err
		}
		baseComponentConfig.BaseComponentSettings = merged

		// Base component `env`
		merged, err = m.Merge(levelMergeConfig, []map[string]any{baseComponentConfig.BaseComponentEnv, baseComponentEnv})
		if err != nil {
			return err
		}
		baseComponentConfig.BaseComponentEnv = merged

		// Base component `auth`
		merged, err = m.Merge(levelMergeConfig, []map[string]any{baseComponentConfig.BaseComponentAuth, baseComponentAuth})
		if err != nil {
			return err
		}
		baseComponentConfig.BaseComponentAuth = merged

		// Base component `secrets` — abstract/base components can declare secrets that concrete
		// components inherit (instance-scoped, like the rest of the component-level layers).
		merged, err = m.Merge(atmosConfig, []map[string]any{baseComponentConfig.BaseComponentSecrets, baseComponentSecrets})
		if err != nil {
			return err
		}
		baseComponentConfig.BaseComponentSecrets = merged

		// Base component `dependencies`
		merged, err = m.Merge(levelMergeConfig, []map[string]any{baseComponentConfig.BaseComponentDependencies, baseComponentDependencies})
		if err != nil {
			return err
		}
		baseComponentConfig.BaseComponentDependencies = merged

		// Base component `locals` (for template processing, not passed to terraform/helmfile).
		merged, err = m.Merge(levelMergeConfig, []map[string]any{baseComponentConfig.BaseComponentLocals, baseComponentLocals})
		if err != nil {
			return err
		}
		baseComponentConfig.BaseComponentLocals = merged

		// Base component `metadata` (when metadata inheritance is enabled).
		// Merge all metadata fields except 'inherits' and 'type'.
		// - 'inherits' is the meta-property defining inheritance, not inherited itself.
		// - 'type' is per-component and should not be inherited.
		if atmosConfig.Stacks.Inherit.IsMetadataInheritanceEnabled() {
			baseMetadataForMerge := make(map[string]any)
			for k, v := range componentMetadata {
				// Skip 'inherits' - it's the meta-property defining inheritance, not inherited itself.
				if k == cfg.InheritsSectionName {
					continue
				}
				// Skip 'type' - component type is per-component, not inherited.
				if k == "type" {
					continue
				}
				baseMetadataForMerge[k] = v
			}
			merged, err = m.Merge(levelMergeConfig, []map[string]any{baseComponentConfig.BaseComponentMetadata, baseMetadataForMerge})
			if err != nil {
				return err
			}
			baseComponentConfig.BaseComponentMetadata = merged
		}

		// Base component `providers`
		merged, err = m.Merge(levelMergeConfig, []map[string]any{baseComponentConfig.BaseComponentProviders, baseComponentProviders})
		if err != nil {
			return err
		}
		baseComponentConfig.BaseComponentProviders = merged

		// Base component `required_providers` (DEV-3124).
		merged, err = m.Merge(levelMergeConfig, []map[string]any{baseComponentConfig.BaseComponentRequiredProviders, baseComponentRequiredProviders})
		if err != nil {
			return err
		}
		baseComponentConfig.BaseComponentRequiredProviders = merged

		// Base component `required_version` (DEV-3124).
		// String values are not merged - the most specific value wins.
		if baseComponentRequiredVersion != "" {
			baseComponentConfig.BaseComponentRequiredVersion = baseComponentRequiredVersion
		}

		// Base component `hooks`
		merged, err = m.Merge(levelMergeConfig, []map[string]any{baseComponentConfig.BaseComponentHooks, baseComponentHooks})
		if err != nil {
			return err
		}
		baseComponentConfig.BaseComponentHooks = merged

		// Base component `test`
		merged, err = m.Merge(levelMergeConfig, []map[string]any{baseComponentConfig.BaseComponentTest, baseComponentTest})
		if err != nil {
			return err
		}
		baseComponentConfig.BaseComponentTest = merged

		// Base component `mocks` are literal output fixtures and inherit like
		// other map sections; the concrete component wins on key conflicts.
		merged, err = m.Merge(levelMergeConfig, []map[string]any{baseComponentConfig.BaseComponentMocks, baseComponentMocks})
		if err != nil {
			return err
		}
		baseComponentConfig.BaseComponentMocks = merged

		// Base component `generate`
		merged, err = m.Merge(levelMergeConfig, []map[string]any{baseComponentConfig.BaseComponentGenerate, baseComponentGenerate})
		if err != nil {
			return err
		}
		baseComponentConfig.BaseComponentGenerate = merged

		// Base component `flags`
		merged, err = m.Merge(levelMergeConfig, []map[string]any{baseComponentConfig.BaseComponentFlags, baseComponentFlags})
		if err != nil {
			return err
		}
		baseComponentConfig.BaseComponentFlags = merged

		// Base component `provider`
		if baseComponentProvider != "" {
			baseComponentConfig.BaseComponentProvider = baseComponentProvider
		}

		// Base component `paths`
		mergedAny, err := mergeComponentAnySection(levelMergeConfig, cfg.PathsSectionName, baseComponentConfig.BaseComponentPaths, baseComponentPaths)
		if err != nil {
			return err
		}
		baseComponentConfig.BaseComponentPaths = mergedAny

		// Base component `manifests`
		mergedAny, err = mergeComponentAnySection(levelMergeConfig, cfg.ManifestsSectionName, baseComponentConfig.BaseComponentManifests, baseComponentManifests)
		if err != nil {
			return err
		}
		baseComponentConfig.BaseComponentManifests = mergedAny

		// Base component `validate`.
		mergedAny, err = mergeComponentAnySection(levelMergeConfig, cfg.ValidateSectionName, baseComponentConfig.BaseComponentValidate, baseComponentValidate)
		if err != nil {
			return err
		}
		baseComponentConfig.BaseComponentValidate = mergedAny

		// Base component `plugins` (Helm CLI plugins list).
		mergedAny, err = mergeComponentAnySection(levelMergeConfig, cfg.PluginsSectionName, baseComponentConfig.BaseComponentPlugins, baseComponentPlugins)
		if err != nil {
			return err
		}
		baseComponentConfig.BaseComponentPlugins = mergedAny

		// Base component `render`
		merged, err = m.Merge(levelMergeConfig, []map[string]any{baseComponentConfig.BaseComponentRender, baseComponentRender})
		if err != nil {
			return err
		}
		baseComponentConfig.BaseComponentRender = merged

		// Base component native Helm fields.
		merged, err = m.Merge(levelMergeConfig, []map[string]any{baseComponentConfig.BaseComponentHelm, baseComponentHelm})
		if err != nil {
			return err
		}
		baseComponentConfig.BaseComponentHelm = merged

		// Base component native aws/cloudformation fields.
		merged, err = m.Merge(levelMergeConfig, []map[string]any{baseComponentConfig.BaseComponentCloudFormation, baseComponentCloudFormation})
		if err != nil {
			return err
		}
		baseComponentConfig.BaseComponentCloudFormation = merged

		// Base component `command`
		baseComponentConfig.BaseComponentCommand = baseComponentCommand

		// Base component `backend_type`
		baseComponentConfig.BaseComponentBackendType = baseComponentBackendType

		// Base component `backend`
		merged, err = m.Merge(levelMergeConfig, []map[string]any{baseComponentConfig.BaseComponentBackendSection, baseComponentBackendSection})
		if err != nil {
			return err
		}
		baseComponentConfig.BaseComponentBackendSection = merged

		// Base component `remote_state_backend_type`
		baseComponentConfig.BaseComponentRemoteStateBackendType = baseComponentRemoteStateBackendType

		// Base component `remote_state_backend`
		merged, err = m.Merge(levelMergeConfig, []map[string]any{baseComponentConfig.BaseComponentRemoteStateBackendSection, baseComponentRemoteStateBackendSection})
		if err != nil {
			return err
		}
		baseComponentConfig.BaseComponentRemoteStateBackendSection = merged

		// Base component `source` (when source inheritance is enabled).
		if atmosConfig.Stacks.Inherit.IsSourceInheritanceEnabled() {
			merged, err = m.Merge(levelMergeConfig, []map[string]any{baseComponentConfig.BaseComponentSourceSection, baseComponentSourceSection})
			if err != nil {
				return err
			}
			baseComponentConfig.BaseComponentSourceSection = merged
		}

		// Base component `provision` (when source inheritance is enabled).
		// Provision follows the same inheritance rules as source.
		if atmosConfig.Stacks.Inherit.IsSourceInheritanceEnabled() {
			merged, err = m.Merge(levelMergeConfig, []map[string]any{baseComponentConfig.BaseComponentProvisionSection, baseComponentProvisionSection})
			if err != nil {
				return err
			}
			baseComponentConfig.BaseComponentProvisionSection = merged
		}

		// Base component `retry` — deep-merge so multi-level inheritance composes correctly.
		merged, err = m.Merge(levelMergeConfig, []map[string]any{baseComponentConfig.BaseComponentRetry, baseComponentRetry})
		if err != nil {
			return err
		}
		baseComponentConfig.BaseComponentRetry = merged

		baseComponentConfig.ComponentInheritanceChain = u.UniqueStrings(append([]string{baseComponent}, baseComponentConfig.ComponentInheritanceChain...))
	} else {
		if checkBaseComponentExists {
			// Check if the base component exists as Terraform/Helmfile component
			// If it does exist, don't throw errors if it is not defined in YAML config
			componentPath := filepath.Join(componentBasePath, baseComponent)
			componentPathExists, err := u.IsDirectory(componentPath)
			if err != nil || !componentPathExists {
				return fmt.Errorf("%w: the component %q inherits from the base component %q (using 'component:' attribute), but %q is not defined in any of the YAML config files for the stack %q",
					errUtils.ErrInvalidBaseComponentConfig, component, baseComponent, baseComponent, stack)
			}
		}
	}

	return nil
}

// FindComponentsDerivedFromBaseComponents finds all components that derive from the given base components.
func FindComponentsDerivedFromBaseComponents(
	stack string,
	allComponents map[string]any,
	baseComponents []string,
) ([]string, error) {
	defer perf.Track(nil, "exec.FindComponentsDerivedFromBaseComponents")()

	res := []string{}

	for component, compSection := range allComponents {
		componentSection, ok := compSection.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%w '%s' in the file '%s'", errUtils.ErrInvalidComponentsSection, component, stack)
		}

		if base, baseComponentExist := componentSection[cfg.ComponentSectionName]; baseComponentExist {
			baseComponent, ok := base.(string)
			if !ok {
				return nil, fmt.Errorf("%w 'component' of the component '%s' in the file '%s'", errUtils.ErrInvalidComponentAttribute, component, stack)
			}

			if baseComponent != "" && slices.Contains(baseComponents, baseComponent) {
				res = append(res, component)
			}
		}
	}

	return res, nil
}
