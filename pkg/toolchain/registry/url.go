package registry

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/expr-lang/expr"
	goversion "github.com/hashicorp/go-version"
	"gopkg.in/yaml.v3"

	errUtils "github.com/cloudposse/atmos/errors"
	github "github.com/cloudposse/atmos/pkg/github"
	httpClient "github.com/cloudposse/atmos/pkg/http"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
)

const (
	versionLogKey = "version" // Log key for version information.
)

// URLRegistry fetches tool metadata from a custom URL.
// Supports two modes:
// 1. Single index file (source ends with .yaml/.yml) - all packages in one file.
// 2. Directory structure (source ends with / or no extension) - per-tool registry files.
type URLRegistry struct {
	loadOnce   sync.Once
	indexErr   error
	baseURL    string
	ref        string // Git ref (tag, branch, commit) for pinning registry version.
	client     httpClient.Client
	cache      map[string]*Tool // Simple in-memory cache for per-tool lookups.
	indexCache map[string]*Tool // Cache for index-based lookups.
	isIndexURL bool             // True if baseURL points to a single index file.
}

// NewURLRegistry creates a new URL-based registry.
// If ref is provided and the URL is a GitHub raw content URL, the ref will be
// substituted into the URL path to fetch from that specific Git ref.
func NewURLRegistry(baseURL string, ref string) *URLRegistry {
	defer perf.Track(nil, "registry.NewURLRegistry")()
	reg := newURLRegistry(baseURL, ref)
	reg.ensureIndex()
	return reg
}

func newURLRegistry(baseURL, ref string) *URLRegistry {
	defer perf.Track(nil, "registry.NewURLRegistry")()

	// Apply ref to GitHub raw URLs if provided.
	resolvedURL := applyGitHubRef(baseURL, ref)

	// Detect if source is a single index file or directory.
	isIndexFile := strings.HasSuffix(resolvedURL, ".yaml") || strings.HasSuffix(resolvedURL, ".yml")

	reg := &URLRegistry{
		baseURL:    resolvedURL,
		ref:        ref,
		client:     httpClient.NewDefaultClient(httpClient.WithGitHubToken(github.GetGitHubToken())),
		cache:      make(map[string]*Tool),
		indexCache: make(map[string]*Tool),
		isIndexURL: isIndexFile,
	}

	return reg
}

func (ur *URLRegistry) ensureIndex() {
	ur.loadOnce.Do(func() {
		if !ur.isIndexURL {
			return
		}
		ur.indexErr = ur.loadIndex()
		if errors.Is(ur.indexErr, ErrToolNotFound) {
			ur.isIndexURL = false
		}
	})
}

// applyGitHubRef transforms a GitHub URL to a raw content URL at a specific Git ref.
// Converts: https://github.com/{owner}/{repo} with ref and path
// To: https://raw.githubusercontent.com/{owner}/{repo}/{ref}/{path}
// A URL on the GitHub Enterprise Server host configured via RepoEndpoints
// (GITHUB_SERVER_URL) is converted the same way, but to that host's own /raw/ path instead of
// raw.githubusercontent.com. This is a user-supplied custom registry source
// (toolchain.registries[].source), so both public github.com and the configured GHES host are
// recognized regardless of which one the user's own repositories use. If ref is empty or the
// URL is not a recognized GitHub host, returns the original URL unchanged.
func applyGitHubRef(baseURL string, ref string) string {
	if ref == "" || strings.Contains(baseURL, "raw.githubusercontent.com") {
		return baseURL
	}

	parsed, err := url.Parse(baseURL)
	if err != nil {
		return baseURL
	}

	// Already a raw URL under the configured GitHub Enterprise Server host's own /raw/ path:
	// GHES serves raw content from the same host instead of a separate raw.githubusercontent.com
	// subdomain (see github.Endpoints.RawURL), so this can't be caught by the
	// raw.githubusercontent.com check above. Return it unchanged -- parsing it as an owner/repo
	// web URL below would treat the leading "raw" path segment as the owner and the real owner
	// as the repo (e.g. ".../raw/owner/repo/main/registry.yaml" would become owner="raw",
	// repo="owner", producing a doubled ".../raw/raw/owner/<ref>/repo/main/registry.yaml").
	if endpoints := github.RepoEndpoints(); endpoints.Host != "github.com" && endpoints.IsHost(parsed.Host) && strings.HasPrefix(parsed.Path, "/raw/") {
		return baseURL
	}

	target, ok := matchGitHubEndpoints(parsed.Host)
	if !ok {
		// Not a GitHub URL.
		return baseURL
	}

	coords, ok := parseOwnerRepoPath(parsed.Path)
	if !ok {
		// The URL doesn't have owner/repo after the host.
		return baseURL
	}

	return target.RawURL(coords.owner, coords.repo, ref, coords.path)
}

