package exec

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/samber/lo"

	errUtils "github.com/cloudposse/atmos/errors"
	tuiTerm "github.com/cloudposse/atmos/internal/tui/templates/term"
	"github.com/cloudposse/atmos/pkg/auth"
	"github.com/cloudposse/atmos/pkg/component"
	configurationadapter "github.com/cloudposse/atmos/pkg/component/configuration"
	"github.com/cloudposse/atmos/pkg/component/typedetect"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/data"
	"github.com/cloudposse/atmos/pkg/deferred"
	iolib "github.com/cloudposse/atmos/pkg/io"
	log "github.com/cloudposse/atmos/pkg/logger"
	m "github.com/cloudposse/atmos/pkg/merge"
	"github.com/cloudposse/atmos/pkg/pager"
	"github.com/cloudposse/atmos/pkg/perf"
	p "github.com/cloudposse/atmos/pkg/provenance"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/store/authbridge"
	u "github.com/cloudposse/atmos/pkg/utils"
	atmosYaml "github.com/cloudposse/atmos/pkg/yaml"
)

type DescribeComponentParams struct {
	Component            string
	Stack                string
	ProcessTemplates     bool
	ProcessYamlFunctions bool
	UseMocks             bool
	// MocksMode overrides components.terraform.mocks.mode (fallback, always) for this run when
	// --use-mocks carries an explicit mode; empty means use the configured mode.
	MocksMode  string
	Skip       []string
	Query      string
	Format     string
	File       string
	Provenance bool
	// ProvenanceExplicit marks that --provenance was set on the command line, so
	// Provenance overrides the `describe.provenance` config default.
	ProvenanceExplicit bool
	AuthManager        auth.AuthManager // Optional: Auth manager for credential management (from --identity flag).
	AuthDisabled       bool
	ErrorMode          string
}

//go:generate go run go.uber.org/mock/mockgen@v0.6.0 -source=$GOFILE -destination=mock_describe_component.go -package=$GOPACKAGE

// DescribeComponentCmdExec is the interface for executing describe component commands.
type DescribeComponentCmdExec interface {
	ExecuteDescribeComponentCmd(describeComponentParams DescribeComponentParams) error
}

type DescribeComponentExec struct {
	pageCreator              pager.PageCreator
	printOrWriteToFile       func(atmosConfig *schema.AtmosConfiguration, format string, file string, data any) error
	IsTTYSupportForStdout    func() bool
	initCliConfig            func(configAndStacksInfo schema.ConfigAndStacksInfo, processStacks bool) (schema.AtmosConfiguration, error)
	executeDescribeComponent func(params *ExecuteDescribeComponentParams) (map[string]any, error)
	evaluateYqExpression     func(atmosConfig *schema.AtmosConfiguration, data any, yq string) (any, error)
}

func NewDescribeComponentExec() DescribeComponentCmdExec {
	defer perf.Track(nil, "exec.NewDescribeComponentExec")()

	return &DescribeComponentExec{
		printOrWriteToFile:       printOrWriteToFile,
		IsTTYSupportForStdout:    tuiTerm.IsTTYSupportForStdout,
		pageCreator:              pager.New(),
		initCliConfig:            cfg.InitCliConfig,
		executeDescribeComponent: ExecuteDescribeComponent,
		evaluateYqExpression:     atmosYaml.EvaluateYqExpressionWithSources,
	}
}

