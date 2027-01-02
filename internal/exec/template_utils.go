package exec

import (
	"context"
	"fmt"
	"os"
	"text/template"
	"text/template/parse"
	"time"

	"github.com/go-viper/mapstructure/v2"
	"github.com/samber/lo"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth/templatesource"
	cfgpkg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/function/literalsource"
	"github.com/cloudposse/atmos/pkg/function/starlarksource"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/merge"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	atmostmpl "github.com/cloudposse/atmos/pkg/template"
	"github.com/cloudposse/atmos/pkg/template/datasource"
	"github.com/cloudposse/atmos/pkg/template/delimiters"
	templatepolicy "github.com/cloudposse/atmos/pkg/template/policy"
	"github.com/cloudposse/atmos/pkg/template/render"
	atmosyaml "github.com/cloudposse/atmos/pkg/yaml"
)

const (
	logKeyTemplate = "template"

	// Datasource timeout applied when neither `atmos.yaml` nor the stack
	// manifest's `settings.templates.settings` sets `gomplate.timeout`.
	defaultDatasourceTimeoutSeconds = 5
)

// missingKeyOption maps the "ignore missing template values" switch to the
// text/template "missingkey" option. With it off, a template that indexes a map
// with a key that is not present fails, e.g.:
//
//	template: catalog/terraform/eks_cluster_tmpl_hierarchical.yaml:17:12: executing "catalog/terraform/eks_cluster_tmpl_hierarchical.yaml" at <.flavor>: map has no entry for key "flavor"
func missingKeyOption(ignoreMissingTemplateValues bool) string {
	if ignoreMissingTemplateValues {
		return render.MissingKeyDefault
	}
	return render.MissingKeyError
}

// ProcessTmpl parses and executes Go templates in decoded scalar or arbitrary text.
// YAML source protection is enabled separately by manifest callers.
func ProcessTmpl(
	atmosConfig *schema.AtmosConfiguration,
	tmplName string,
	tmplValue string,
	tmplData any,
	ignoreMissingTemplateValues bool,
) (rendered string, renderErr error) {
	defer perf.Track(atmosConfig, "exec.ProcessTmpl")()

	return processTmpl(atmosConfig, &tmplInput{name: tmplName, value: tmplValue, data: tmplData, ignoreMissing: ignoreMissingTemplateValues})
}

// ProcessStackNameTmpl renders a stack name with the project's naming delimiters.
func ProcessStackNameTmpl(config *schema.AtmosConfiguration, name, source string, data any, ignoreMissing bool) (string, error) {
	defer perf.Track(config, "exec.ProcessStackNameTmpl")()

	return renderStackNameTemplate(config, &tmplInput{name: name, value: source, data: data, ignoreMissing: ignoreMissing})
}

func renderStackNameTemplate(config *schema.AtmosConfiguration, input *tmplInput) (string, error) {
	delims, err := delimiters.ForStackName(config)
	if err != nil {
		return "", err
	}
	input.delims = delims
	return processTmpl(config, input)
}

// ProcessTmplFromFile is ProcessTmpl for a template read from file: the file names the template
// and is the source policy admission attributes its function calls to. ProcessTmpl's name is
// only a label, so its calls have unknown provenance.
func ProcessTmplFromFile(
	atmosConfig *schema.AtmosConfiguration,
	file string,
	tmplValue string,
	tmplData any,
	ignoreMissingTemplateValues bool,
) (rendered string, renderErr error) {
	defer perf.Track(atmosConfig, "exec.ProcessTmplFromFile")()

	return processTmpl(atmosConfig, &tmplInput{name: file, sourceFile: file, value: tmplValue, data: tmplData, ignoreMissing: ignoreMissingTemplateValues})
}

// ProcessStepTmpl is ProcessTmpl for workflow, custom-command, and hook step templates: the text is
// parsed with the supplied delimiters (see delimiters.ForSteps) instead of the default "{{" and "}}".
func ProcessStepTmpl(
	atmosConfig *schema.AtmosConfiguration,
	tmplName string,
	tmplValue string,
	tmplData any,
	delims delimiters.Delimiters,
) (rendered string, renderErr error) {
	defer perf.Track(atmosConfig, "exec.ProcessStepTmpl")()

	return processTmpl(atmosConfig, &tmplInput{name: tmplName, value: tmplValue, data: tmplData, delims: delims, stepSource: true})
}

