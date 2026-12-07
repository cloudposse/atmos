package atmos

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/toolchain/registry"
	"gopkg.in/yaml.v3"
)

// Error definitions for the atmos registry package.
var (
	// ErrInvalidToolConfig indicates the tool configuration is malformed.
	ErrInvalidToolConfig = errors.New("invalid tool configuration")

	// ErrMissingRequiredField indicates a required field is missing from the config.
	ErrMissingRequiredField = errors.New("missing required field")
)

// init registers the Atmos registry constructor and the built-in
// registry factory. Both go through factory registration to avoid a
// cyclic import between pkg/toolchain/registry and this subpackage.
func init() {
	registry.RegisterAtmosRegistry(func(tools map[string]any) (registry.ToolRegistry, error) {
		return NewAtmosRegistry(tools)
	})
	registry.RegisterBuiltinAtmosRegistry(func() (registry.ToolRegistry, error) {
		return NewBuiltinRegistry()
	})
}

// AtmosRegistry implements inline tool definitions in atmos.yaml.
// Tools are defined directly in the configuration rather than fetched from external sources.
type AtmosRegistry struct {
	tools map[string]*registry.Tool // Cached tools indexed by "owner/repo".
}

// NewAtmosRegistry creates a new inline registry from tool definitions.
func NewAtmosRegistry(toolsConfig map[string]any) (*AtmosRegistry, error) {
	defer perf.Track(nil, "atmos.NewAtmosRegistry")()

	tools, err := parseToolDefinitions(toolsConfig)
	if err != nil {
		return nil, fmt.Errorf("failed to parse tool definitions: %w", err)
	}

	return &AtmosRegistry{
		tools: tools,
	}, nil
}

// parseToolDefinitions converts raw tool config to Tool objects.
// This is a pure function for easier testing.
func parseToolDefinitions(toolsConfig map[string]any) (map[string]*registry.Tool, error) {
	defer perf.Track(nil, "atmos.parseToolDefinitions")()

	tools := make(map[string]*registry.Tool)

	for toolID, toolConfigRaw := range toolsConfig {
		// Parse tool identifier (owner/repo format).
		owner, repo, err := parseToolID(toolID)
		if err != nil {
			return nil, fmt.Errorf("invalid tool ID %q: %w", toolID, err)
		}

		// Convert tool config to map.
		toolConfig, ok := toolConfigRaw.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%w: tool %q config must be a map, got %T", ErrInvalidToolConfig, toolID, toolConfigRaw)
		}

		// Parse tool from config.
		tool, err := parseToolConfig(owner, repo, toolConfig)
		if err != nil {
			return nil, fmt.Errorf("tool %q: %w", toolID, err)
		}

		tools[toolID] = tool
	}

	return tools, nil
}

// parseToolID splits a tool identifier into owner and repo.
// Pure function for testability.
func parseToolID(toolID string) (owner, repo string, err error) {
	defer perf.Track(nil, "atmos.parseToolID")()

	parts := strings.Split(toolID, "/")
	if len(parts) != 2 {
		return "", "", fmt.Errorf("%w: tool ID must be in 'owner/repo' format, got %q", ErrInvalidToolConfig, toolID)
	}

	owner = strings.TrimSpace(parts[0])
	repo = strings.TrimSpace(parts[1])

	if owner == "" || repo == "" {
		return "", "", fmt.Errorf("%w: owner and repo cannot be empty", ErrInvalidToolConfig)
	}

	return owner, repo, nil
}

// parseToolConfig converts a tool config map to a Tool object.
// Pure function for testability.
func parseToolConfig(owner, repo string, config map[string]any) (*registry.Tool, error) {
	defer perf.Track(nil, "atmos.parseToolConfig")()

	tool := &registry.Tool{
		RepoOwner: owner,
		RepoName:  repo,
		Name:      repo, // Default name is repo name.
		Registry:  "atmos-inline",
	}

	// Parse type (required).
	toolType, ok := config["type"].(string)
	if !ok || toolType == "" {
		return nil, fmt.Errorf("%w: 'type' field is required and must be a string", ErrMissingRequiredField)
	}
	tool.Type = toolType

	// Parse URL/asset template (required) - depends on type.
	if err := parseToolAsset(tool, toolType, config); err != nil {
		return nil, err
	}

	// Parse optional fields.
	if err := parseOptionalFields(tool, config); err != nil {
		return nil, err
	}

	return tool, nil
}