func (d *DescribeComponentExec) ExecuteDescribeComponentCmd(describeComponentParams DescribeComponentParams) error {
	defer perf.Track(nil, "exec.DescribeComponentExec.ExecuteDescribeComponentCmd")()

	component := describeComponentParams.Component
	stack := describeComponentParams.Stack
	processTemplates := describeComponentParams.ProcessTemplates
	processYamlFunctions := describeComponentParams.ProcessYamlFunctions
	skip := describeComponentParams.Skip
	query := describeComponentParams.Query
	format := describeComponentParams.Format
	file := describeComponentParams.File
	provenance := describeComponentParams.Provenance
	errOptions, collector := ErrorOptionsFromMode(describeComponentParams.ErrorMode)

	if err := checkDescribeComponentProvenanceFormat(&describeComponentParams); err != nil {
		return err
	}

	var err error
	var atmosConfig schema.AtmosConfiguration

	atmosConfig, err = d.initCliConfig(schema.ConfigAndStacksInfo{
		ComponentFromArg: component,
		Stack:            stack,
		MocksMode:        describeComponentParams.MocksMode,
	}, true)
	if err != nil {
		return err
	}
	atmosConfig.AuthManager = describeComponentParams.AuthManager
	errOptions.EvaluationPaths = deferred.PathsForQuery(query)

	// The --provenance flag overrides the `describe.provenance` config default
	// (on by default; journaled in pkg/edition, so an edition pin can disable it).
	// The config default only applies to the human-oriented YAML output with no
	// --query: provenance renders as annotated YAML, which would corrupt
	// machine-parseable --format=json output and cannot annotate scalar query
	// results. An explicit --provenance keeps its pre-existing semantics.
	if !describeComponentParams.ProvenanceExplicit {
		defaultApplies := (format == "" || format == "yaml") && query == ""
		provenance = defaultApplies && atmosConfig.Describe.Provenance
	}

	// Enable provenance tracking if requested.
	if provenance {
		atmosConfig.TrackProvenance = true
	}
	injectDescribeComponentStoreAuthResolver(&atmosConfig, describeComponentParams.AuthManager)

	var componentSection map[string]any
	var mergeContext *m.MergeContext
	var stackFile string

	if provenance {
		// Use the context-aware version to get the merge context
		result, err := ExecuteDescribeComponentWithContext(DescribeComponentContextParams{
			AtmosConfig:          &atmosConfig, // Pass atmosConfig with TrackProvenance = true
			Component:            component,
			Stack:                stack,
			ProcessTemplates:     processTemplates,
			ProcessYamlFunctions: processYamlFunctions,
			UseMocks:             describeComponentParams.UseMocks,
			Skip:                 skip,
			AuthManager:          describeComponentParams.AuthManager,
			AuthDisabled:         describeComponentParams.AuthDisabled,
			ErrorOptions:         errOptions,
		})
		if err != nil {
			return err
		}
		componentSection = result.ComponentSection
		mergeContext = result.MergeContext
		stackFile = result.StackFile
	} else {
		// Use the standard version
		componentSection, err = d.executeDescribeComponent(&ExecuteDescribeComponentParams{
			AtmosConfig:          &atmosConfig,
			Component:            component,
			Stack:                stack,
			ProcessTemplates:     processTemplates,
			ProcessYamlFunctions: processYamlFunctions,
			UseMocks:             describeComponentParams.UseMocks,
			Skip:                 skip,
			AuthManager:          describeComponentParams.AuthManager,
			AuthDisabled:         describeComponentParams.AuthDisabled,
			ErrorOptions:         errOptions,
		})
		if err != nil {
			return err
		}
	}

	// Scope the output per `describe.component.filter` ("schema" by default,
	// journaled in pkg/edition): only the sections a stack manifest can define.
	// "full" restores every computed internal field. Queries always run against
	// the full section so existing yq expressions keep working.
	provenanceSection := componentSection
	if query == "" && describeComponentFilter(&atmosConfig) == describeComponentFilterSchema {
		componentSection = FilterComputedFields(componentSection)
	}

	var res any

	if query != "" {
		res, err = d.evaluateYqExpression(&atmosConfig, componentSection, query)
		if err != nil {
			return err
		}
	} else {
		res = componentSection
	}

	// If provenance is enabled and we have a merge context, render with inline provenance
	if provenance && mergeContext != nil && mergeContext.IsProvenanceEnabled() {
		resMap, ok := res.(map[string]any)
		if !ok {
			return fmt.Errorf("%w: provenance rendering requires a map, got %T", errUtils.ErrInvalidComponent, res)
		}
		if err = d.renderProvenance(resMap, provenanceSection, mergeContext, &atmosConfig, stackFile, file); err != nil {
			return err
		}
		PrintErrorModeSummary(describeComponentParams.ErrorMode, collector)
		return nil
	}

	if atmosConfig.Settings.Terminal.IsPagerEnabled() {
		err = d.viewConfig(&atmosConfig, component, format, res)
		switch err.(type) {
		case DescribeConfigFormatError:
			return err
		case nil:
			PrintErrorModeSummary(describeComponentParams.ErrorMode, collector)
			return nil
		default:
			log.Debug("Failed to use pager")
		}
	}

	err = d.printOrWriteToFile(&atmosConfig, format, file, res)
	if err != nil {
		return err
	}
	PrintErrorModeSummary(describeComponentParams.ErrorMode, collector)

	return nil
}