// tmplInput describes a template to render with processTmpl.
type tmplInput struct {
	prepare func(*template.Template)
	name    string
	value   string
	data    any
	// delims is the delimiter pair the template is parsed with. The zero value is the default "{{" and "}}".
	delims delimiters.Delimiters
	// manifestLoadFile is set while a stack manifest (or a section of it) is rendered during stack
	// loading. atmos.Component then must not describe the target component: that loads every stack
	// manifest again, including the one being rendered, and recursed without limit. Plain
	// atmos.Component actions are left as template text for the later per-component render; other
	// forms fail with ErrComponentFuncDuringManifestLoad.
	manifestLoadFile string
	ignoreMissing    bool
	// skipComponentDeferral keeps the manifest-load guard active but evaluates Component calls
	// immediately so import paths, which have no later render pass, reject them.
	skipComponentDeferral bool
	// sourceFile is the manifest or file the template came from. Policy guards attribute the
	// template's function calls to it; when empty, the template name is used.
	sourceFile string
	// yamlSource enables native-tag shielding only for YAML documents, never decoded text.
	yamlSource bool
	// stepSource identifies executable step text, whose auth-shaped payloads are ordinary data.
	stepSource bool
}

// manifestLoadOnlyContextKeys returns the top-level keys of the manifest-load template context that
// the later per-component render does not have: file-scoped `locals` and import `context` values.
// The `vars`, `settings` and `env` sections are excluded because the component sections provide them.
func manifestLoadOnlyContextKeys(tmplData any) []string {
	ctxMap, ok := tmplData.(map[string]any)
	if !ok {
		return nil
	}

	keys := make([]string, 0, len(ctxMap))
	for key := range ctxMap {
		switch key {
		case cfgpkg.VarsSectionName, cfgpkg.SettingsSectionName, cfgpkg.EnvSectionName:
			continue
		}
		keys = append(keys, key)
	}

	return keys
}

// processTmpl parses and executes Go templates with the Gomplate, Sprig and Atmos function sets.
// A non-empty in.manifestLoadFile selects the manifest-load behavior.
func processTmpl(atmosConfig *schema.AtmosConfiguration, in *tmplInput) (string, error) {
	rendered, _, err := renderTemplate(atmosConfig, in)
	return rendered, err
}

// renderTemplate is processTmpl that also returns the text text/template parsed. Before rendering, the input is
// protected (auth, YAML literal, Starlark and encoded-literal sections are replaced with placeholders), so line and
// column positions in a template error refer to that text, not to in.value.
func renderTemplate(atmosConfig *schema.AtmosConfiguration, in *tmplInput) (rendered, parsedText string, renderErr error) {
	authSource, restoreAuthSource, authErr := protectAuthTemplateSource(in)
	if authErr != nil {
		return "", "", authErr
	}
	protectedInput := *in
	protectedInput.value = authSource
	protectedSource, restoreSource, protectErr := protectTemplateSource(&protectedInput)
	if protectErr != nil {
		return "", "", protectErr
	}
	defer func() {
		if renderErr == nil {
			rendered = restoreAuthSource(restoreSource(rendered))
		}
	}()

	tmplConfig := atmosConfig
	if tmplConfig == nil {
		tmplConfig = &schema.AtmosConfiguration{}
	}
	ctx := context.TODO()
	if lo.FromPtr(tmplConfig.Templates.Settings.Gomplate.Experimental) {
		ctx = render.WithExperimental(ctx)
	}

	// Gomplate, Sprig and Atmos template functions are attributed to the template's source file
	// for policy guards. The template name is only a label: resolving it as a path would let a
	// same-named local file (or the working directory's origin) lend it local provenance, so a
	// template without a known source file has unknown provenance.
	sourceFile := in.sourceFile
	sources := &render.Data{}

	effectiveDelims := in.delims.Normalize()
	protectedSource, restoreLiterals := literalsource.ProtectEncoded(protectedSource, effectiveDelims.Left, effectiveDelims.Right)
	parsedText = protectedSource

	result, err := render.New().Render(ctx, &render.Request{
		Name:       in.name,
		Text:       protectedSource,
		Data:       templateData(in.data, true),
		Funcs:      templateAtmosFuncs(tmplConfig, ctx, sources, in.manifestLoadFile),
		LeftDelim:  effectiveDelims.Left,
		RightDelim: effectiveDelims.Right,
		MissingKey: missingKeyOption(in.ignoreMissing),
		Sources:    sources,
		WrapFuncs:  templatepolicy.FuncsWrapper(sourceFile),
		Prepare:    prepareTmpl(in),
	})
	if err != nil {
		return "", parsedText, err
	}

	return restoreLiterals(result), parsedText, nil
}