// parseToolAsset parses the URL/asset fields based on tool type.
func parseToolAsset(tool *registry.Tool, toolType string, config map[string]any) error {
	switch toolType {
	case "http":
		return parseHTTPAsset(tool, config)
	case "github_release":
		return parseGitHubReleaseAsset(tool, config)
	case "system":
		return parseSystemManagers(tool, config)
	default:
		return fmt.Errorf("%w: unsupported type %q", ErrInvalidToolConfig, toolType)
	}
}

// parseSystemManagers preserves package IDs verbatim, including Nix flake
// attributes and versioned Homebrew formula names.
func parseSystemManagers(tool *registry.Tool, config map[string]any) error {
	raw, ok := config["managers"].(map[string]any)
	if !ok || len(raw) == 0 {
		return fmt.Errorf("%w: type=system requires a nonempty managers map", ErrInvalidToolConfig)
	}
	tool.Managers = make(map[string]string, len(raw))
	for manager, value := range raw {
		switch manager {
		case "apt", "apk", "brew", "nix", "atmos":
		default:
			return fmt.Errorf("%w: unknown package manager %q", ErrInvalidToolConfig, manager)
		}
		name, ok := value.(string)
		if !ok || strings.TrimSpace(name) == "" || strings.TrimSpace(name) != name {
			return fmt.Errorf("%w: expected a package name for manager %q", ErrInvalidToolConfig, manager)
		}
		tool.Managers[manager] = name
	}
	tool.NoAsset = true
	return nil
}

// parseHTTPAsset parses the URL field for HTTP type tools.
func parseHTTPAsset(tool *registry.Tool, config map[string]any) error {
	u, ok := config["url"].(string)
	if !ok || u == "" {
		return fmt.Errorf("%w: 'url' is required for type=http", ErrMissingRequiredField)
	}
	tool.URL = u
	tool.Asset = u
	return nil
}

// parseGitHubReleaseAsset parses the asset/url fields for GitHub release type tools.
func parseGitHubReleaseAsset(tool *registry.Tool, config map[string]any) error {
	// Prefer 'asset' field, but fall back to 'url' for backward compatibility.
	if a, ok := config["asset"].(string); ok && a != "" {
		tool.Asset = a
		return nil
	}
	if u, ok := config["url"].(string); ok && u != "" {
		tool.URL = u
		tool.Asset = u
		return nil
	}
	return fmt.Errorf("%w: 'asset' or 'url' is required for type=github_release", ErrMissingRequiredField)
}

// parseOptionalFields parses optional tool configuration fields.
func parseOptionalFields(tool *registry.Tool, config map[string]any) error {
	if format, ok := config["format"].(string); ok {
		tool.Format = format
	}
	if binaryName, ok := config["binary_name"].(string); ok {
		tool.BinaryName = binaryName
		tool.Name = binaryName
	}
	if versionPrefix, ok := config["version_prefix"].(string); ok {
		tool.VersionPrefix = versionPrefix
	}
	// Parse replacements map (e.g., darwin->macos, amd64->x86_64).
	if replacementsRaw, ok := config["replacements"].(map[string]any); ok {
		tool.Replacements = parseReplacements(replacementsRaw)
	}
	// Parse platform-specific overrides.
	if overridesRaw, ok := config["overrides"].([]any); ok {
		overrides, err := parseOverrides(overridesRaw)
		if err != nil {
			return err
		}
		tool.Overrides = overrides
	}
	// Parse files configuration for extraction.
	if filesRaw, ok := config["files"].([]any); ok {
		tool.Files = parseFiles(filesRaw)
	}
	return parseVerificationFields(tool, config)
}

