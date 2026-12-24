package policy

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/spf13/viper"
	"gopkg.in/yaml.v3"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/config/projectroot"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
)

const maxPolicyDocumentBytes = 1024 * 1024

type planPolicyDocument struct {
	directory  string
	APIVersion string `yaml:"apiVersion"`
	Kind       string `yaml:"kind"`
	Metadata   struct {
		Name        string `yaml:"name"`
		Description string `yaml:"description"`
	} `yaml:"metadata"`
	Spec struct {
		Policies map[string]planPolicyItem `yaml:"policies"`
		Hooks    map[string]map[string]any `yaml:"hooks"`
		Tools    map[string]string         `yaml:"tools"`
	} `yaml:"spec"`
}

// Bundle contains governing rules and hook definitions, never workspace hooks.
// Hook payloads use the existing hook schema and are decoded by that executor.
type Bundle struct {
	Rules []Rule
	Hooks map[string]json.RawMessage
	Tools map[string]string
}

// defaultDirectoryName is the policy directory discovered at the project root.
const defaultDirectoryName = "policy.d"

// DirectoryFromEnvironment resolves an explicit override or the default policy.d directory.
// The default is the policy.d next to the configuration that atmos.yaml discovery
// selects, using the same precedence: --config/--config-path (then ATMOS_CONFIG and
// ATMOS_CONFIG_PATH), ATMOS_CLI_CONFIG_PATH, the working directory, then the Git
// root unless ATMOS_GIT_ROOT_BASEPATH=false, then the nearest ancestor holding
// atmos.yaml, which config loading also reads. The first of those directories
// holding a policy.d wins; the working directory is always considered.
// Discovery does not establish trust. A missing default is allowed; an explicit
// missing directory is returned so loading fails rather than falling back.
func DirectoryFromEnvironment() (string, error) {
	defer perf.Track(nil, "policy.DirectoryFromEnvironment")()
	directory, err := explicitDirectory()
	if err != nil || directory != "" {
		return directory, err
	}
	return findDefaultDirectory(nil)
}

// LoadFromEnvironment loads the first governing bundle, or nil when none is
// discovered. An explicit override always requires a strict Core bundle.
func LoadFromEnvironment() (*Bundle, error) {
	defer perf.Track(nil, "policy.LoadFromEnvironment")()
	directory, err := explicitDirectory()
	if err != nil {
		return nil, err
	}
	if directory != "" {
		return LoadDirectory(directory)
	}
	var bundle *Bundle
	_, err = findDefaultDirectory(func(path string) (bool, error) {
		loaded, loadErr := loadDirectory(path, true)
		bundle = loaded
		return loaded != nil, loadErr
	})
	return bundle, err
}

// A directory containing only unrelated documents must not shadow a governing bundle farther up the search path.
func findDefaultDirectory(accept func(string) (bool, error)) (string, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("%w: resolve working directory: %w", errUtils.ErrPolicyInvalid, err)
	}
	for _, root := range searchRoots(cwd) {
		directory, err := defaultDirectory(filepath.Join(root, defaultDirectoryName))
		if err != nil {
			return "", err
		}
		if directory == "" {
			continue
		}
		if accept == nil {
			return directory, nil
		}
		ok, err := accept(directory)
		if err != nil || ok {
			return directory, err
		}
	}
	return "", nil
}

// explicitSettings binds ATMOS_POLICY_DIR once. Viper reads a bound variable
// when it is requested, so one instance sees every change to the environment;
// the mutex is held because Viper is not safe for concurrent use.
var explicitSettings struct {
	sync.Mutex
	once     sync.Once
	settings *viper.Viper
	err      error
}

// explicitDirectory returns the ATMOS_POLICY_DIR override, or "" when unset.
func explicitDirectory() (string, error) {
	explicitSettings.once.Do(func() {
		settings := viper.New()
		explicitSettings.err = settings.BindEnv("directory", "ATMOS_POLICY_DIR")
		explicitSettings.settings = settings
	})
	if explicitSettings.err != nil {
		return "", explicitSettings.err
	}
	explicitSettings.Lock()
	defer explicitSettings.Unlock()
	return explicitSettings.settings.GetString("directory"), nil
}