// templateAtmosFuncs returns the Atmos template functions, with the manifest-load guard when a
// stack manifest is being loaded.
func templateAtmosFuncs(atmosConfig *schema.AtmosConfiguration, ctx context.Context, sources *render.Data, manifestLoadFile string) template.FuncMap {
	if manifestLoadFile != "" {
		return manifestLoadFuncMap(atmosConfig, &schema.ConfigAndStacksInfo{}, ctx, sources, manifestLoadFile)
	}
	return FuncMap(atmosConfig, &schema.ConfigAndStacksInfo{}, ctx, sources)
}

// prepareTmpl returns the parse-tree rewrite for in, or nil when there is none.
//
// While stack manifests are loading, atmos.Component actions are left as template text for the
// later per-component render (which runs after all manifests are loaded) and the rest of the
// manifest renders now. `locals` and import context values exist only in this pass, so they are
// resolved inside the deferred actions. Actions that cannot be deferred fail with
// ErrComponentFuncDuringManifestLoad.
func prepareTmpl(in *tmplInput) func(*template.Template) {
	deferComponents := in.manifestLoadFile != "" && !in.skipComponentDeferral
	if !deferComponents && in.prepare == nil {
		return nil
	}
	return func(t *template.Template) {
		if deferComponents {
			atmostmpl.DeferCalls(t.Tree, "atmos", "Component", in.data, manifestLoadOnlyContextKeys(in.data)...)
		}
		if in.prepare != nil {
			in.prepare(t)
		}
	}
}

// protectAuthTemplateSource defers credential templates in configuration, while executable steps
// retain their ordinary template evaluation even when their payloads contain auth-shaped data.
func protectAuthTemplateSource(in *tmplInput) (string, func(string) string, error) {
	if in.stepSource {
		return in.value, func(value string) string { return value }, nil
	}
	return templatesource.Protect(in.value)
}

// protectTemplateSource shields native YAML tags only when the caller has a YAML document.
// Encoded literal scalars are protected separately in every context, after delimiters resolve.
func protectTemplateSource(in *tmplInput) (string, func(string) string, error) {
	if !in.yamlSource {
		return in.value, func(value string) string { return value }, nil
	}
	literalProtected, restoreLiterals, err := literalsource.ProtectYAML(in.value)
	if err != nil {
		return "", nil, err
	}
	protected, restoreStarlark, err := starlarksource.Protect(literalProtected, in.name)
	if err != nil {
		return "", nil, err
	}
	return protected, func(value string) string { return restoreLiterals(restoreStarlark(value)) }, nil
}

// convertRawEnvToStringMap converts a raw env value (any) to map[string]string.
// Handles map[string]any (with non-string values skipped) and map[string]string.
// Returns nil if the input is nil, an unsupported type, or produces an empty map.
func convertRawEnvToStringMap(envRaw any) map[string]string {
	if envRaw == nil {
		return nil
	}

	result := make(map[string]string)

	switch env := envRaw.(type) {
	case map[string]any:
		for k, v := range env {
			if s, ok := v.(string); ok {
				result[k] = s
			}
		}
	case map[string]string:
		for k, v := range env {
			result[k] = v
		}
	}

	if len(result) == 0 {
		return nil
	}

	return result
}