// matchGitHubEndpoints reports which Endpoints value a raw-content host belongs to: a host that
// normalizes to "github.com" (case-insensitive, default port stripped, e.g. "GitHub.Com" or
// "github.com:443") always resolves to the public github.com shape -- even if RepoEndpoints
// resolves to a different GHES host in this environment, since the input URL explicitly named
// github.com -- otherwise the host must match the configured GHES host from RepoEndpoints.
// Endpoints.IsHost applies the same normalization for both comparisons.
func matchGitHubEndpoints(host string) (github.Endpoints, bool) {
	githubCom := github.Endpoints{Host: "github.com"}
	if githubCom.IsHost(host) {
		return githubCom, true
	}
	if endpoints := github.RepoEndpoints(); endpoints.IsHost(host) {
		return endpoints, true
	}
	return github.Endpoints{}, false
}

// ownerRepoPath holds the owner, repo, and path components parsed from a registry source URL.
type ownerRepoPath struct {
	owner string
	repo  string
	path  string
}

// parseOwnerRepoPath splits a URL path of the form "/owner/repo" or
// "/owner/repo/path/to/file.yaml" into its owner, repo, and path components. When no path
// segment follows owner/repo, path defaults to "registry.yaml" (the index file at the repo
// root). Returns ok=false when the path doesn't have at least owner and repo segments.
func parseOwnerRepoPath(urlPath string) (ownerRepoPath, bool) {
	parts := strings.Split(strings.Trim(urlPath, "/"), "/")
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return ownerRepoPath{}, false
	}

	path := "registry.yaml"
	if len(parts) > 2 {
		path = strings.Join(parts[2:], "/")
	}

	return ownerRepoPath{owner: parts[0], repo: parts[1], path: path}, true
}

// ResolveShortName discovers a binary or repository name in an Aqua index.
func (ur *URLRegistry) ResolveShortName(name string) (string, string, error) {
	defer perf.Track(nil, "registry.URLRegistry.ResolveShortName")()
	ur.ensureIndex()
	if ur.indexErr != nil {
		return "", "", ur.indexErr
	}
	var found *Tool
	for _, t := range ur.indexCache {
		if t.Name != name && t.RepoName != name {
			continue
		}
		if found != nil {
			return "", "", fmt.Errorf("%w: ambiguous Aqua short name %q in %s", ErrInvalidToolSpec, name, ur.baseURL)
		}
		found = t
	}
	if found == nil {
		return "", "", ErrToolNotFound
	}
	return found.RepoOwner, found.RepoName, nil
}