// injectDescribeComponentStoreAuthResolver wires the auth manager into atmosConfig
// as the store auth-context resolver so identity-aware stores can resolve
// credentials lazily during describe. It is a no-op when either argument is nil.
// Stores without their own `identity:` inherit the
// caller's explicit --identity/ATMOS_IDENTITY, exactly as the deploy path does,
// so the same command line yields the same values in describe and deploy.
func injectDescribeComponentStoreAuthResolver(atmosConfig *schema.AtmosConfiguration, authManager auth.AuthManager) {
	if atmosConfig == nil || authManager == nil {
		return
	}

	stackInfo := authManager.GetStackInfo()
	resolver := authbridge.NewResolver(authManager, stackInfo)
	atmosConfig.Stores.SetAuthContextResolverWithDefaultIdentity(resolver, describeStoreDefaultIdentity(authManager, stackInfo))
}

// describeStoreDefaultIdentity returns the identity that stores without their own
// `identity:` should authenticate as: the caller's explicit selection, or the
// identity chosen by a bare --identity prompt. It returns "" when no identity was
// requested (stores then keep the SDK default credential chain) or auth is disabled.
func describeStoreDefaultIdentity(authManager auth.AuthManager, stackInfo *schema.ConfigAndStacksInfo) string {
	if stackInfo == nil || stackInfo.RequestedIdentity == nil {
		return ""
	}
	switch requested := cfg.NormalizeIdentityValue(*stackInfo.RequestedIdentity); requested {
	case "", cfg.IdentityFlagDisabledValue:
		return ""
	case cfg.IdentityFlagSelectValue:
		if chain := authManager.GetChain(); len(chain) > 0 {
			return chain[len(chain)-1]
		}
		return ""
	default:
		return requested
	}
}

func (d *DescribeComponentExec) viewConfig(atmosConfig *schema.AtmosConfiguration, displayName string, format string, data any) error {
	if !d.IsTTYSupportForStdout() {
		return ErrTTYNotSupported
	}
	var content string
	var err error
	switch format {
	case "yaml":
		content, err = u.GetHighlightedYAML(atmosConfig, data)
		if err != nil {
			return err
		}
	case "json":
		content, err = u.GetHighlightedJSON(atmosConfig, data)
		if err != nil {
			return err
		}
	default:
		return DescribeConfigFormatError{
			format,
		}
	}
	if err := d.pageCreator.Run(displayName, content); err != nil {
		return err
	}
	return nil
}

// DescribeComponentResult contains the result of describing a component.
type DescribeComponentResult struct {
	ComponentSection map[string]any
	MergeContext     *m.MergeContext
	StackFile        string // The stack manifest file being described
}

// ExecuteDescribeComponentParams contains parameters for ExecuteDescribeComponent.
type ExecuteDescribeComponentParams = component.ExecuteDescribeComponentParams

// ExecuteDescribeComponent describes component config.
func ExecuteDescribeComponent(params *ExecuteDescribeComponentParams) (map[string]any, error) {
	defer perf.Track(params.AtmosConfig, "exec.ExecuteDescribeComponent")()

	result, err := ExecuteDescribeComponentWithContext(DescribeComponentContextParams{
		ResolveSecrets:       params.ResolveSecrets,
		AtmosConfig:          params.AtmosConfig,
		Component:            params.Component,
		Stack:                params.Stack,
		ComponentType:        params.ComponentType,
		ProcessTemplates:     params.ProcessTemplates,
		ProcessYamlFunctions: params.ProcessYamlFunctions,
		UseMocks:             params.UseMocks,
		Skip:                 params.Skip,
		AuthManager:          params.AuthManager,
		AuthDisabled:         params.AuthDisabled,
		StaticTemplatesOnly:  params.StaticTemplatesOnly,
		ErrorOptions:         params.ErrorOptions,
		CommandPath:          params.CommandPath,
	})
	if err != nil {
		return nil, err
	}
	return result.ComponentSection, nil
}