// convertRawDelimitersToStringSlice converts a raw delimiters value (any) decoded from rendered
// YAML to []string, rejecting the whole value instead of silently dropping a bad element: e.g.
// `delimiters: ["<<", 1, ">>"]` must not become the valid-looking 2-item pair ["<<", ">>"], and
// `delimiters: [1, 2]` must not become an empty slice that resolveTemplateDelimiters' own
// empty-means-default fallback would then silently accept. A present-but-genuinely-empty
// sequence (`delimiters: []`) still returns a non-nil empty slice with no error (distinct from
// an absent key, which callers check separately via map key presence) so that fallback continues
// to apply to it specifically.
func convertRawDelimitersToStringSlice(delimitersRaw any) ([]string, error) {
	var raw []any

	switch delimiters := delimitersRaw.(type) {
	case []any:
		raw = delimiters
	case []string:
		for _, s := range delimiters {
			raw = append(raw, s)
		}
	default:
		return nil, fmt.Errorf("%w: 'delimiters' must be a list of strings, got %T", errUtils.ErrInvalidTemplateSettings, delimitersRaw)
	}

	result := make([]string, 0, len(raw))
	for _, v := range raw {
		s, ok := v.(string)
		if !ok || s == "" {
			return nil, fmt.Errorf("%w: 'delimiters' elements must be non-empty strings, got %#v", errUtils.ErrInvalidTemplateSettings, v)
		}
		result = append(result, s)
	}

	return result, nil
}

// extractEnvFromRawMap extracts the env map from a raw settings map[string]any.
// This is needed because mapstructure:"-" on TemplatesSettings.Env causes
// mapstructure.Decode to silently drop the env field.
// The path navigated is: templates -> settings -> env.
func extractEnvFromRawMap(settingsMap map[string]any) map[string]string {
	templates, ok := settingsMap["templates"].(map[string]any)
	if !ok {
		return nil
	}

	settings, ok := templates["settings"].(map[string]any)
	if !ok {
		return nil
	}

	envRaw, ok := settings["env"]
	if !ok {
		return nil
	}

	return convertRawEnvToStringMap(envRaw)
}

// savedEnvVar stores the original state of an environment variable for restore.
type savedEnvVar struct {
	value   string
	existed bool
}

// setEnvVarsWithRestore sets environment variables and returns a cleanup function
// that restores the original values. This prevents env pollution across components.
func setEnvVarsWithRestore(envVars map[string]string) (func(), error) {
	saved := make(map[string]savedEnvVar, len(envVars))

	for k := range envVars {
		if original, existed := os.LookupEnv(k); existed {
			saved[k] = savedEnvVar{value: original, existed: true}
		} else {
			saved[k] = savedEnvVar{existed: false}
		}
	}

	cleanup := func() {
		for k, original := range saved {
			if original.existed {
				os.Setenv(k, original.value)
			} else {
				os.Unsetenv(k)
			}
		}
	}

	for k, v := range envVars {
		if err := os.Setenv(k, v); err != nil {
			// Return cleanup for vars already set before the failure.
			return cleanup, err
		}
	}

	return cleanup, nil
}