// GetTool fetches tool metadata from the custom URL.
func (ur *URLRegistry) GetTool(owner, repo string) (*Tool, error) {
	defer perf.Track(nil, "registry.URLRegistry.GetTool")()

	ur.ensureIndex()
	cacheKey := fmt.Sprintf("%s/%s", owner, repo)

	// If using index file, check index cache first.
	if ur.isIndexURL {
		if ur.indexErr != nil {
			return nil, ur.indexErr
		}
		if tool, ok := ur.indexCache[cacheKey]; ok {
			return tool, nil
		}
		return nil, fmt.Errorf("%w: %s/%s not found in registry index",
			ErrToolNotFound, owner, repo)
	}

	// For directory-based registries, check per-tool cache.
	if cached, ok := ur.cache[cacheKey]; ok {
		return cached, nil
	}

	// Try multiple path patterns for directory-based registries.
	baseURL := strings.TrimSuffix(ur.baseURL, "/")
	possibleURLs := []string{
		fmt.Sprintf("%s/%s/%s/registry.yaml", baseURL, owner, repo),
		fmt.Sprintf("%s/%s/registry.yaml", baseURL, repo),
	}

	for _, url := range possibleURLs {
		tool, err := ur.fetchFromURL(url)
		if err == nil {
			// Cache the result.
			ur.cache[cacheKey] = tool
			return tool, nil
		}
		if !errors.Is(err, ErrToolNotFound) {
			return nil, err
		}
	}

	return nil, fmt.Errorf("%w: %s/%s not found in registry %s",
		ErrToolNotFound, owner, repo, ur.baseURL)
}

// GetToolWithVersion fetches tool metadata and resolves version-specific overrides.
func (ur *URLRegistry) GetToolWithVersion(owner, repo, version string) (*Tool, error) {
	defer perf.Track(nil, "registry.URLRegistry.GetToolWithVersion")()

	// Get base tool metadata.
	baseTool, err := ur.GetTool(owner, repo)
	if err != nil {
		return nil, err
	}

	// Work on a copy so we don't mutate the cached tool.
	toolCopy := *baseTool
	tool := &toolCopy

	// Set the version.
	tool.Version = version

	// Apply version overrides if present.
	if len(tool.VersionOverrides) > 0 {
		if err := applyVersionOverride(tool, version); err != nil {
			log.Warn("Failed to apply version override", "error", err, "owner", owner, "repo", repo, versionLogKey, version)
		}
	}

	return tool, nil
}

// GetLatestVersion is not implemented for URL registries.
// URL registries don't have version information; they only provide tool metadata.
func (ur *URLRegistry) GetLatestVersion(owner, repo string) (string, error) {
	defer perf.Track(nil, "registry.URLRegistry.GetLatestVersion")()

	return "", fmt.Errorf("%w: URL registries do not support version queries",
		ErrVersionQueryUnsupported)
}

// LoadLocalConfig is a no-op for URL registries.
func (ur *URLRegistry) LoadLocalConfig(configPath string) error {
	defer perf.Track(nil, "registry.URLRegistry.LoadLocalConfig")()

	// URL registries don't use local config.
	return nil
}

// fetchFromURL fetches and parses a registry file from a URL.
func (ur *URLRegistry) fetchFromURL(url string) (*Tool, error) {
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: failed to create request for %s: %w", ErrHTTPRequest, url, err)
	}

	resp, err := ur.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: failed to fetch %s: %w", ErrHTTPRequest, url, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("%w: %s", ErrToolNotFound, url)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: HTTP %d: %s", ErrHTTPRequest, resp.StatusCode, url)
	}

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}

	// Parse the registry file (Aqua format).
	var registryFile struct {
		Packages []Tool `yaml:"packages"`
	}

	if err := yaml.Unmarshal(data, &registryFile); err != nil {
		return nil, fmt.Errorf("%w: failed to parse registry YAML: %w", ErrRegistryParse, err)
	}

	if len(registryFile.Packages) == 0 {
		return nil, fmt.Errorf("%w: no packages found in registry file", ErrNoPackagesInRegistry)
	}

	return normalizeURLTool(&registryFile.Packages[0]), nil
}

func normalizeURLTool(tool *Tool) *Tool {
	if tool.Name == "" {
		tool.Name = tool.RepoName
	}
	if tool.BinaryName != "" {
		tool.Name = tool.BinaryName
	}
	if tool.Asset == "" {
		tool.Asset = tool.URL
	}
	return tool
}

