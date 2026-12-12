package config

import (
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"

	"github.com/cloudposse/atmos/pkg/condition"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	stackimports "github.com/cloudposse/atmos/pkg/stack/imports"
	"github.com/cloudposse/atmos/pkg/stack/manifest"
	u "github.com/cloudposse/atmos/pkg/utils"
)

// logKeyIdentity is the log key for identity-related messages.
const logKeyIdentity = "identity"

// stackAuthSection represents the minimal auth section structure for loading.
type stackAuthSection struct {
	Auth struct {
		Identities map[string]struct {
			Default bool `yaml:"default"`
		} `yaml:"identities"`
	} `yaml:"auth"`
}

// stackAuthFileWithImports parses the top of a stack file to extract both the
// `import:` list and the `auth:` block. Used by the recursive scanner that
// follows import chains when looking for default identities.
//
// `Default` is a *bool to distinguish three states:
//   - nil:   identity listed without a `default` field → do not touch result.
//   - true:  explicitly `default: true` → mark as default.
//   - false: explicitly `default: false` → revoke any imported default.
//
// This matters because an importing file may override an imported default with
// `default: false`. Without a pointer, that override would be indistinguishable
// from "not mentioned" and the imported `true` would leak through.
type stackAuthFileWithImports struct {
	Import   []any                      `yaml:"import"`
	Metadata schema.StackImportMetadata `yaml:"-"`
	Auth     struct {
		Identities map[string]struct {
			Default *bool `yaml:"default"`
		} `yaml:"identities"`
	} `yaml:"auth"`
}

// LoadStackAuthDefaults loads stack configuration files for auth identity defaults.
// This is a lightweight load that doesn't process templates or YAML functions.
// It returns a map of identity names to their default status found in stack configs.
//
// The loader looks for:
//
//	auth:
//	  identities:
//	    <identity-name>:
//	      default: true
//
// This function is used to resolve stack-level default identities before full stack processing,
// solving the chicken-and-egg problem where we need to know the default identity to authenticate,
// but stack configs are only loaded after authentication is configured.
//
// When multiple stack files define DIFFERENT default identities, it means each stack has its own
// default that only applies when that stack is targeted. Since this function runs before stack
// resolution (we don't know the target stack yet), conflicting defaults are discarded to avoid
// false "multiple default identities" errors. The per-stack default will be resolved after full
// stack processing. See https://github.com/cloudposse/atmos/issues/2072.
func LoadStackAuthDefaults(atmosConfig *schema.AtmosConfiguration) (map[string]bool, error) {
	defer perf.Track(atmosConfig, "config.LoadStackAuthDefaults")()

	defaults := make(map[string]bool)

	// If no include paths configured, return empty.
	if len(atmosConfig.IncludeStackAbsolutePaths) == 0 {
		log.Debug("No stack include paths configured, skipping auth default load")
		return defaults, nil
	}

	// Get all stack config files.
	stackFiles := getAllStackFiles(atmosConfig.IncludeStackAbsolutePaths, atmosConfig.ExcludeStackAbsolutePaths)

	log.Debug("Loading stack files for auth defaults", "count", len(stackFiles))

	// Collect all defaults with their source files for conflict detection.
	allDefaults := collectStackAuthDefaults(atmosConfig, stackFiles)

	// If no defaults found, return empty.
	if len(allDefaults) == 0 {
		return defaults, nil
	}

	// Check if all defaults agree on the same identity name.
	// If they do, it's a global default. If they conflict, it means different stacks
	// define different defaults - discard them to avoid false "multiple defaults" errors.
	firstIdentity := allDefaults[0].identity
	allAgree := true
	for _, d := range allDefaults[1:] {
		if d.identity != firstIdentity {
			allAgree = false
			break
		}
	}

	if allAgree {
		// All stack files agree on the same default identity - use it.
		defaults[firstIdentity] = true
		log.Debug("All stack files agree on default identity", logKeyIdentity, firstIdentity, "files", len(allDefaults))
	} else {
		// Conflicting defaults from different stack files.
		// This means each stack has its own default - cannot resolve globally.
		// Return empty so the per-stack default is resolved after full stack processing.
		log.Debug("Conflicting default identities found across stack files, skipping global default resolution",
			"count", len(allDefaults))
	}

	return defaults, nil
}