// writeOutputToFile writes output to a file if specified.
func writeOutputToFile(file string, output string) error {
	const filePermissions = 0o600
	if file != "" {
		return os.WriteFile(file, []byte(output), filePermissions)
	}
	return nil
}

// renderProvenance renders component configuration with provenance tracking.
func (d *DescribeComponentExec) renderProvenance(
	res, componentSection map[string]any,
	mergeContext *m.MergeContext,
	atmosConfig *schema.AtmosConfiguration,
	stackFile, file string,
) error {
	output := p.RenderComponentProvenance(res, mergeContext, atmosConfig, stackFile, componentSection)

	// Write to file if specified, otherwise print to stdout
	if file != "" {
		return writeOutputToFile(file, output)
	}

	// Print to stdout (pipeable).
	return data.Write(output)
}

// extractImportsList converts imports from any type to []string.
func extractImportsList(componentSection map[string]any) []string {
	// Try []any first (most common after YAML unmarshaling), then []string
	if importsAny, ok := componentSection["imports"].([]any); ok && len(importsAny) > 0 {
		imports := make([]string, 0, len(importsAny))
		for _, imp := range importsAny {
			if impStr, ok := imp.(string); ok {
				imports = append(imports, impStr)
			}
			// Skip non-string imports
		}
		return imports
	}
	if importsStr, ok := componentSection["imports"].([]string); ok && len(importsStr) > 0 {
		return importsStr
	}
	return nil
}

// tryGetProvenanceByKey tries to get provenance by exact key.
func tryGetProvenanceByKey(mergeContext *m.MergeContext, key string) *m.ProvenanceEntry {
	entries := mergeContext.GetProvenance(key)
	if len(entries) > 0 {
		return &entries[0]
	}
	return nil
}

// enhanceWithYAMLPosition enhances an entry with YAML parsing line/column info.
func enhanceWithYAMLPosition(entry *m.ProvenanceEntry, mergeContext *m.MergeContext, importPath string) {
	yamlKey := fmt.Sprintf("__import__:%s", importPath)
	if yamlEntry := tryGetProvenanceByKey(mergeContext, yamlKey); yamlEntry != nil {
		// Use line/column from YAML parsing, but keep depth from metadata.
		entry.Line = yamlEntry.Line
		entry.Column = yamlEntry.Column
		// Keep everything else from metadata (file, depth, type)
	}
}

// searchAllPaths searches all provenance paths for an import.
func searchAllPaths(mergeContext *m.MergeContext, importPath string) *m.ProvenanceEntry {
	allPaths := mergeContext.GetProvenancePaths()
	for _, path := range allPaths {
		// Check if this is a meta or yaml key for this import
		if strings.HasPrefix(path, "__import_meta__:"+importPath) ||
			strings.HasPrefix(path, "__import__:"+importPath) {
			if entry := tryGetProvenanceByKey(mergeContext, path); entry != nil {
				return entry
			}
		}
	}
	return nil
}

// findImportProvenanceEntry looks up provenance for an import path.
// It tries __import_meta__ first, then __import__, then searches all paths.
func findImportProvenanceEntry(mergeContext *m.MergeContext, importPath string) *m.ProvenanceEntry {
	// Try __import_meta__ first (has accurate depth info but placeholder line numbers).
	metaKey := fmt.Sprintf("__import_meta__:%s", importPath)
	if entry := tryGetProvenanceByKey(mergeContext, metaKey); entry != nil {
		// Found metadata from recursive import processing.
		// Try to enhance with more accurate line number from YAML parsing.
		enhanceWithYAMLPosition(entry, mergeContext, importPath)
		return entry
	}

	// Fall back to YAML parsing data if metadata isn't available.
	yamlKey := fmt.Sprintf("__import__:%s", importPath)
	if entry := tryGetProvenanceByKey(mergeContext, yamlKey); entry != nil {
		return entry
	}

	// No direct provenance found - search all paths.
	return searchAllPaths(mergeContext, importPath)
}