// loadIndex fetches and caches all packages from an index file.
func (ur *URLRegistry) loadIndex() error {
	defer perf.Track(nil, "registry.URLRegistry.loadIndex")()

	req, err := http.NewRequest("GET", ur.baseURL, nil)
	if err != nil {
		return fmt.Errorf("%w: failed to create request for %s: %w", ErrHTTPRequest, ur.baseURL, err)
	}

	resp, err := ur.client.Do(req)
	if err != nil {
		return fmt.Errorf("%w: failed to fetch index %s: %w", ErrHTTPRequest, ur.baseURL, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode == http.StatusNotFound {
			return fmt.Errorf("%w: %s", ErrToolNotFound, ur.baseURL)
		}
		return fmt.Errorf("%w: HTTP %d: %s", ErrHTTPRequest, resp.StatusCode, ur.baseURL)
	}

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("failed to read index: %w", err)
	}

	// Parse the index file (Aqua format with multiple packages).
	var indexFile struct {
		Packages []Tool `yaml:"packages"`
	}

	if err := yaml.Unmarshal(data, &indexFile); err != nil {
		return fmt.Errorf("%w: failed to parse index YAML: %w", ErrRegistryParse, err)
	}

	if len(indexFile.Packages) == 0 {
		return fmt.Errorf("%w: no packages found in index file", ErrNoPackagesInRegistry)
	}

	ur.cachePackages(indexFile.Packages)
	return nil
}

// cachePackages caches all packages from the index file.
func (ur *URLRegistry) cachePackages(packages []Tool) {
	for i := range packages {
		tool := normalizeURLTool(&packages[i])
		ur.indexCache[tool.RepoOwner+"/"+tool.RepoName] = tool
	}
}

// Search searches tools in the URL registry.
// URL registries don't support full search, so this returns empty results.
func (ur *URLRegistry) Search(ctx context.Context, query string, opts ...SearchOption) ([]*Tool, error) {
	defer perf.Track(nil, "registry.URLRegistry.Search")()

	// URL registries don't support search, return empty.
	return []*Tool{}, nil
}

// ListAll lists all tools in the URL registry.
// URL registries don't support listing, so this returns empty results.
func (ur *URLRegistry) ListAll(ctx context.Context, opts ...ListOption) ([]*Tool, error) {
	defer perf.Track(nil, "registry.URLRegistry.ListAll")()

	// URL registries don't support full listing, return empty.
	return []*Tool{}, nil
}

// GetMetadata returns metadata about the URL registry.
func (ur *URLRegistry) GetMetadata(ctx context.Context) (*RegistryMetadata, error) {
	defer perf.Track(nil, "registry.URLRegistry.GetMetadata")()

	return &RegistryMetadata{
		Name:      "url-registry",
		Type:      "aqua",
		Source:    ur.baseURL,
		Priority:  0,
		ToolCount: 0, // Unknown for URL registries
	}, nil
}

// applyVersionOverride applies version-specific overrides to the tool.
// It evaluates version constraints and applies the first matching override.
// Aqua uses expressions like:
//   - `Version == "v0.0.1"` - Exact version match
//   - `semver("<= 0.0.16")` - Semver constraint
//   - `"true"` - Catch-all (matches any version)
func applyVersionOverride(tool *Tool, version string) error {
	defer perf.Track(nil, "registry.applyVersionOverride")()

	for i := range tool.VersionOverrides {
		override := &tool.VersionOverrides[i]
		matches, err := evaluateVersionConstraint(override.VersionConstraint, version)
		if err != nil {
			log.Debug("Failed to evaluate version constraint", "constraint", override.VersionConstraint, versionLogKey, version, "error", err)
			continue
		}

		if !matches {
			continue
		}

		// Apply the override fields to the tool.
		applyOverrideFields(tool, override, version)
		return nil
	}

	// No matching override found - this is not an error.
	log.Debug("No matching version override", versionLogKey, version, "overrides_count", len(tool.VersionOverrides))
	return nil
}