// ProcessTmplWithDatasources parses and executes YAML document templates with datasources.
func ProcessTmplWithDatasources(
	atmosConfig *schema.AtmosConfiguration,
	configAndStacksInfo *schema.ConfigAndStacksInfo,
	settingsSection schema.Settings,
	tmplName string,
	tmplValue string,
	tmplData any,
	ignoreMissingTemplateValues bool,
) (rendered string, renderErr error) {
	defer perf.Track(atmosConfig, "exec.ProcessTmplWithDatasources")()

	authSource, restoreAuthSource, authErr := templatesource.Protect(tmplValue)
	if authErr != nil {
		return "", authErr
	}
	protectedSource, restoreSource, protectErr := protectTemplateSource(&tmplInput{
		name: tmplName, value: authSource, yamlSource: true,
	})
	if protectErr != nil {
		return "", protectErr
	}
	tmplValue = protectedSource
	var generatedAuthRestorers []func(string) string
	defer func() {
		if renderErr == nil {
			for index := len(generatedAuthRestorers) - 1; index >= 0; index-- {
				rendered = generatedAuthRestorers[index](rendered)
			}
			rendered = restoreAuthSource(restoreSource(rendered))
		}
	}()

	if !atmosConfig.Templates.Settings.Enabled {
		log.Debug("ProcessTmplWithDatasources: not processing templates since templating is disabled in 'atmos.yaml'", logKeyTemplate, tmplName)
		return tmplValue, nil
	}

	log.Trace("ProcessTmplWithDatasources", logKeyTemplate, tmplName)

	// Preserve env vars before mapstructure drops them.
	// mapstructure:"-" on TemplatesSettings.Env causes Decode to silently drop the field.
	// We extract env from both sources directly before the encode/decode/merge pipeline.
	cliEnv := atmosConfig.Templates.Settings.Env
	stackEnv := settingsSection.Templates.Settings.Env

	// Merge the template settings from `atmos.yaml` CLI config and from the stack manifests
	var cliConfigTemplateSettingsMap map[string]any
	var stackManifestTemplateSettingsMap map[string]any
	var templateSettings schema.TemplatesSettings

	err := mapstructure.Decode(atmosConfig.Templates.Settings, &cliConfigTemplateSettingsMap)
	if err != nil {
		return "", err
	}

	err = mapstructure.Decode(settingsSection.Templates.Settings, &stackManifestTemplateSettingsMap)
	if err != nil {
		return "", err
	}

	templateSettingsMerged, err := merge.Merge(atmosConfig, []map[string]any{cliConfigTemplateSettingsMap, stackManifestTemplateSettingsMap})
	if err != nil {
		return "", err
	}

	err = mapstructure.Decode(templateSettingsMerged, &templateSettings)
	if err != nil {
		return "", err
	}

	// Restore env vars that mapstructure dropped.
	// Stack manifest env overrides CLI config env (same precedence as the merge above).
	mergedEnv := make(map[string]string)
	for k, v := range cliEnv {
		mergedEnv[k] = v
	}
	for k, v := range stackEnv {
		mergedEnv[k] = v
	}
	if len(mergedEnv) > 0 {
		templateSettings.Env = mergedEnv
	}

	// mapstructure turns an unset stack-level timeout into 0, which the merge above lets
	// override the global timeout. Keep the global one unless the stack manifest sets its own.
	if settingsSection.Templates.Settings.Gomplate.Timeout == 0 {
		templateSettings.Gomplate.Timeout = atmosConfig.Templates.Settings.Gomplate.Timeout
	}

	// Number of processing evaluations/passes
	evaluations, _ := lo.Coalesce(atmosConfig.Templates.Settings.Evaluations, 1)
	result := tmplValue

	// effectiveDelimiters carries the resolved delimiter pair across evaluation passes. It
	// starts from the pre-merge struct fields directly (nil stack-level Delimiters means "not
	// set, defer to CLI config"; non-nil, including explicitly empty, means "stack decides" --
	// see the Delimiters comment below for why templateSettings.Delimiters itself isn't used
	// here), then is only overwritten when a pass's own rendered output explicitly declares a
	// "settings.templates.settings.delimiters" key -- so a template that introduces new
	// delimiters on its first pass has them honored on the next pass, without a pass that
	// renders no such section silently reverting to the original config.
	effectiveDelimiters := settingsSection.Templates.Settings.Delimiters
	if effectiveDelimiters == nil {
		effectiveDelimiters = atmosConfig.Templates.Settings.Delimiters
	}

	// Set environment variables for template processing before the loop.
	// Restore originals when the function returns.
	if len(templateSettings.Env) > 0 {
		cleanup, envErr := setEnvVarsWithRestore(templateSettings.Env)
		if envErr != nil {
			return "", envErr
		}
		defer cleanup()
	}

	// Track extra env keys introduced by the evaluation loop that weren't in the
	// initial set, so we can clean them up when the function returns.
	extraLoopKeys := make(map[string]struct{})
	defer func() {
		for k := range extraLoopKeys {
			os.Unsetenv(k)
		}
	}()

	for i := 0; i < evaluations; i++ {
		log.Trace("ProcessTmplWithDatasources", logKeyTemplate, tmplName, "evaluation", i+1)

		pass := &templatePass{
			atmosConfig:                 atmosConfig,
			configAndStacksInfo:         configAndStacksInfo,
			templateSettings:            &templateSettings,
			name:                        tmplName,
			text:                        result,
			data:                        tmplData,
			delimiters:                  effectiveDelimiters,
			ignoreMissingTemplateValues: ignoreMissingTemplateValues,
		}
		rendered, err := renderTemplatePass(pass)
		if err != nil {
			return "", err
		}
		rendered = retryWithEscapedSingleQuotes(pass, rendered)

		result = rendered
		// A pass can emit new identity configuration. Keep its credential expressions
		// opaque before parsing or evaluating that output again, restoring all layers
		// only after the final pass has completed.
		protectedAuthResult, restoreGeneratedAuth, authErr := templatesource.Protect(result)
		if authErr != nil {
			return "", authErr
		}
		if protectedAuthResult != result {
			generatedAuthRestorers = append(generatedAuthRestorers, restoreGeneratedAuth)
			result = protectedAuthResult
		}
		resultMap, err := atmosyaml.UnmarshalWithSources[schema.AtmosSectionMapType](result)
		if err != nil {
			return "", err
		}

		if resultMapSettings, ok := resultMap["settings"].(map[string]any); ok {
			if resultMapSettingsTemplates, ok := resultMapSettings["templates"].(map[string]any); ok {
				if resultMapSettingsTemplatesSettings, ok := resultMapSettingsTemplates["settings"].(map[string]any); ok {
					// Extract env before mapstructure drops it.
					resultEnv := convertRawEnvToStringMap(resultMapSettingsTemplatesSettings["env"])

					// Validate delimiters before mapstructure.Decode below: a malformed
					// `settings.templates.settings.delimiters` value (e.g. a non-string
					// element) would otherwise surface as mapstructure's raw internal decode
					// error instead of the same ErrInvalidTemplateSettings message
					// resolveTemplateDelimiters gives for the same class of problem.
					var newDelimiters []string
					rawDelimiters, hasDelimiters := resultMapSettingsTemplatesSettings["delimiters"]
					if hasDelimiters {
						var convErr error
						newDelimiters, convErr = convertRawDelimitersToStringSlice(rawDelimiters)
						if convErr != nil {
							return "", convErr
						}
					}

					err = mapstructure.Decode(resultMapSettingsTemplatesSettings, &templateSettings)
					if err != nil {
						return "", err
					}

					// Restore env after mapstructure dropped it.
					// Also update OS env vars for the next evaluation pass.
					if len(resultEnv) > 0 {
						templateSettings.Env = resultEnv
						for k, v := range resultEnv {
							os.Setenv(k, v)
							// Track keys not in the initial set for deferred cleanup.
							if _, inInitial := mergedEnv[k]; !inInitial {
								extraLoopKeys[k] = struct{}{}
							}
						}
					}

					// Only update effectiveDelimiters when this pass's own rendered output
					// explicitly declared a delimiters key -- a pass whose output has no
					// "settings.templates.settings.delimiters" section at all must leave the
					// prior pass's resolved delimiters in place for the next pass, not silently
					// reset them to nil/empty.
					if hasDelimiters {
						effectiveDelimiters = newDelimiters
					}
				}
			}
		}
	}

	log.Trace("ProcessTmplWithDatasources: processed", logKeyTemplate, tmplName)

	return result, nil
}