// recordImportsKeyProvenance records provenance for the "imports" key itself.
func recordImportsKeyProvenance(mergeContext *m.MergeContext, firstImport string) {
	const importsKey = "imports"
	firstMetaKey := fmt.Sprintf("__import_meta__:%s", firstImport)

	if entry := tryGetProvenanceByKey(mergeContext, firstMetaKey); entry != nil {
		mergeContext.RecordProvenance(importsKey, *entry)
		return
	}

	// Fall back to YAML parsing data.
	firstYAMLKey := fmt.Sprintf("__import__:%s", firstImport)
	if entry := tryGetProvenanceByKey(mergeContext, firstYAMLKey); entry != nil {
		mergeContext.RecordProvenance(importsKey, *entry)
	}
}

// recordImportsProvenance records provenance for the imports array.
func recordImportsProvenance(mergeContext *m.MergeContext, imports []string) {
	for i, importPath := range imports {
		entry := findImportProvenanceEntry(mergeContext, importPath)
		if entry == nil {
			// This import wasn't tracked - skip it.
			// This likely means it came from a deeply nested import chain.
			continue
		}

		// Record provenance for this array element in the final output.
		arrayPath := fmt.Sprintf("imports[%d]", i)
		mergeContext.RecordProvenance(arrayPath, *entry)
	}

	// Also record provenance for the "imports" key itself (using first import's metadata if available).
	if len(imports) > 0 {
		recordImportsKeyProvenance(mergeContext, imports[0])
	}
}

// DescribeComponentContextParams contains parameters for describing a component with context.
type DescribeComponentContextParams struct {
	// ResolveSecrets retrieves actual secrets while retaining output masking.
	ResolveSecrets       bool
	AtmosConfig          *schema.AtmosConfiguration
	Component            string
	Stack                string
	ComponentType        string // Optional: if set, only try this component type.
	ProcessTemplates     bool
	ProcessYamlFunctions bool
	UseMocks             bool
	Skip                 []string
	AuthManager          auth.AuthManager // Optional: Auth manager for credential management.
	AuthDisabled         bool
	ErrorOptions         DescribeStacksErrorOptions
	// StaticTemplatesOnly renders Go templates without template functions that read live data.
	StaticTemplatesOnly bool
	// CommandPath names the CLI command that needs the component for admission.
	// Empty means `describe component`.
	CommandPath []string
}

// componentTypeProcessParams contains parameters for tryProcessWithComponentType.
type componentTypeProcessParams struct {
	resolveSecrets       bool
	atmosConfig          *schema.AtmosConfiguration
	configAndStacksInfo  schema.ConfigAndStacksInfo
	componentType        string
	processTemplates     bool
	processYamlFunctions bool
	skip                 []string
	authManager          auth.AuthManager
	onWarning            func(DegradationWarning)
}

// tryProcessWithComponentType attempts to process stacks with a specific component type.
func tryProcessWithComponentType(params *componentTypeProcessParams) (schema.ConfigAndStacksInfo, error) {
	params.configAndStacksInfo.ComponentType = params.componentType
	// Inspection can avoid provider access, but internal value-producing callers must
	// retrieve real secrets even when their terminal output is masked.
	params.configAndStacksInfo.SecretsMaskOnly = !params.resolveSecrets && iolib.MaskingEnabled()
	result, err := ProcessStacksWithDegradation(params.atmosConfig, params.configAndStacksInfo, true, params.processTemplates, params.processYamlFunctions, params.skip, params.authManager, params.onWarning)
	result.ComponentSection[cfg.ComponentTypeSectionName] = params.componentType
	return result, err
}

// autoDetectComponentTypes lists the component types considered, in order, when the caller
// does not name one.
var autoDetectComponentTypes = []string{
	cfg.TerraformComponentType,
	cfg.HelmfileComponentType,
	cfg.PackerComponentType,
	cfg.AnsibleComponentType,
	cfg.ContainerComponentType,
	cfg.EmulatorComponentType,
	cfg.KubernetesComponentType,
	cfg.HelmComponentType,
	cfg.CloudFormationComponentType,
}