// searchDirs resolves the project roots that may hold policy.d. Overridden in tests.
var searchDirs = projectroot.SearchDirs

// searchRootsCache remembers the project roots for the last working directory,
// argument list and environment. Without a CLI invocation pinning the bundle
// (for example when Atmos is embedded as a library), every template render
// consults discovery, and resolving the Git root and parsing configuration
// flags each time dominated render cost. Only the roots are cached: the
// policy.d inside them is checked on every call, so creating or removing it
// takes effect immediately. A change to the working directory, arguments or
// any environment variable recomputes the roots, and so does a change to the
// on-disk inputs of discovery (see discoveryFingerprint).
var searchRootsCache struct {
	sync.Mutex
	valid bool
	key   string
	// selected are the config paths chosen by flags or environment, parsed
	// once per key; their type is part of discoveryFingerprint.
	selected    []string
	fingerprint string
	roots       []string
}

// searchRoots returns the cached project roots for cwd, recomputing them when
// the working directory, os.Args, the environment or the on-disk discovery
// inputs have changed.
func searchRoots(cwd string) []string {
	key := searchRootsKey(cwd, os.Args, os.Environ())
	searchRootsCache.Lock()
	defer searchRootsCache.Unlock()
	sameKey := searchRootsCache.valid && searchRootsCache.key == key
	if !sameKey {
		searchRootsCache.selected = selectedConfigPaths(cwd, os.Args)
	}
	fingerprint := discoveryFingerprint(cwd, searchRootsCache.selected)
	if sameKey && searchRootsCache.fingerprint == fingerprint {
		return searchRootsCache.roots
	}
	roots := searchDirs(cwd, os.Args)
	searchRootsCache.valid, searchRootsCache.key, searchRootsCache.fingerprint, searchRootsCache.roots = true, key, fingerprint, roots
	return roots
}

// selectedConfigPaths returns the absolute config paths chosen by --config-path,
// ATMOS_CONFIG_PATH or ATMOS_CLI_CONFIG_PATH. Discovery uses a selected path
// itself when it is a directory and its parent when it is a file, so its type
// is a discovery input. Selected config files always resolve to their parent.
func selectedConfigPaths(cwd string, args []string) []string {
	selection := projectroot.ParseConfigSelectionFromOsArgs(args)
	selection.ApplyFallbacks(projectroot.ConfigSelectionFromEnv())
	paths := append([]string(nil), selection.ConfigPath...)
	//nolint:forbidigo // ATMOS_CLI_CONFIG_PATH controls config loading behavior itself, as in projectroot.SearchDirs.
	if configPath := os.Getenv(projectroot.CliConfigPathEnvVar); configPath != "" {
		paths = append(paths, configPath)
	}
	for i, path := range paths {
		if !filepath.IsAbs(path) {
			paths[i] = filepath.Join(cwd, path)
		}
	}
	return paths
}

// searchRootsKey joins every discovery input with separators that cannot occur
// in a path, argument or environment entry.
func searchRootsKey(cwd string, args, environ []string) string {
	const field, group = "\x00", "\x00\x01"
	return cwd + group + strings.Join(args, field) + group + strings.Join(environ, field)
}

// discoveryFingerprint captures the on-disk inputs of root discovery that can
// change while a process runs: the type of each selected config path,
// configuration in cwd, the nearest ancestor with atmos.yaml, and the nearest
// ancestor holding .git. Each is a stat or a short stat walk, unlike the git
// root resolution and configuration flag parsing the cache avoids.
func discoveryFingerprint(cwd string, selected []string) string {
	var b strings.Builder
	for _, path := range selected {
		b.WriteString(pathKind(path))
	}
	b.WriteString("\x00")
	if projectroot.HasLocalConfig(cwd) {
		b.WriteString("1")
	}
	b.WriteString("\x00" + projectroot.FindConfigInParentDirs(cwd) + "\x00" + nearestGitDirectory(cwd))
	return b.String()
}

// pathKind reports whether path is a directory ("d"), another file ("f") or
// missing ("-").
func pathKind(path string) string {
	info, err := os.Stat(path)
	switch {
	case err != nil:
		return "-"
	case info.IsDir():
		return "d"
	default:
		return "f"
	}
}