// templatePass describes one evaluation pass of a stack manifest template.
type templatePass struct {
	atmosConfig                 *schema.AtmosConfiguration
	configAndStacksInfo         *schema.ConfigAndStacksInfo
	templateSettings            *schema.TemplatesSettings
	name                        string
	text                        string
	data                        any
	delimiters                  []string
	ignoreMissingTemplateValues bool
	// quoteSingleQuoted makes the helper that escapes output for YAML single-quoted scalars available.
	quoteSingleQuoted bool
}

// retryWithEscapedSingleQuotes returns the rendered pass unchanged when it is valid YAML. When it is
// not, the pass is rendered once more with the output of actions inside single-quoted scalars
// escaped, which fixes values that contain an apostrophe. If that does not produce valid YAML
// either, the original output is returned so the caller reports the original error. The retry
// cannot write files (see readOnlyFileWrapper), so a write made by the first pass is never repeated.
func retryWithEscapedSingleQuotes(pass *templatePass, rendered string) string {
	if _, err := atmosyaml.UnmarshalWithSources[schema.AtmosSectionMapType](rendered); err == nil {
		return rendered
	}
	left, right, err := resolveTemplateDelimiters(pass.delimiters)
	if err != nil {
		return rendered
	}
	escaped, ok := escapeSingleQuotedTemplateOutput(pass.text, left, right)
	if !ok {
		return rendered
	}
	retry := *pass
	retry.text = escaped
	retry.quoteSingleQuoted = true
	retried, err := renderTemplatePass(&retry)
	if err != nil {
		return rendered
	}
	if _, err := atmosyaml.UnmarshalWithSources[schema.AtmosSectionMapType](retried); err != nil {
		return rendered
	}
	return retried
}