type defaultSource struct{ identity, file string }

func collectStackAuthDefaults(atmosConfig *schema.AtmosConfiguration, stackFiles []string) []defaultSource {
	var allDefaults []defaultSource

	// Load each file for auth defaults.
	// Uses the recursive import-following scanner so defaults declared in
	// imported `_defaults.yaml` files are visible even when those files are
	// listed in `excluded_paths` (the excluded-paths filter only prevents
	// standalone processing, not import resolution). This fixes Issue #2293
	// for multi-stack commands that cannot use the exec-layer merge path.
	for _, filePath := range stackFiles {
		// Each top-level stack file gets its own visited set so import cycles
		// in one file tree don't poison another.
		absPath, err := filepath.Abs(filePath)
		if err != nil {
			continue
		}
		for _, parsed := range readStackAuthDocuments(absPath, atmosConfig.Templates.Settings.Delimiters) {
			traversal := authImportTraversal{
				file: absPath, basePath: atmosConfig.StacksBaseAbsolutePath,
				visited: map[string]bool{absPath: true}, delimiters: atmosConfig.Templates.Settings.Delimiters,
			}
			fileDefaults, _ := authDocumentDefaults(parsed, stackimports.MetadataScope{Config: atmosConfig}, &traversal)
			for identity, isDefault := range fileDefaults {
				if isDefault {
					allDefaults = append(allDefaults, defaultSource{identity: identity, file: filePath})
				}
			}
		}
	}

	return allDefaults
}

// getAllStackFiles returns all stack config file paths matching the include patterns
// and not matching exclude patterns.
func getAllStackFiles(includePaths, excludePaths []string) []string {
	var allFiles []string

	for _, pattern := range includePaths {
		matches, err := u.GetGlobMatches(pattern)
		if err != nil {
			continue // Non-fatal: skip invalid patterns.
		}
		allFiles = append(allFiles, matches...)
	}

	// Filter out excluded paths.
	if len(excludePaths) == 0 {
		return allFiles
	}

	var filtered []string
	excludeMap := make(map[string]bool)

	// Build a set of excluded files.
	for _, pattern := range excludePaths {
		matches, err := u.GetGlobMatches(pattern)
		if err != nil {
			continue
		}
		for _, match := range matches {
			excludeMap[match] = true
		}
	}

	// Filter out excluded files.
	for _, file := range allFiles {
		if !excludeMap[file] {
			filtered = append(filtered, file)
		}
	}

	return filtered
}

// loadFileForAuthDefaults reads a single YAML file and extracts auth identity defaults.
// Returns a map of identity name to default status.
func loadFileForAuthDefaults(filePath string) (map[string]bool, error) {
	defaults := make(map[string]bool)

	// Only process YAML files.
	ext := filepath.Ext(filePath)
	if ext != ".yaml" && ext != ".yml" {
		return defaults, nil
	}

	// Read file contents.
	content, err := os.ReadFile(filePath)
	if err != nil {
		return nil, err
	}

	// Parse YAML (minimal parsing, no template processing).
	var section stackAuthSection
	if err := yaml.Unmarshal(content, &section); err != nil {
		// Non-fatal: file may have templates that prevent parsing.
		// Return empty defaults without error - this is expected for files with Go templates.
		return defaults, nil //nolint:nilerr // Intentional: YAML parse errors are non-fatal for template files.
	}

	// Extract defaults from auth.identities.
	for name, identity := range section.Auth.Identities {
		if identity.Default {
			defaults[name] = true
		}
	}

	return defaults, nil
}

// yamlExt / ymlExt are the two stack-file extensions the scanner understands.
// They match the conventions used throughout the Atmos stack processor.
const (
	yamlExt = ".yaml"
	ymlExt  = ".yml"
)