// detectComponentType tries to detect component type (Terraform, Helmfile, Packer, Ansible, Kubernetes, or custom).
func detectComponentType(
	atmosConfig *schema.AtmosConfiguration,
	configAndStacksInfo *schema.ConfigAndStacksInfo,
	params DescribeComponentContextParams,
) (schema.ConfigAndStacksInfo, error) {
	baseParams := componentTypeProcessParams{
		resolveSecrets:       params.ResolveSecrets,
		atmosConfig:          atmosConfig,
		configAndStacksInfo:  *configAndStacksInfo,
		processTemplates:     params.ProcessTemplates,
		processYamlFunctions: params.ProcessYamlFunctions,
		skip:                 params.Skip,
		authManager:          params.AuthManager,
		onWarning:            params.ErrorOptions.OnWarning,
	}
	baseParams.configAndStacksInfo.EvaluationPaths = params.ErrorOptions.EvaluationPaths

	// If a specific component type is provided, use it directly.
	if params.ComponentType != "" {
		baseParams.componentType = params.ComponentType
		return tryProcessWithComponentType(&baseParams)
	}

	// Auto-detect the component type. Presence is decided first, from the merged stack
	// manifests alone, so the component is then processed exactly once under the one type
	// that defines it. This keeps an error raised while evaluating the component (for
	// example a YAML function referencing a missing producer) from being mistaken for
	// "component not found in this type" and reported against the wrong component.
	if baseParams.configAndStacksInfo.ComponentFromArg != "" && baseParams.configAndStacksInfo.Stack != "" {
		probe := newManifestPresenceProbe(atmosConfig, &baseParams.configAndStacksInfo, params.AuthManager)
		detected, err := typedetect.Resolve(params.Component, params.Stack, autoDetectComponentTypes, probe)
		if err != nil {
			return baseParams.configAndStacksInfo, err
		}
		if detected != "" {
			baseParams.componentType = detected
			return tryProcessWithComponentType(&baseParams)
		}
	}

	// No type defines the component (or detection preconditions are unmet): try each type in
	// order so the existing "component not found" error is reported unchanged. The first type
	// whose section contains the component wins. A non "component not found" error (e.g.
	// invalid HCL) is reported immediately rather than masked as "component not found" by
	// trying the remaining types (see issue #1864).
	componentTypes := autoDetectComponentTypes

	var result schema.ConfigAndStacksInfo
	var err error
	for _, componentType := range componentTypes {
		baseParams.componentType = componentType
		result, err = tryProcessWithComponentType(&baseParams)
		if err == nil {
			return result, nil
		}
		if errors.Is(err, errUtils.ErrDuplicateComponentConfig) {
			return result, err
		}
		if !errors.Is(err, errUtils.ErrInvalidComponent) {
			return result, err
		}
		// Component not found for this type — carry the result forward and try the next.
		baseParams.configAndStacksInfo = result
	}

	// Exhausted all types: the component was not found in any of them.
	if result.ComponentSection != nil {
		result.ComponentSection[cfg.ComponentTypeSectionName] = ""
	}
	return result, err
}