// renderTemplatePass renders one evaluation pass of a stack manifest template
// with the Gomplate (functions and datasources), Sprig and Atmos function sets,
// honoring the `templates.settings` toggles from `atmos.yaml` and the merged
// datasource definitions and timeout from the stack manifest.
func renderTemplatePass(pass *templatePass) (string, error) {
	gomplateEnabled := pass.atmosConfig.Templates.Settings.Gomplate.Enabled
	sprigEnabled := pass.atmosConfig.Templates.Settings.Sprig.Enabled

	scope, err := newPassScope(pass, gomplateEnabled)
	if err != nil {
		return "", err
	}
	defer scope.cancel()

	leftDelimiter, rightDelimiter, err := resolveTemplateDelimiters(pass.delimiters)
	if err != nil {
		return "", err
	}

	// Shield envelopes for this pass's effective delimiters.
	delimiterProtected, restoreDelimiterSettings := delimiters.ProtectSettings(pass.text)
	protectedText, restoreLiterals := literalsource.ProtectEncoded(delimiterProtected, leftDelimiter, rightDelimiter)

	engine := render.New(
		render.WithGomplate(gomplateEnabled),
		render.WithSprig(sprigEnabled),
	)

	funcs := FuncMap(pass.atmosConfig, pass.configAndStacksInfo, context.TODO(), scope.sources)
	// A pass renders component configuration merged from several manifests, so it has no
	// single source file: its calls have unknown provenance. pass.name is only a label.
	wrapFuncs := passFuncsWrapper(pass.configAndStacksInfo)
	if pass.quoteSingleQuoted {
		funcs[quoteFuncName] = yamlSingleQuote
		wrapFuncs = readOnlyFileWrapper(wrapFuncs)
	}

	rendered, err := engine.Render(scope.ctx, &render.Request{
		Name:       pass.name,
		Text:       protectedText,
		Data:       templateData(pass.data, gomplateEnabled),
		Funcs:      funcs,
		LeftDelim:  leftDelimiter,
		RightDelim: rightDelimiter,
		MissingKey: missingKeyOption(pass.ignoreMissingTemplateValues),
		Sources:    scope.sources,
		WrapFuncs:  wrapFuncs,
	})
	if err != nil {
		return "", err
	}

	return restoreDelimiterSettings(restoreLiterals(rendered)), nil
}

// passFuncsWrapper returns the policy wrapper for a pass, restricted to functions that read no
// live data when the render is static.
func passFuncsWrapper(info *schema.ConfigAndStacksInfo) render.FuncsWrapper {
	wrapper := templatepolicy.FuncsWrapper("")
	if info != nil && info.StaticTemplatesOnly {
		return templatepolicy.StaticWrapper(wrapper)
	}
	return wrapper
}

// passScope is the render context and the stack's datasources for one evaluation pass.
type passScope struct {
	ctx     context.Context
	cancel  context.CancelFunc
	sources *render.Data
}