// loadAuthWithImports recursively reads a stack file and its imports, extracting
// auth.identities.*.default markers. The importing file's auth section takes
// precedence over imported files' auth sections when identity names conflict,
// matching Atmos inheritance semantics (more specific wins over more general).
//
// The `visited` map tracks absolute file paths on the current recursion path to protect
// against import cycles. `stacksBasePath` is `atmosConfig.StacksBaseAbsolutePath`
// — the root that non-relative imports are resolved against. Relative imports
// (`./foo`, `../bar`) are resolved against the importing file's directory.
//
// Returns nil on any unrecoverable error (unreadable file, YAML parse failure,
// non-YAML extension). Errors are swallowed intentionally — the scanner's
// contract is best-effort discovery, not strict validation.
func loadAuthWithImports(filePath, stacksBasePath string, visited map[string]bool) map[string]bool {
	defer perf.Track(nil, "config.loadAuthWithImports")()

	result, _ := loadAuthWithMetadataScope(filePath, stacksBasePath, visited, stackimports.MetadataScope{}, nil)
	return result
}

func loadAuthWithMetadataScope(filePath, stacksBasePath string, visited map[string]bool,
	scope stackimports.MetadataScope, delimiters []string,
) (map[string]bool, schema.StackImportMetadata) {
	absPath, ok := markVisited(filePath, visited)
	if !ok {
		return nil, schema.StackImportMetadata{}
	}
	// A file can legitimately be imported again under a different metadata scope.
	defer delete(visited, absPath)
	docs := readStackAuthDocuments(absPath, delimiters)
	if len(docs) != 1 {
		return nil, schema.StackImportMetadata{}
	}
	return authDocumentDefaults(docs[0], scope, &authImportTraversal{file: absPath, basePath: stacksBasePath, visited: visited, delimiters: delimiters})
}

func authDocumentDefaults(parsed stackAuthFileWithImports, scope stackimports.MetadataScope, traversal *authImportTraversal) (map[string]bool, schema.StackImportMetadata) {
	result := make(map[string]bool)
	importedMetadata, err := mergeImportedAuthDefaults(parsed, result, scope, traversal)
	if err != nil {
		return nil, schema.StackImportMetadata{}
	}
	applyCurrentFileAuthDefaults(parsed, result)
	metadata, err := scope.Merge(importedMetadata, parsed.Metadata)
	if err != nil {
		return nil, schema.StackImportMetadata{}
	}
	return result, metadata
}

// markVisited returns the absolute path of filePath and true if it is not yet
// in the visited set (marking it in-place), or returns false if the file has
// already been processed (cycle) or the path cannot be resolved.
func markVisited(filePath string, visited map[string]bool) (string, bool) {
	absPath, err := filepath.Abs(filePath)
	if err != nil {
		return "", false
	}
	if visited[absPath] {
		return "", false
	}
	visited[absPath] = true
	return absPath, true
}