// applyOverrideFields applies version override fields to the tool.
func applyOverrideFields(tool *Tool, override *VersionOverride, version string) {
	if override.Asset != "" {
		tool.Asset = override.Asset
	}
	if override.Format != "" {
		tool.Format = override.Format
	}
	if len(override.Files) > 0 {
		tool.Files = override.Files
	}
	if len(override.Replacements) > 0 {
		tool.Replacements = override.Replacements
	}
	log.Debug("Applied version override", versionLogKey, version, "constraint", override.VersionConstraint, "asset", tool.Asset, "format", tool.Format)
}

// evaluateVersionConstraint evaluates an Aqua version constraint expression using expr-lang.
// This uses the same expression engine as the aqua registry for consistent behavior.
// Supports: literal true/false, Version ==, semver(), semverWithVersion(), compound expressions.
func evaluateVersionConstraint(constraint, version string) (bool, error) {
	defer perf.Track(nil, "registry.evaluateVersionConstraint")()

	constraint = strings.TrimSpace(constraint)
	if constraint == "" {
		return false, nil
	}

	// Handle literal true/false (with optional quotes).
	lower := strings.ToLower(strings.Trim(constraint, `"`))
	if lower == "true" {
		return true, nil
	}
	if lower == "false" {
		return false, nil
	}

	// Build expr-lang environment with Aqua-compatible functions.
	semverFn := func(constraintStr string) bool {
		return compareSemver(constraintStr, version)
	}

	env := map[string]interface{}{
		"Version":           version,
		"SemVer":            version, // URL registry doesn't use version_prefix.
		"semver":            semverFn,
		"semverWithVersion": compareSemver,
		"trimPrefix":        func(prefix, s string) string { return strings.TrimPrefix(s, prefix) },
	}

	program, err := expr.Compile(constraint, expr.Env(env))
	if err != nil {
		return false, fmt.Errorf("%w: %q: %w", errUtils.ErrUnsupportedVersionConstraint, constraint, err)
	}

	output, err := expr.Run(program, env)
	if err != nil {
		return false, fmt.Errorf("%w: %q: %w", errUtils.ErrUnsupportedVersionConstraint, constraint, err)
	}

	result, ok := output.(bool)
	if !ok {
		return false, fmt.Errorf("%w: expression %q did not return a boolean", errUtils.ErrUnsupportedVersionConstraint, constraint)
	}

	return result, nil
}

// compareSemver evaluates a semver constraint string against a version using hashicorp/go-version.
// Supports comma-separated AND constraints: ">= 1.0.0, < 2.0.0".
func compareSemver(constraintStr, ver string) bool {
	sv1, err := goversion.NewVersion(ver)
	if err != nil {
		return false
	}

	for _, part := range strings.Split(strings.TrimSpace(constraintStr), ",") {
		c := strings.TrimSpace(part)
		if !evaluateSemverOp(sv1, c) {
			return false
		}
	}
	return true
}

// evaluateSemverOp evaluates a single semver comparison operator.
func evaluateSemverOp(sv1 *goversion.Version, constraint string) bool {
	type opEntry struct {
		prefix string
		fn     func(*goversion.Version) bool
	}

	ops := []opEntry{
		{">=", sv1.GreaterThanOrEqual},
		{"<=", sv1.LessThanOrEqual},
		{"!=", func(v *goversion.Version) bool { return !sv1.Equal(v) }},
		{">", sv1.GreaterThan},
		{"<", sv1.LessThan},
		{"=", sv1.Equal},
	}

	for _, op := range ops {
		if s := strings.TrimPrefix(constraint, op.prefix); s != constraint {
			sv2, err := goversion.NewVersion(strings.TrimSpace(s))
			if err != nil {
				return false
			}
			return op.fn(sv2)
		}
	}
	return false
}