// parseVerificationFields decodes verification-related YAML blocks onto the
// tool. Returns an error if any block is malformed so callers can fail loudly
// instead of silently dropping security metadata.
func parseVerificationFields(tool *registry.Tool, config map[string]any) error {
	return parseVerificationBlockSet(config, "", []verificationField{
		{name: "checksum", target: &tool.Checksum},
		{name: "cosign", target: &tool.Cosign},
		{name: "slsa_provenance", target: &tool.SLSAProvenance},
		{name: "minisign", target: &tool.Minisign},
		{name: "github_artifact_attestations", target: &tool.GitHubArtifactAttestations},
	})
}

type verificationField struct {
	name   string
	target any
}

func parseVerificationBlockSet(config map[string]any, prefix string, fields []verificationField) error {
	for _, field := range fields {
		raw, ok := config[field.name]
		if !ok {
			continue
		}
		if err := parseYAMLStruct(raw, field.target); err != nil {
			return fmt.Errorf("%w: %s%s: %w", ErrInvalidToolConfig, prefix, field.name, err)
		}
	}
	return nil
}

func parseYAMLStruct(raw any, target any) error {
	data, err := yaml.Marshal(raw)
	if err != nil {
		return err
	}
	return yaml.Unmarshal(data, target)
}

// parseReplacements parses the replacements map (e.g., darwin->macos).
func parseReplacements(replacementsRaw map[string]any) map[string]string {
	replacements := make(map[string]string)
	for key, value := range replacementsRaw {
		if strValue, ok := value.(string); ok {
			replacements[key] = strValue
		}
	}
	return replacements
}

// parseFiles parses the files configuration for extraction.
func parseFiles(filesRaw []any) []registry.File {
	var files []registry.File
	for _, fileRaw := range filesRaw {
		fileMap, ok := fileRaw.(map[string]any)
		if !ok {
			continue
		}
		file := registry.File{}
		if name, ok := fileMap["name"].(string); ok {
			file.Name = name
		}
		if src, ok := fileMap["src"].(string); ok {
			file.Src = src
		}
		files = append(files, file)
	}
	return files
}

// parseOverrides parses platform-specific override configurations.
func parseOverrides(overridesRaw []any) ([]registry.Override, error) {
	var overrides []registry.Override
	for _, overrideRaw := range overridesRaw {
		overrideMap, ok := overrideRaw.(map[string]any)
		if !ok {
			continue
		}
		override := registry.Override{}
		if goos, ok := overrideMap["goos"].(string); ok {
			override.GOOS = goos
		}
		if goarch, ok := overrideMap["goarch"].(string); ok {
			override.GOARCH = goarch
		}
		if asset, ok := overrideMap["asset"].(string); ok {
			override.Asset = asset
		}
		if format, ok := overrideMap["format"].(string); ok {
			override.Format = format
		}
		// Parse files in override (for platform-specific extraction paths).
		if filesRaw, ok := overrideMap["files"].([]any); ok {
			override.Files = parseFiles(filesRaw)
		}
		// Parse replacements in override (for platform-specific OS/arch mappings).
		if replacementsRaw, ok := overrideMap["replacements"].(map[string]any); ok {
			override.Replacements = parseReplacements(replacementsRaw)
		}
		if err := parseOverrideVerification(&override, overrideMap); err != nil {
			return nil, err
		}
		overrides = append(overrides, override)
	}
	return overrides, nil
}

// parseOverrideVerification decodes verification-related blocks onto a single
// platform override. Returns an error if any block is malformed.
func parseOverrideVerification(override *registry.Override, overrideMap map[string]any) error {
	return parseVerificationBlockSet(overrideMap, "override ", []verificationField{
		{name: "checksum", target: &override.Checksum},
		{name: "cosign", target: &override.Cosign},
		{name: "slsa_provenance", target: &override.SLSAProvenance},
		{name: "minisign", target: &override.Minisign},
		{name: "github_artifact_attestations", target: &override.GitHubArtifactAttestations},
	})
}