// readStackAuthDocuments extracts the sections needed before full stack resolution.
func readStackAuthDocuments(path string, delimiters []string) []stackAuthFileWithImports {
	hclFile := manifest.IsHCL(path)
	ext := filepath.Ext(path)
	if !hclFile && ext != yamlExt && ext != ymlExt {
		return nil
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	sources := [][]byte{content}
	if hclFile {
		docs, err := manifest.DecodeHCL(path, string(content))
		if err != nil {
			return nil
		}
		sources = nil
		for _, doc := range docs {
			body, err := yaml.Marshal(doc.Config)
			if err != nil {
				return nil
			}
			sources = append(sources, body)
		}
	}
	return parseStackAuthSources(sources, delimiters)
}

func parseStackAuthSources(sources [][]byte, delimiters []string) []stackAuthFileWithImports {
	var result []stackAuthFileWithImports
	for _, source := range sources {
		var parsed stackAuthFileWithImports
		if err := yaml.Unmarshal(source, &parsed); err != nil {
			return nil
		}
		parsed.Metadata = stackimports.ReadMetadata(string(source), delimiters)
		result = append(result, parsed)
	}
	return result
}

type authImportTraversal struct {
	file, basePath string
	visited        map[string]bool
	delimiters     []string
}

// mergeImportedAuthDefaults walks each entry in an `import:` list, recursively
// loads the imported files' auth defaults, and merges them into `result`.
// Matches Atmos inheritance order: imported defaults are applied first, then
// the current file overrides via applyCurrentFileAuthDefaults.
func mergeImportedAuthDefaults(parsed stackAuthFileWithImports, result map[string]bool,
	scope stackimports.MetadataScope, traversal *authImportTraversal,
) (schema.StackImportMetadata, error) {
	var whenCtx *condition.Context
	var importedMetadata schema.StackImportMetadata
	for _, imp := range parsed.Import {
		importObj, valid := decodeAuthImport(imp, traversal.file)
		if !valid {
			continue
		}
		if err := activateAuthImportScope(&whenCtx, &importObj, scope, importedMetadata, parsed.Metadata); err != nil {
			return schema.StackImportMetadata{}, err
		}
		if !stackimports.IsActive(&importObj, whenCtx) {
			continue
		}
		childScope, err := scope.Child(importedMetadata, parsed.Metadata)
		if err != nil {
			return schema.StackImportMetadata{}, err
		}
		importedFiles := resolveAuthImportPaths(imp, traversal.file, traversal.basePath)
		for _, impFile := range importedFiles {
			defaults, metadata := loadAuthWithMetadataScope(impFile, traversal.basePath, traversal.visited, childScope, traversal.delimiters)
			importedMetadata, err = scope.Merge(importedMetadata, metadata)
			if err != nil {
				return schema.StackImportMetadata{}, err
			}
			mergeDefaultIdentities(result, defaults)
		}
	}
	return importedMetadata, nil
}

func activateAuthImportScope(whenCtx **condition.Context, importObj *schema.StackImport, scope stackimports.MetadataScope, imported, current schema.StackImportMetadata) error {
	if *whenCtx == nil && !importObj.When.IsZero() {
		ctx := stackimports.WhenContext()
		*whenCtx = &ctx
	}
	if *whenCtx != nil {
		return scope.Activate(*whenCtx, imported, current)
	}
	return nil
}

func decodeAuthImport(imp any, importingFile string) (schema.StackImport, bool) {
	if _, isString := imp.(string); isString {
		return schema.StackImport{}, true
	}
	decoded, err := stackimports.DecodeObject(imp)
	if err != nil {
		log.Debug("Skipping invalid stack auth import", "file", importingFile, "error", err)
		return schema.StackImport{}, false
	}
	return decoded, true
}

func mergeDefaultIdentities(result, defaults map[string]bool) {
	for name, isDefault := range defaults {
		if isDefault {
			result[name] = true
		}
	}
}

// applyCurrentFileAuthDefaults applies the default flags declared in the
// current file's `auth.identities` section to `result`. These override any
// imported defaults by virtue of being processed after
// mergeImportedAuthDefaults.
//
// Three-state logic via *bool:
//   - nil:   identity listed without `default` field → leave result unchanged.
//   - true:  `default: true` → mark as default.
//   - false: `default: false` → revoke any imported default (delete from result).
func applyCurrentFileAuthDefaults(parsed stackAuthFileWithImports, result map[string]bool) {
	for name, identity := range parsed.Auth.Identities {
		if identity.Default == nil {
			continue
		}
		if *identity.Default {
			result[name] = true
			continue
		}
		// Explicit `default: false` revokes any default inherited from imports.
		delete(result, name)
	}
}

// resolveAuthImportPaths resolves a single `import:` list entry to absolute file
// paths on disk. Handles the three Atmos import forms:
//
//  1. Plain string: "orgs/acme/_defaults" — resolved against `stacksBasePath`.
//  2. Glob string:  "mixins/region/*"    — resolved against `stacksBasePath`,
//     then glob-expanded (supports doublestar `**`).
//  3. Map form with `path:` field:
//     `- path: orgs/acme/_defaults` — the `path` value is treated as a string.
//
// Relative paths (`./foo`, `../bar`) are resolved against the importing file's
// directory instead of `stacksBasePath`. Resolution itself is delegated to the
// shared resolver in pkg/stack/imports so it matches the stack processor.
//
// Returns nil for import forms that cannot be resolved without running Go
// templates (e.g., `path: "{{ .something }}"`), for remote imports, for Go
// template files (`*.yaml.tmpl`), for paths that do not exist on disk, or for
// any other error. This is intentional graceful degradation — the scanner is
// best-effort and never blocks the auth flow on a malformed or templated import.
func resolveAuthImportPaths(imp any, importingFile, stacksBasePath string) []string {
	defer perf.Track(nil, "config.resolveAuthImportPaths")()

	importPath := extractImportPathString(imp)
	if importPath == "" || stackimports.IsTemplatedPath(importPath) || stackimports.IsRemote(importPath) {
		return nil
	}

	matches, err := stackimports.ResolveLocal(importPath, importingFile, stacksBasePath)
	if err != nil {
		return nil
	}

	// Template files cannot be parsed as plain YAML.
	result := make([]string, 0, len(matches))
	for _, match := range matches {
		if !stackimports.IsTemplateFile(match) {
			result = append(result, match)
		}
	}
	if len(result) == 0 {
		return nil
	}
	return result
}

// extractImportPathString extracts the path string from an import list entry.
// Supports plain string imports and map-form imports with a `path` key.
// Returns empty string for unrecognized forms — the caller treats that as
// unresolvable and skips the import gracefully.
func extractImportPathString(imp any) string {
	switch v := imp.(type) {
	case string:
		return v
	case map[string]any:
		if p, ok := v["path"].(string); ok {
			return p
		}
	case map[any]any:
		// yaml.v3 sometimes decodes into map[any]any depending on tag state.
		if p, ok := v["path"].(string); ok {
			return p
		}
	}
	return ""
}

// MergeStackAuthDefaults merges stack-level auth defaults into the auth config.
// Stack defaults have HIGHER priority than atmos.yaml defaults (following Atmos inheritance model).
// This means stack config can override the default identity set in atmos.yaml.
func MergeStackAuthDefaults(authConfig *schema.AuthConfig, stackDefaults map[string]bool) {
	defer perf.Track(nil, "config.MergeStackAuthDefaults")()

	if authConfig == nil || len(stackDefaults) == 0 {
		return
	}

	// Stack config takes precedence over atmos.yaml (following Atmos inheritance model).
	// First, clear any existing defaults from atmos.yaml if stack has defaults.
	if hasAnyDefault(stackDefaults) {
		clearExistingDefaults(authConfig)
	}

	// Apply stack-level defaults.
	applyStackDefaults(authConfig, stackDefaults)
}

// hasAnyDefault checks if any identity in the defaults map has default: true.
func hasAnyDefault(defaults map[string]bool) bool {
	for _, isDefault := range defaults {
		if isDefault {
			return true
		}
	}
	return false
}

// clearExistingDefaults removes the default flag from all identities in the auth config.
// This is used when stack config has defaults, which take precedence over atmos.yaml.
func clearExistingDefaults(authConfig *schema.AuthConfig) {
	for identityName := range authConfig.Identities {
		identity := authConfig.Identities[identityName]
		if identity.Default {
			identity.Default = false
			authConfig.Identities[identityName] = identity
			log.Debug("Cleared atmos.yaml default (stack takes precedence)", logKeyIdentity, identityName)
		}
	}
}

// applyStackDefaults applies stack-level default flags to matching identities in the auth config.
func applyStackDefaults(authConfig *schema.AuthConfig, stackDefaults map[string]bool) {
	for identityName, isDefault := range stackDefaults {
		if !isDefault {
			continue
		}

		identity, exists := authConfig.Identities[identityName]
		if !exists {
			// Identity doesn't exist in atmos.yaml config - skip.
			// Stack defaults only set the default flag, they don't create identities.
			log.Debug("Stack default identity not found in atmos config", logKeyIdentity, identityName)
			continue
		}

		identity.Default = true
		authConfig.Identities[identityName] = identity
		log.Debug("Applied stack-level default to identity", logKeyIdentity, identityName)
	}
}