// nearestGitDirectory returns the closest directory at or above dir that
// contains .git, or "" when there is none.
func nearestGitDirectory(dir string) string {
	for {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// defaultDirectory returns candidate when it is an existing directory, and an
// empty path when it does not exist.
func defaultDirectory(candidate string) (string, error) {
	//nolint:gosec // The candidate is a discovered project-root directory; it is only stat-ed here and validated by LoadDirectory.
	info, err := os.Stat(candidate)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("%w: inspect default directory: %w", errUtils.ErrPolicyInvalid, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%w: default policy.d is not a directory", errUtils.ErrPolicyInvalid)
	}
	return candidate, nil
}

// RulesFor returns rules for one input capability without changing their order.
func (b *Bundle) RulesFor(kind InputKind) []Rule {
	defer perf.Track(nil, "policy.Bundle.RulesFor")()

	var rules []Rule
	for i := range b.Rules {
		if b.Rules[i].MatchesKind(kind) {
			rules = append(rules, b.Rules[i])
		}
	}
	return rules
}

var outputName = regexp.MustCompile(`^[a-z_][a-z0-9_]*$`)

// Native Terraform CI can publish these keys for single-component or aggregate plans.
var nativePlanOutputs = []string{
	"has_changes", "has_errors", "exit_code",
	"resources_to_create", "resources_to_change", "resources_to_replace", "resources_to_destroy",
	"stack", "component", "command", "summary",
	"components_total", "components_succeeded", "components_failed", "components_changed", "components_no_changes", "components_skipped",
}

// policyOutputs keeps YAML scalar coercion from turning booleans or null into routes.
type policyOutputs map[string]string

func (o *policyOutputs) UnmarshalYAML(node *yaml.Node) error {
	defer perf.Track(nil, "policy.policyOutputs.UnmarshalYAML")()

	var values map[string]any
	if err := node.Decode(&values); err != nil {
		return err
	}
	outputs := make(policyOutputs, len(values))
	for key, value := range values {
		literal, ok := value.(string)
		if !ok || !outputName.MatchString(key) {
			return fmt.Errorf("%w: output %q requires a lowercase identifier and a string value", errUtils.ErrPolicyInvalid, key)
		}
		if slices.Contains(nativePlanOutputs, key) {
			return fmt.Errorf("%w: output %q is reserved for native Terraform plan reporting", errUtils.ErrPolicyInvalid, key)
		}
		outputs[key] = literal
	}
	*o = outputs
	return nil
}

type planPolicyItem struct {
	Outputs      policyOutputs           `yaml:"outputs"`
	Checks       map[string]ContextCheck `yaml:"checks"`
	OPA          *opaPolicyConfig        `yaml:"opa"`
	Schema       *schemaPolicyConfig     `yaml:"schema"`
	Files        *FileSelector           `yaml:"files"`
	AllowedRoots []string                `yaml:"allowed_roots"`
	Match        *Selector               `yaml:"match"`
	On           InputKind               `yaml:"-"`
	Events       eventSelectors          `yaml:"on"`
	Description  string                  `yaml:"description"`
	Engine       string                  `yaml:"engine"`
	Rule         string                  `yaml:"rule"`
	Action       string                  `yaml:"action"`
	Reason       string                  `yaml:"reason"`
	With         map[string]any          `yaml:"with"`
	RequiredCI   []CIRequirement         `yaml:"required_ci"`
	Hooks        []HookRequirement       `yaml:"hooks"`
	Approvals    []approvalItem          `yaml:"approvals"`
}

type approvalItem struct {
	ID       string         `yaml:"id"`
	Provider string         `yaml:"provider"`
	Spec     map[string]any `yaml:"spec"`
}

// LoadPlanDirectory loads plan manifests and their local evaluator resources.
// An explicit directory is required. No discovery, imports, templates or trust claims
// are made. Unsupported fields/capabilities are errors, not ignored declarations.
func LoadPlanDirectory(directory string) ([]Rule, error) {
	defer perf.Track(nil, "policy.LoadPlanDirectory")()
	bundle, err := LoadDirectory(directory)
	if err != nil {
		return nil, err
	}
	for i := range bundle.Rules {
		if bundle.Rules[i].On != TerraformPlan {
			return nil, fmt.Errorf("%w: expected terraform.plan rule", errUtils.ErrPolicyInvalid)
		}
	}
	return bundle.Rules, nil
}

// LoadDirectory loads explicit, protected local policy documents. It performs
// no remote imports, template expansion, hook execution or automatic trust discovery.
// OPA modules and JSON Schemas are materialized from within the policy directory.
func LoadDirectory(directory string) (*Bundle, error) {
	defer perf.Track(nil, "policy.LoadDirectory")()

	return loadDirectory(directory, false)
}

func loadDirectory(directory string, discovery bool) (*Bundle, error) {
	skipped := false
	entries, err := os.ReadDir(directory)
	if err != nil {
		return nil, fmt.Errorf("%w: read policy directory: %w", errUtils.ErrPolicyInvalid, err)
	}
	bundle := &Bundle{Hooks: map[string]json.RawMessage{}, Tools: map[string]string{}}
	for _, entry := range entries {
		if !isDocument(entry.Name()) {
			continue
		}
		document, err := readPolicyEntry(directory, entry, discovery)
		if err != nil {
			return nil, fmt.Errorf("%w: document %q: %w", errUtils.ErrPolicyInvalid, entry.Name(), err)
		}
		if document == nil {
			skipped = true
			continue
		}
		if err := bundle.addDocument(document); err != nil {
			return nil, err
		}
	}
	if skipped && len(bundle.Rules) == 0 {
		return nil, nil
	}
	if err := bundle.validate(); err != nil {
		return nil, err
	}
	return bundle, nil
}

func readPolicyEntry(directory string, entry os.DirEntry, discovery bool) (*planPolicyDocument, error) {
	if !entry.Type().IsRegular() {
		return nil, fmt.Errorf("%w: policy documents must be regular files", errUtils.ErrPolicyInvalid)
	}
	return readPolicyDocument(filepath.Join(directory, entry.Name()), discovery)
}

func (b *Bundle) validate() error {
	if len(b.Rules) == 0 {
		return fmt.Errorf("%w: configured directory contains no policies", errUtils.ErrPolicyInvalid)
	}
	if err := validateRuleIdentities(b.Rules); err != nil {
		return err
	}
	for i := range b.Rules {
		for _, hook := range b.Rules[i].Effects.Hooks {
			if _, exists := b.Hooks[hook.Ref]; !exists {
				return fmt.Errorf("%w: missing governing hook %s", errUtils.ErrPolicyInvalid, hook.Ref)
			}
		}
	}
	return nil
}

func (b *Bundle) addDocument(document *planPolicyDocument) error {
	loaded, err := document.rules()
	if err != nil {
		return err
	}
	b.Rules = append(b.Rules, loaded...)
	for name, definition := range document.Spec.Hooks {
		id := document.Metadata.Name + "/" + name
		if _, exists := b.Hooks[id]; exists {
			return fmt.Errorf("%w: duplicate hook %s", errUtils.ErrPolicyInvalid, id)
		}
		data, err := json.Marshal(definition)
		if err != nil {
			return fmt.Errorf("%w: invalid hook %s", errUtils.ErrPolicyInvalid, id)
		}
		b.Hooks[id] = data
	}
	for name, version := range document.Spec.Tools {
		if strings.TrimSpace(name) == "" || strings.TrimSpace(version) == "" {
			return fmt.Errorf("%w: tool names and versions must be nonempty", errUtils.ErrPolicyInvalid)
		}
		if previous, exists := b.Tools[name]; exists && previous != version {
			return fmt.Errorf("%w: conflicting tool pin %s", errUtils.ErrPolicyInvalid, name)
		}
		b.Tools[name] = version
	}
	return nil
}

func readPlanPolicyDocument(path string) ([]Rule, error) {
	document, err := readPolicyDocument(path, false)
	if err != nil {
		return nil, err
	}
	return document.rules()
}

func readPolicyDocument(path string, discovery bool) (*planPolicyDocument, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxPolicyDocumentBytes+1))
	if err != nil || len(data) > maxPolicyDocumentBytes {
		return nil, fmt.Errorf("%w: policy document unreadable or too large", errUtils.ErrPolicyInvalid)
	}
	if discovery {
		supported, err := discoverPolicyType(data)
		if err != nil {
			return nil, err
		}
		if !supported {
			log.Warn("Skipping unsupported document during policy discovery. Use atmos/v1 Policy for Core enforcement", "file", path)
			return nil, nil
		}
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	var document planPolicyDocument
	if err := decoder.Decode(&document); err != nil {
		return nil, fmt.Errorf("%w: decode document: %w", errUtils.ErrPolicyInvalid, err)
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: exactly one YAML document per file is required", errUtils.ErrPolicyInvalid)
	}
	document.directory = filepath.Dir(path)
	return &document, nil
}

func (d *planPolicyDocument) rules() ([]Rule, error) {
	if !supportsPolicyType(d.APIVersion, d.Kind) || strings.TrimSpace(d.Metadata.Name) == "" || len(d.Spec.Policies) == 0 {
		return nil, fmt.Errorf("%w: expected atmos/v1 Policy with metadata.name and spec.policies", errUtils.ErrPolicyInvalid)
	}
	names := make([]string, 0, len(d.Spec.Policies))
	for name := range d.Spec.Policies {
		names = append(names, name)
	}
	sort.Strings(names)
	rules := make([]Rule, 0, len(names))
	for _, name := range names {
		item := d.Spec.Policies[name]
		rule, err := item.resolve(d.Metadata.Name, name)
		if err != nil {
			return nil, err
		}
		rule.AllowedRoots, err = resolveRoots(item.AllowedRoots, d.directory)
		if err != nil {
			return nil, err
		}
		if err := item.resolveEvaluator(d.directory, &rule); err != nil {
			return nil, fmt.Errorf("%w: rule %s: %w", errUtils.ErrPolicyInvalid, rule.ID, err)
		}
		if rule.Description == "" {
			rule.Description = d.Metadata.Description
		}
		rules = append(rules, rule)
	}
	return rules, nil
}

func (p *planPolicyItem) resolve(document, name string) (Rule, error) {
	if err := p.resolveEvents(); err != nil {
		return Rule{}, err
	}
	for _, requirement := range p.RequiredCI {
		if requirement.Provider == "" || requirement.Schema == "" {
			return Rule{}, fmt.Errorf("%w: required_ci needs provider and schema", errUtils.ErrPolicyInvalid)
		}
		if _, err := requiredDataset(&CISnapshot{}, requirement); err != nil {
			return Rule{}, err
		}
	}
	if err := validateChecks(p.Checks); err != nil {
		return Rule{}, err
	}
	if err := p.validateEffects(name); err != nil {
		return Rule{}, err
	}
	if err := p.resolveHookReferences(document); err != nil {
		return Rule{}, err
	}
	return p.resolveExpression(document, name)
}

func (p *planPolicyItem) validateEventAction() error {
	if p.Action == "retry" && !IsErrorEvent(p.On) {
		return fmt.Errorf("%w: retry requires a component.subcommand.error event", errUtils.ErrPolicyInvalid)
	}
	if IsErrorEvent(p.On) && p.Action != "retry" && p.Action != "deny" {
		return fmt.Errorf("%w: error events support retry or deny", errUtils.ErrPolicyInvalid)
	}
	return nil
}

func (p *planPolicyItem) validateEffects(name string) error {
	if err := p.validateEventAction(); err != nil {
		return err
	}
	if len(p.AllowedRoots) > 0 && p.On != Source {
		return fmt.Errorf("%w: allowed_roots requires on: source", errUtils.ErrPolicyInvalid)
	}
	if strings.TrimSpace(name) == "" || !p.supportsInputAndAction() {
		return fmt.Errorf("%w: unsupported policy input kind or action", errUtils.ErrPolicyInvalid)
	}
	if slices.Contains([]InputKind{AtmosAffected, Function, Command, Source, Plugin, File, Auth, Credentials}, p.On) && p.Match != nil {
		return fmt.Errorf("%w: this input has no instance selector; use component.command for instance admission", errUtils.ErrPolicyInvalid)
	}
	if (p.Action == "require_approval") != (len(p.Approvals) > 0) {
		return fmt.Errorf("%w: approvals require action: require_approval and at least one requirement", errUtils.ErrPolicyInvalid)
	}
	if p.Action == "set_outputs" {
		if p.On != TerraformPlan || len(p.Outputs) == 0 {
			return fmt.Errorf("%w: set_outputs requires terraform.plan and a nonempty outputs map", errUtils.ErrPolicyInvalid)
		}
	} else if p.Outputs != nil {
		return fmt.Errorf("%w: outputs requires action: set_outputs", errUtils.ErrPolicyInvalid)
	}
	if err := validateFileSelector(p.On, p.Files); err != nil {
		return err
	}
	return p.validateHookEffects()
}

func (p *planPolicyItem) supportsInputAndAction() bool {
	supportedInput := slices.Contains([]InputKind{TerraformPlan, Operation, AtmosAffected, Function, Command, ComponentCommand, Source, Plugin, File, Auth, Credentials}, p.On) || IsErrorEvent(p.On)
	return supportedInput && slices.Contains([]string{"deny", "hooks", "require_approval", "retry", "set_outputs"}, p.Action)
}

func (p *planPolicyItem) validateHookEffects() error {
	if p.Action == "hooks" && (p.On != Operation || len(p.Hooks) == 0) || p.Action != "hooks" && len(p.Hooks) != 0 {
		return fmt.Errorf("%w: hook effects require an operation rule with action: hooks", errUtils.ErrPolicyInvalid)
	}
	return nil
}

func (p *planPolicyItem) resolveHookReferences(document string) error {
	for i := range p.Hooks {
		if p.Hooks[i].Ref == "" || p.Hooks[i].Event == "" {
			return fmt.Errorf("%w: hook ref and event required", errUtils.ErrPolicyInvalid)
		}
		if !strings.Contains(p.Hooks[i].Ref, "/") {
			p.Hooks[i].Ref = document + "/" + p.Hooks[i].Ref
		}
	}
	return nil
}

func (p *planPolicyItem) resolveExpression(document, name string) (Rule, error) {
	if err := p.Match.validate(); err != nil {
		return Rule{}, err
	}
	if p.Engine == "" {
		p.Engine = CELEngine
	}
	if err := validateExpression(p.Engine, p.Rule); err != nil {
		return Rule{}, err
	}
	parameters := json.RawMessage(`{}`)
	if p.With != nil {
		var err error
		parameters, err = json.Marshal(p.With)
		if err != nil {
			return Rule{}, fmt.Errorf("%w: parameters must be JSON-compatible", errUtils.ErrPolicyInvalid)
		}
	}
	var approvals []ApprovalRequirement
	for _, item := range p.Approvals {
		data, err := json.Marshal(item.Spec)
		if err != nil {
			return Rule{}, fmt.Errorf("%w: invalid approval spec", errUtils.ErrPolicyInvalid)
		}
		requirement := ApprovalRequirement{ID: item.ID, Provider: item.Provider, Spec: data}
		if _, err := ParseGitHubApproval(requirement); err != nil {
			return Rule{}, err
		}
		approvals = append(approvals, requirement)
	}
	retryConfig, err := p.resolveRetry()
	if err != nil {
		return Rule{}, err
	}
	return Rule{
		Description: p.Description, Events: p.Events,
		Checks: p.Checks, ID: document + "/" + name, On: p.On, Engine: p.Engine, Expression: p.Rule, Match: p.Match,
		Files: p.Files, Parameters: parameters, RequiredCI: p.RequiredCI, Effects: Effects{Outputs: p.Outputs, Retry: retryConfig, Deny: p.Action == "deny", Reason: p.Reason, Hooks: p.Hooks, Approvals: approvals},
	}, nil
}

func validateExpression(engine, expression string) error {
	if len(expression) > maxExpressionBytes {
		return fmt.Errorf("%w: expression exceeds size limit", errUtils.ErrPolicyInvalid)
	}
	var err error
	switch engine {
	case CELEngine:
		_, err = compileCEL(expression)
	case StarlarkEngine:
		_, err = compileStarlark(expression, nil)
	case OPAEngine, JSONSchemaEngine:
		// Resources are compiled after resolving their document-relative paths.
		if expression != "" {
			return fmt.Errorf("%w: use opa or schema configuration instead of rule", errUtils.ErrPolicyInvalid)
		}
	default:
		return fmt.Errorf("%w: supported engines are cel, starlark, opa, and jsonschema", errUtils.ErrPolicyEngineUnknown)
	}
	return err
}