// ExecuteDescribeComponentWithContext describes component config and returns the merge context.
func ExecuteDescribeComponentWithContext(params DescribeComponentContextParams) (*DescribeComponentResult, error) {
	defer perf.Track(params.AtmosConfig, "exec.ExecuteDescribeComponentWithContext")()

	var configAndStacksInfo schema.ConfigAndStacksInfo
	configAndStacksInfo.ComponentFromArg = params.Component
	configAndStacksInfo.Stack = params.Stack
	configAndStacksInfo.CliArgs = []string{"describe", "component"}
	if len(params.CommandPath) > 0 {
		// Admission sees the command that needs the component, not `describe component`.
		configAndStacksInfo.CliArgs = slices.Clone(params.CommandPath)
		configAndStacksInfo.SubCommand = params.CommandPath[len(params.CommandPath)-1]
	}
	configAndStacksInfo.ComponentSection = make(map[string]any)
	configAndStacksInfo.AuthDisabled = params.AuthDisabled
	configAndStacksInfo.UseMocks = params.UseMocks
	configAndStacksInfo.StaticTemplatesOnly = params.StaticTemplatesOnly

	var err error
	atmosConfig := params.AtmosConfig
	// Use provided atmosConfig or initialize a new one
	if atmosConfig == nil {
		var config schema.AtmosConfiguration
		config, err = cfg.InitCliConfig(configAndStacksInfo, true)
		if err != nil {
			return nil, err
		}
		atmosConfig = &config
	}

	// Clear any previous merge contexts before processing
	ClearMergeContexts()

	// Populate AuthContext from AuthManager if provided.
	// This enables YAML template functions (!terraform.state, !terraform.output)
	// to access authenticated credentials for S3 backends and other remote state.
	if params.AuthManager != nil {
		// Get the stack info from the auth manager which should contain
		// the populated AuthContext from the authentication process.
		managerStackInfo := params.AuthManager.GetStackInfo()
		if managerStackInfo != nil {
			configAndStacksInfo.RequestedIdentity = managerStackInfo.RequestedIdentity
		}
		if managerStackInfo != nil && managerStackInfo.AuthContext != nil {
			// Copy the AuthContext from the manager's stack info
			configAndStacksInfo.AuthContext = managerStackInfo.AuthContext
			log.Debug("Populated AuthContext from AuthManager for template functions")
		}
	}

	// Detect component type (Terraform, Helmfile, or Packer)
	configAndStacksInfo, err = detectComponentType(atmosConfig, &configAndStacksInfo, params)
	if err != nil {
		return nil, err
	}

	// Get the merge context for the specific stack file that was stored during processing
	var mergeContext *m.MergeContext
	if configAndStacksInfo.StackFile != "" {
		mergeContext = GetMergeContextForStack(configAndStacksInfo.StackFile)
	}
	// Fall back to the old method if the stack file is not set. A component supplied by a
	// configuration provider has no manifest of its own: the most recently processed manifest
	// is unrelated to it (and varies between runs), so it must not be reported as its origin.
	if mergeContext == nil && !configurationadapter.OwnsComponent(configAndStacksInfo.ComponentSection) {
		mergeContext = GetLastMergeContext()
	}

	// Record provenance for imports array if tracking is enabled.
	if atmosConfig.TrackProvenance && mergeContext != nil && mergeContext.IsProvenanceEnabled() {
		imports := extractImportsList(configAndStacksInfo.ComponentSection)
		if len(imports) > 0 {
			recordImportsProvenance(mergeContext, imports)
		}
	}

	// Apply filtering based on include_empty setting
	includeEmpty := GetIncludeEmptySetting(atmosConfig)
	filteredComponentSection := FilterEmptySections(configAndStacksInfo.ComponentSection, includeEmpty)

	return &DescribeComponentResult{
		ComponentSection: filteredComponentSection,
		MergeContext:     mergeContext,
		StackFile:        configAndStacksInfo.StackFile,
	}, nil
}

const (
	// DescribeComponentFilterSchema limits `describe component` output to the
	// sections a stack manifest can define.
	describeComponentFilterSchema = "schema"
	// DescribeComponentFilterFull includes every internal field Atmos computes.
	describeComponentFilterFull = "full"
)

// describeComponentFilter resolves the `describe.component.filter` setting,
// treating anything other than "full" as the schema-scoped default.
func describeComponentFilter(atmosConfig *schema.AtmosConfiguration) string {
	if atmosConfig != nil && atmosConfig.Describe.Component.Filter == describeComponentFilterFull {
		return describeComponentFilterFull
	}
	return describeComponentFilterSchema
}