// newPassScope builds the scope for one pass. With gomplate enabled, the context carries the
// datasource timeout (from `atmos.yaml` or the stack manifest, 5 seconds when neither sets it) and
// the experimental flag, and the stack's datasources are defined with their headers. With gomplate
// disabled, the pass has no datasources at all, so atmos.GomplateDatasource cannot read anything.
func newPassScope(pass *templatePass, gomplateEnabled bool) (*passScope, error) {
	scope := &passScope{ctx: context.TODO(), cancel: func() {}}
	if !gomplateEnabled {
		return scope, nil
	}
	scope.sources = &render.Data{}

	timeoutSeconds, _ := lo.Coalesce(pass.templateSettings.Gomplate.Timeout, defaultDatasourceTimeoutSeconds)
	scope.ctx, scope.cancel = context.WithTimeout(scope.ctx, time.Second*time.Duration(timeoutSeconds))
	if lo.FromPtr(pass.templateSettings.Gomplate.Experimental) {
		scope.ctx = render.WithExperimental(scope.ctx)
	}
	scope.sources.Ctx = scope.ctx

	// Configured datasources (with their headers) parse like Request.Datasources, so a Windows
	// drive-letter file URL such as file://D:/data/a.json keeps the drive in its path.
	for alias, definition := range pass.templateSettings.Gomplate.Datasources {
		if err := scope.sources.Define(alias, render.Datasource{URL: definition.Url, Headers: definition.Headers}); err != nil {
			scope.cancel()
			return nil, err
		}
	}

	return scope, nil
}

// resolveTemplateDelimiters returns the effective left/right Go template
// delimiters for the given configured pair, falling back to the default
// "{{"/"}}" when none are configured. Shared by every code path that needs
// to honor 'templates.settings.delimiters' from 'atmos.yaml'.
func resolveTemplateDelimiters(delims []string) (string, string, error) {
	d, err := delimiters.Parse(delims)
	if err != nil {
		return "", "", err
	}
	return d.Left, d.Right, nil
}

// IsGolangTemplate checks if the provided string is a Go template, honoring
// the effective delimiters from atmosConfig.Templates.Settings.Delimiters
// (falling back to the default "{{"/"}}" when atmosConfig is nil or none are
// configured) — the same delimiters ProcessTmplWithDatasources actually
// executes it with. Without this, a project configured with custom
// delimiters (e.g. "[[ ]]") would have its templated import strings
// misclassified as plain text here, and treated as a genuinely missing
// import instead of a template awaiting later resolution.
func IsGolangTemplate(atmosConfig *schema.AtmosConfiguration, str string) (bool, error) {
	defer perf.Track(atmosConfig, "exec.IsGolangTemplate")()

	var configuredDelimiters []string
	if atmosConfig != nil {
		configuredDelimiters = atmosConfig.Templates.Settings.Delimiters
	}

	leftDelimiter, rightDelimiter, err := resolveTemplateDelimiters(configuredDelimiters)
	if err != nil {
		return false, err
	}

	t, err := template.New(str).Delims(leftDelimiter, rightDelimiter).Parse(str)
	if err != nil {
		return false, err
	}

	isGoTemplate := false

	// Iterate over all nodes in the template and check if any of them is of type `NodeAction` (field evaluation)
	for _, node := range t.Root.Nodes {
		if node.Type() == parse.NodeAction {
			isGoTemplate = true
			break
		}
	}

	return isGoTemplate, nil
}

// ProcessTmplWithDatasourcesGomplate parses and executes Go templates with datasources using Gomplate.
func ProcessTmplWithDatasourcesGomplate(
	atmosConfig *schema.AtmosConfiguration,
	tmplName string,
	tmplValue string,
	mergedData map[string]interface{},
	ignoreMissingTemplateValues bool,
) (rendered string, renderErr error) {
	defer perf.Track(atmosConfig, "exec.ProcessTmplWithDatasourcesGomplate")()

	authSource, restoreAuthSource, authErr := templatesource.Protect(tmplValue)
	if authErr != nil {
		return "", authErr
	}
	defer func() {
		if renderErr == nil {
			rendered = restoreAuthSource(rendered)
		}
	}()

	return datasource.RenderWith(atmosConfig, tmplName, authSource, mergedData, &datasource.Options{
		// tmplName is only a label, not a source file, so the calls have unknown provenance.
		WrapFuncs:  templatepolicy.FuncsWrapper(""),
		MissingKey: missingKeyOption(ignoreMissingTemplateValues),
	})
}