// GetTool fetches tool metadata from inline definitions.
func (ar *AtmosRegistry) GetTool(owner, repo string) (*registry.Tool, error) {
	defer perf.Track(nil, "atmos.AtmosRegistry.GetTool")()

	key := fmt.Sprintf("%s/%s", owner, repo)
	tool, exists := ar.tools[key]
	if !exists {
		return nil, fmt.Errorf("%w: %s not found in inline registry", registry.ErrToolNotFound, key)
	}

	return tool, nil
}

// GetToolWithVersion fetches tool metadata and sets the version.
func (ar *AtmosRegistry) GetToolWithVersion(owner, repo, version string) (*registry.Tool, error) {
	defer perf.Track(nil, "atmos.AtmosRegistry.GetToolWithVersion")()

	tool, err := ar.GetTool(owner, repo)
	if err != nil {
		return nil, err
	}

	// Set version on the tool.
	copy := *tool
	copy.Version = version
	return &copy, nil
}

// GetLatestVersion is not supported for inline registries.
// Inline registries don't track version information.
func (ar *AtmosRegistry) GetLatestVersion(owner, repo string) (string, error) {
	defer perf.Track(nil, "atmos.AtmosRegistry.GetLatestVersion")()

	return "", fmt.Errorf("%w: inline registries do not support version queries", registry.ErrVersionQueryUnsupported)
}

// LoadLocalConfig is a no-op for inline registries.
func (ar *AtmosRegistry) LoadLocalConfig(configPath string) error {
	defer perf.Track(nil, "atmos.AtmosRegistry.LoadLocalConfig")()

	// Inline registries don't use local config.
	return nil
}

// Search searches tools in the inline registry.
func (ar *AtmosRegistry) Search(ctx context.Context, query string, opts ...registry.SearchOption) ([]*registry.Tool, error) {
	defer perf.Track(nil, "atmos.AtmosRegistry.Search")()

	var config registry.SearchConfig
	for _, opt := range opts {
		opt(&config)
	}
	tools, err := ar.ListAll(ctx)
	if err != nil {
		return nil, err
	}
	var results []*registry.Tool
	queryLower := strings.ToLower(query)
	for _, tool := range tools {
		id := strings.ToLower(tool.RepoOwner + "/" + tool.RepoName)
		if strings.Contains(id, queryLower) || matchesManagerPackage(tool, queryLower) {
			results = append(results, tool)
		}
	}
	results = results[min(max(config.Offset, 0), len(results)):]
	if config.Limit > 0 && config.Limit < len(results) {
		results = results[:config.Limit]
	}
	return results, nil
}

func matchesManagerPackage(tool *registry.Tool, queryLower string) bool {
	for _, name := range tool.Managers {
		if strings.Contains(strings.ToLower(name), queryLower) {
			return true
		}
	}
	return false
}

// ListAll returns all tools defined in the inline registry.
func (ar *AtmosRegistry) ListAll(ctx context.Context, opts ...registry.ListOption) ([]*registry.Tool, error) {
	defer perf.Track(nil, "atmos.AtmosRegistry.ListAll")()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	config := &registry.ListConfig{}
	for _, opt := range opts {
		opt(config)
	}
	tools := make([]*registry.Tool, 0, len(ar.tools))
	for _, tool := range ar.tools {
		tools = append(tools, tool)
	}
	// Inline definitions have no dates or popularity; use stable name order.
	slices.SortFunc(tools, func(a, b *registry.Tool) int {
		return strings.Compare(a.RepoOwner+"/"+a.RepoName, b.RepoOwner+"/"+b.RepoName)
	})
	start := min(max(config.Offset, 0), len(tools))
	tools = tools[start:]
	if config.Limit > 0 && config.Limit < len(tools) {
		tools = tools[:config.Limit]
	}
	return tools, nil
}

// GetMetadata returns metadata about the inline registry.
func (ar *AtmosRegistry) GetMetadata(ctx context.Context) (*registry.RegistryMetadata, error) {
	defer perf.Track(nil, "atmos.AtmosRegistry.GetMetadata")()

	return &registry.RegistryMetadata{
		Name:      "atmos-inline",
		Type:      "atmos",
		Source:    "inline (atmos.yaml)",
		Priority:  0,
		ToolCount: len(ar.tools),
	}, nil
}