// FilterComputedFields removes Atmos-added fields that don't come from stack files.
// Only keeps fields that are defined in stack YAML files.
func FilterComputedFields(componentSection map[string]any) map[string]any {
	if componentSection == nil {
		return map[string]any{}
	}

	// Fields to keep (the sections a stack manifest can define).
	//
	// NOTE: this is an intentional allowlist, not an exhaustive one. It still omits
	// several real stack-definable sections (e.g. retry, auth, secrets,
	// command, backend_type, workspace). Whether to surface those, and whether this
	// filter should be driven by the manifest schema instead of a hand-maintained
	// list, is a broader design question tracked separately (see #3223).
	//
	// Incremental additions to date: "flags" (field-test finding, PR #2992) and the
	// native Helm sections chart/values/values_files (#3218). For a Helm component
	// those Helm sections are the primary configuration and were the visible gap.
	// See docs/fixes/2026-09-28-describe-component-helm-values-chart.md.
	fieldsToKeep := map[string]bool{
		"vars":         true,
		"settings":     true,
		"env":          true,
		"backend":      true,
		"metadata":     true,
		"overrides":    true,
		"providers":    true,
		"imports":      true,
		"dependencies": true,
		"component":    true,
		"hooks":        true,
		"flags":        true,
		// Helm-specific sections (built-in types don't get container's pass-through;
		// without these, `describe component` silently strips them under the default
		// `describe.component.filter: schema` mode).
		cfg.ChartSectionName:        true,
		cfg.ValuesSectionName:       true,
		cfg.ValuesFilesSectionName:  true,
		cfg.RepositoriesSectionName: true,
		// Native Helm release settings (the release name, the release policy, the chart
		// version and repository, and the target namespace) are stack-defined too.
		cfg.NameSectionName:                true,
		cfg.HelmReleaseSectionName:         true,
		cfg.VersionSectionName:             true,
		cfg.HelmRepositorySectionName:      true,
		cfg.HelmNamespaceSectionName:       true,
		cfg.HelmCreateNamespaceSectionName: true,
		cfg.HelmKubeVersionSectionName:     true,
		cfg.HelmAPIVersionsSectionName:     true,
		// Kubernetes-specific sections.
		cfg.ProviderSectionName:  true,
		cfg.PathsSectionName:     true,
		cfg.ManifestsSectionName: true,
		cfg.RenderSectionName:    true,
		// Cross-type sections (generate: terraform/kubernetes/helm; source: terraform/
		// helmfile/packer/kubernetes/helm; provision: helm/kubernetes) — also previously
		// missing from this whitelist for every type that defines them, not just CFN's
		// future sections.
		cfg.GenerateSectionName:  true,
		cfg.SourceSectionName:    true,
		cfg.ProvisionSectionName: true,
		// aws/cloudformation-specific sections.
		cfg.CloudFormationTimeoutSectionName: true,
		cfg.RegionSectionName:                true,
		cfg.TemplateSectionName:              true,
		cfg.TemplatePathSectionName:          true,
		cfg.ParametersSectionName:            true,
		cfg.CapabilitiesSectionName:          true,
		cfg.TagsSectionName:                  true,
		cfg.StackPolicySectionName:           true,
		cfg.RoleArnSectionName:               true,
		cfg.NotificationArnsSectionName:      true,
		cfg.DisableRollbackSectionName:       true,
		cfg.TerminationProtectionSectionName: true,
		cfg.TimeoutInMinutesSectionName:      true,
		cfg.StackNameSectionName:             true,
	}

	filtered := make(map[string]any)
	for k, v := range componentSection {
		if fieldsToKeep[k] {
			filtered[k] = v
		}
	}

	return filtered
}

// FilterAbstractComponents This function removes abstract components and returns the list of components.
func FilterAbstractComponents(componentsMap map[string]any) []string {
	defer perf.Track(nil, "exec.FilterAbstractComponents")()

	if componentsMap == nil {
		return []string{}
	}
	components := make([]string, 0)
	for _, k := range lo.Keys(componentsMap) {
		componentMap, ok := componentsMap[k].(map[string]any)
		if !ok {
			components = append(components, k)
			continue
		}

		metadata, ok := componentMap["metadata"].(map[string]any)
		if !ok {
			components = append(components, k)
			continue
		}
		if componentType, ok := metadata["type"].(string); ok && componentType == "abstract" {
			continue
		}
		if componentEnabled, ok := metadata["enabled"].(bool); ok && !componentEnabled {
			continue
		}
		components = append(components, k)
	}
	return components
}
