package registry

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cloudposse/atmos/pkg/perf"
)

// Error definitions for the registry package.
var (
	// ErrToolNotFound indicates a tool was not found in the registry.
	ErrToolNotFound = errors.New("tool not found")

	// ErrNoVersionsFound indicates no versions are available for a tool.
	ErrNoVersionsFound = errors.New("no versions found")

	// ErrVersionQueryUnsupported identifies catalogs that supply recipes without publishing a version list.
	ErrVersionQueryUnsupported = fmt.Errorf("%w: registry does not enumerate versions", ErrNoVersionsFound)

	// ErrInvalidToolSpec indicates the tool specification format is invalid.
	ErrInvalidToolSpec = errors.New("invalid tool specification")

	// ErrHTTPRequest indicates an HTTP request failed.
	ErrHTTPRequest = errors.New("HTTP request failed")

	// ErrHTTP404 indicates an HTTP 404 Not Found response.
	ErrHTTP404 = errors.New("HTTP 404 Not Found")

	// ErrRegistryParse indicates the registry file could not be parsed.
	ErrRegistryParse = errors.New("registry parse error")

	// ErrNoPackagesInRegistry indicates the registry contains no packages.
	ErrNoPackagesInRegistry = errors.New("no packages found in registry")

	// ErrNoAssetTemplate indicates no asset template is defined for the tool.
	ErrNoAssetTemplate = errors.New("no asset template defined")

	// ErrFileOperation indicates a file operation failed.
	ErrFileOperation = errors.New("file operation failed")

	// ErrUnknownRegistry indicates the registry name is not recognized.
	ErrUnknownRegistry = errors.New("unknown registry")

	// ErrRegistryNotRegistered indicates a registry factory has not been registered.
	ErrRegistryNotRegistered = errors.New("registry not registered")

	// ErrRegistryConfiguration indicates the registry configuration is invalid.
	ErrRegistryConfiguration = errors.New("invalid registry configuration")

	// ErrToolAlreadyExists indicates the tool version already exists in .tool-versions.
	ErrToolAlreadyExists = errors.New("tool already exists")

	// ErrNoValidTools indicates no valid tools were provided for installation.
	ErrNoValidTools = errors.New("no valid tools to install")
)

// SearchTotalProvider is an optional interface that registries can implement
// to provide the total count of search results (for pagination UI).
type SearchTotalProvider interface {
	GetLastSearchTotal() int
}

//go:generate go run go.uber.org/mock/mockgen@v0.6.0 -destination=mock_registry_test.go -package=registry github.com/cloudposse/atmos/pkg/toolchain/registry ToolRegistry

// ToolRegistry defines the interface for tool metadata registries.
// This abstraction allows multiple registry implementations (Aqua, custom URL-based, etc.)
// while keeping the toolchain package decoupled from specific registry formats.
type ToolRegistry interface {
	// GetTool fetches tool metadata from the registry.
	GetTool(owner, repo string) (*Tool, error)

	// GetToolWithVersion fetches tool metadata and resolves version-specific overrides.
	GetToolWithVersion(owner, repo, version string) (*Tool, error)

	// GetLatestVersion fetches the latest non-prerelease version for a tool.
	GetLatestVersion(owner, repo string) (string, error)

	// LoadLocalConfig is deprecated and will be removed. Returns nil for compatibility.
	LoadLocalConfig(configPath string) error

	// Search searches for tools matching the query string.
	// The query is matched against tool owner, repo, aliases, and description.
	// Results are sorted by relevance score.
	Search(ctx context.Context, query string, opts ...SearchOption) ([]*Tool, error)

	// ListAll returns all tools available in the registry.
	// Results can be paginated and sorted using options.
	ListAll(ctx context.Context, opts ...ListOption) ([]*Tool, error)

	// GetMetadata returns metadata about the registry itself.
	GetMetadata(ctx context.Context) (*RegistryMetadata, error)
}

// RegistryMetadata contains registry-level information.
type RegistryMetadata struct {
	Name        string
	Type        string // "aqua", "atmos"
	Source      string // URL
	Priority    int
	ToolCount   int
	LastUpdated time.Time
}

// SearchOption configures search behavior.
type SearchOption func(*SearchConfig)

// SearchConfig contains search configuration.
type SearchConfig struct {
	Limit         int
	Offset        int
	InstalledOnly bool
	AvailableOnly bool
}

// ListOption configures list behavior.
type ListOption func(*ListConfig)

// ListConfig contains list configuration.
type ListConfig struct {
	Limit  int
	Offset int
	Sort   string // "name", "date", "popularity"
}

// WithLimit sets the maximum number of results.
func WithLimit(limit int) SearchOption {
	defer perf.Track(nil, "registry.WithLimit")()

	return func(c *SearchConfig) {
		c.Limit = limit
	}
}

// WithOffset sets the starting offset for results.
func WithOffset(offset int) SearchOption {
	defer perf.Track(nil, "registry.WithOffset")()

	return func(c *SearchConfig) {
		c.Offset = offset
	}
}

// WithInstalledOnly filters to only show installed tools.
func WithInstalledOnly(installedOnly bool) SearchOption {
	defer perf.Track(nil, "registry.WithInstalledOnly")()

	return func(c *SearchConfig) {
		c.InstalledOnly = installedOnly
	}
}

// WithAvailableOnly filters to only show non-installed tools.
func WithAvailableOnly(availableOnly bool) SearchOption {
	defer perf.Track(nil, "registry.WithAvailableOnly")()

	return func(c *SearchConfig) {
		c.AvailableOnly = availableOnly
	}
}

// WithListLimit sets the maximum number of results for list operations.
func WithListLimit(limit int) ListOption {
	defer perf.Track(nil, "registry.WithListLimit")()

	return func(c *ListConfig) {
		c.Limit = limit
	}
}

// WithListOffset sets the starting offset for list operations.
func WithListOffset(offset int) ListOption {
	defer perf.Track(nil, "registry.WithListOffset")()

	return func(c *ListConfig) {
		c.Offset = offset
	}
}

// WithSort sets the sort order for list operations.
func WithSort(sort string) ListOption {
	defer perf.Track(nil, "registry.WithSort")()

	return func(c *ListConfig) {
		c.Sort = sort
	}
}

// PackageCoordinates returns the installation and lock identity. Aqua subpackages
// have separate artifacts even when their downloads come from the same GitHub repository.
func (t *Tool) PackageCoordinates() (string, string) {
	defer perf.Track(nil, "registry.Tool.PackageCoordinates")()
	if t.packageID != "" {
		owner, repo, _ := strings.Cut(t.packageID, "/")
		return owner, repo
	}

	return t.RepoOwner, t.RepoName
}

// BindAquaPackage records the selected backend and retains a subpackage's distinct artifact identity.
func (t *Tool) BindAquaPackage(id string) {
	defer perf.Track(nil, "registry.Tool.BindAquaPackage")()
	t.Backend = "aqua:" + id
	if strings.Count(id, "/") == 2 && ValidAquaPackageID(id) {
		t.packageID = id
	}
}

// Tool represents a single tool in the registry.
type Tool struct {
	packageID                  string
	Locator                    string `yaml:"locator,omitempty" json:"Locator,omitempty"` // Copyable, registry-qualified shorthand in discovery results.
	Unavailable                string `yaml:"unavailable,omitempty" json:"Unavailable,omitempty"`
	searchAliases              []string
	Backend                    string                     `yaml:"backend,omitempty" json:"Backend,omitempty"`
	Name                       string                     `yaml:"name"`
	Registry                   string                     `yaml:"registry"`
	Version                    string                     `yaml:"version"`
	Type                       string                     `yaml:"type"`
	Managers                   map[string]string          `yaml:"managers,omitempty" json:"Managers,omitempty"` // System recipe package identifiers, keyed by manager.
	RepoOwner                  string                     `yaml:"repo_owner"`
	RepoName                   string                     `yaml:"repo_name"`
	Asset                      string                     `yaml:"asset"`
	URL                        string                     `yaml:"url"`
	Path                       string                     `yaml:"path"` // Source path within the repo for github_content type.
	Format                     string                     `yaml:"format"`
	FormatOverrides            []FormatOverride           `yaml:"format_overrides"`
	Files                      []File                     `yaml:"files"`
	Overrides                  []Override                 `yaml:"overrides"`
	VersionOverrides           []VersionOverride          `yaml:"version_overrides"`
	SupportedIf                *SupportedIf               `yaml:"supported_if"`
	Replacements               map[string]string          `yaml:"replacements"`
	BinaryName                 string                     `yaml:"binary_name"`
	VersionPrefix              string                     `yaml:"version_prefix"`        // GitHub tag prefix (e.g., "v", "jq-"). Empty means no prefix.
	SourceURL                  string                     `yaml:"-"`                     // URL where the registry file was found (not serialized).
	SupportedEnvs              []string                   `yaml:"supported_envs"`        // Supported platforms (e.g., "darwin", "linux", "windows", "darwin/amd64").
	Rosetta2                   bool                       `yaml:"rosetta2"`              // Allow arm64 to fall back to amd64 on macOS via Rosetta 2.
	WindowsArmEmulation        bool                       `yaml:"windows_arm_emulation"` // Allow arm64 to fall back to amd64 on Windows.
	ErrorMessage               string                     `yaml:"error_message"`         // Custom error message for unsupported versions.
	VersionSource              string                     `yaml:"version_source"`        // Version source: "github_release" (default) or "github_tag".
	NoAsset                    bool                       `yaml:"no_asset"`              // Tool has no downloadable asset (e.g., go_install only).
	Checksum                   ChecksumConfig             `yaml:"checksum"`              // Checksum verification configuration.
	Cosign                     CosignConfig               `yaml:"cosign"`
	SLSAProvenance             SLSAProvenance             `yaml:"slsa_provenance"`
	Minisign                   MinisignConfig             `yaml:"minisign"`
	GitHubArtifactAttestations GitHubArtifactAttestations `yaml:"github_artifact_attestations"`
}

// File represents a file to be extracted from the archive.
type File struct {
	Name string `yaml:"name"`
	Src  string `yaml:"src"`
}

// FormatOverride represents a per-OS format override (e.g., zip on Windows, tar.gz on Linux).
type FormatOverride struct {
	GOOS   string `yaml:"goos"`
	Format string `yaml:"format"`
}

// Override represents platform-specific overrides.
type Override struct {
	GOOS                       string                     `yaml:"goos"`
	GOARCH                     string                     `yaml:"goarch"`
	Envs                       []string                   `yaml:"envs,omitempty"` // Supported environments for this override (e.g., "darwin/arm64").
	Type                       string                     `yaml:"type,omitempty"`
	Asset                      string                     `yaml:"asset"`
	URL                        string                     `yaml:"url,omitempty"`
	Format                     string                     `yaml:"format"`
	Files                      []File                     `yaml:"files"`
	Replacements               map[string]string          `yaml:"replacements"`
	Checksum                   ChecksumConfig             `yaml:"checksum,omitempty"`
	Cosign                     CosignConfig               `yaml:"cosign,omitempty"`
	SLSAProvenance             SLSAProvenance             `yaml:"slsa_provenance,omitempty"`
	Minisign                   MinisignConfig             `yaml:"minisign,omitempty"`
	GitHubArtifactAttestations GitHubArtifactAttestations `yaml:"github_artifact_attestations,omitempty"`
}

// SupportedIf represents conditions for when a tool is supported.
type SupportedIf struct {
	GOOS   string `yaml:"goos"`
	GOARCH string `yaml:"goarch"`
}

// ToolRegistryFile represents the structure of a tool registry YAML file.
type ToolRegistryFile struct {
	Tools []Tool `yaml:"tools"`
}

// AquaPackage represents a single package in the Aqua registry format.
// This struct matches the Aqua registry YAML fields exactly
// and is used only for parsing Aqua registry files.
type AquaPackage struct {
	Type       string `yaml:"type"`
	RepoOwner  string `yaml:"repo_owner"`
	RepoName   string `yaml:"repo_name"`
	Name       string `yaml:"name"`  // Used by http and some go_install types.
	Path       string `yaml:"path"`  // Used by go_install (Go module path) and github_content (path within repo).
	Asset      string `yaml:"asset"` // Used by github_release types.
	URL        string `yaml:"url"`   // Used by http types (complete URL).
	Format     string `yaml:"format"`
	BinaryName string `yaml:"binary_name"`
	// FormatOverrides provides per-OS format overrides (e.g., zip on Windows).
	FormatOverrides []FormatOverride `yaml:"format_overrides"`
	// Files specifies which files to extract from archive with their destination names.
	Files []File `yaml:"files"`
	// Overrides provides platform-specific (goos/goarch) configuration overrides.
	Overrides []AquaOverride `yaml:"overrides"`
	// Replacements provides OS/Arch string mappings (e.g., amd64 -> x86_64).
	Replacements map[string]string `yaml:"replacements"`
	// Additional Aqua fields.
	Description                string                     `yaml:"description"`
	SupportedEnvs              []string                   `yaml:"supported_envs"`
	Rosetta2                   bool                       `yaml:"rosetta2"`
	WindowsArmEmulation        bool                       `yaml:"windows_arm_emulation"`
	Checksum                   ChecksumConfig             `yaml:"checksum"`
	VersionConstraint          string                     `yaml:"version_constraint"`
	VersionOverrides           []VersionOverride          `yaml:"version_overrides"`
	VersionPrefix              string                     `yaml:"version_prefix"` // GitHub tag prefix (e.g., "v", "kustomize/").
	ErrorMessage               string                     `yaml:"error_message"`
	VersionSource              string                     `yaml:"version_source"` // Version source: "github_release" (default) or "github_tag".
	NoAsset                    bool                       `yaml:"no_asset"`
	Cosign                     CosignConfig               `yaml:"cosign"`
	SLSAProvenance             SLSAProvenance             `yaml:"slsa_provenance"`
	Minisign                   MinisignConfig             `yaml:"minisign"`
	GitHubArtifactAttestations GitHubArtifactAttestations `yaml:"github_artifact_attestations"`
}

// AquaOverride represents platform-specific overrides in Aqua format.
// Aqua uses 'goos' and 'goarch' (lowercase) as field names.
type AquaOverride struct {
	GOOS                       string                     `yaml:"goos"`
	GOARCH                     string                     `yaml:"goarch"`
	Envs                       []string                   `yaml:"envs"` // Supported environments for this override.
	Type                       string                     `yaml:"type"`
	URL                        string                     `yaml:"url"`
	Asset                      string                     `yaml:"asset"`
	Format                     string                     `yaml:"format"`
	Files                      []File                     `yaml:"files"`
	Replacements               map[string]string          `yaml:"replacements"`
	Checksum                   ChecksumConfig             `yaml:"checksum"`
	Cosign                     CosignConfig               `yaml:"cosign"`
	SLSAProvenance             SLSAProvenance             `yaml:"slsa_provenance"`
	Minisign                   MinisignConfig             `yaml:"minisign"`
	GitHubArtifactAttestations GitHubArtifactAttestations `yaml:"github_artifact_attestations"`
}

// ChecksumConfig represents checksum configuration for Aqua packages.
type ChecksumConfig struct {
	Type                       string                     `yaml:"type"`
	Asset                      string                     `yaml:"asset"` // Checksum asset filename (e.g., "sha256sum.txt").
	URL                        string                     `yaml:"url"`
	Algorithm                  string                     `yaml:"algorithm"`
	Enabled                    *bool                      `yaml:"enabled"`
	FileFormat                 string                     `yaml:"file_format"`
	Pattern                    ChecksumPattern            `yaml:"pattern"`
	Replacements               map[string]string          `yaml:"replacements"`
	Cosign                     CosignConfig               `yaml:"cosign"`
	Minisign                   MinisignConfig             `yaml:"minisign"`
	GitHubArtifactAttestations GitHubArtifactAttestations `yaml:"github_artifact_attestations"`
}

// ChecksumPattern describes Aqua regexp checksum-file extraction.
type ChecksumPattern struct {
	Checksum string `yaml:"checksum"`
	File     string `yaml:"file"`
}

// DownloadedFile describes a verification sidecar file.
type DownloadedFile struct {
	Type      string `yaml:"type"`
	RepoOwner string `yaml:"repo_owner"`
	RepoName  string `yaml:"repo_name"`
	Asset     string `yaml:"asset"`
	URL       string `yaml:"url"`
}

// CosignConfig represents Aqua cosign verification configuration.
type CosignConfig struct {
	Enabled     *bool          `yaml:"enabled"`
	Opts        []string       `yaml:"opts"`
	Signature   DownloadedFile `yaml:"signature"`
	Certificate DownloadedFile `yaml:"certificate"`
	Key         DownloadedFile `yaml:"key"`
	Bundle      DownloadedFile `yaml:"bundle"`
}

// SLSAProvenance represents Aqua slsa_provenance configuration.
type SLSAProvenance struct {
	Enabled   *bool  `yaml:"enabled"`
	Type      string `yaml:"type"`
	RepoOwner string `yaml:"repo_owner"`
	RepoName  string `yaml:"repo_name"`
	Asset     string `yaml:"asset"`
	URL       string `yaml:"url"`
	SourceURI string `yaml:"source_uri"`
	SourceTag string `yaml:"source_tag"`
}

// MinisignConfig represents Aqua minisign verification configuration.
type MinisignConfig struct {
	Enabled   *bool  `yaml:"enabled"`
	Type      string `yaml:"type"`
	RepoOwner string `yaml:"repo_owner"`
	RepoName  string `yaml:"repo_name"`
	Asset     string `yaml:"asset"`
	URL       string `yaml:"url"`
	PublicKey string `yaml:"public_key"`
}

// GitHubArtifactAttestations represents Aqua GitHub artifact attestation configuration.
type GitHubArtifactAttestations struct {
	Enabled        *bool  `yaml:"enabled"`
	PredicateType  string `yaml:"predicate_type"`
	SignerWorkflow string `yaml:"signer_workflow"`
}

// VersionOverride represents version-specific overrides for Aqua packages.
type VersionOverride struct {
	VersionConstraint          string                     `yaml:"version_constraint"`
	Type                       string                     `yaml:"type"`
	RepoOwner                  string                     `yaml:"repo_owner"`
	RepoName                   string                     `yaml:"repo_name"`
	Asset                      string                     `yaml:"asset"`
	URL                        string                     `yaml:"url"`
	Path                       string                     `yaml:"path"` // Source path within repo (github_content) or Go module path (go_install).
	Format                     string                     `yaml:"format"`
	FormatOverrides            []FormatOverride           `yaml:"format_overrides"`
	Rosetta2                   bool                       `yaml:"rosetta2"`
	WindowsArmEmulation        bool                       `yaml:"windows_arm_emulation"`
	SupportedEnvs              []string                   `yaml:"supported_envs"`
	Checksum                   ChecksumConfig             `yaml:"checksum"`
	Files                      []File                     `yaml:"files"`
	Overrides                  []AquaOverride             `yaml:"overrides"`
	Replacements               map[string]string          `yaml:"replacements"`
	ErrorMessage               string                     `yaml:"error_message"`
	VersionPrefix              string                     `yaml:"version_prefix"`
	Cosign                     CosignConfig               `yaml:"cosign"`
	SLSAProvenance             SLSAProvenance             `yaml:"slsa_provenance"`
	Minisign                   MinisignConfig             `yaml:"minisign"`
	GitHubArtifactAttestations GitHubArtifactAttestations `yaml:"github_artifact_attestations"`
}

// AquaRegistryFile represents the structure of an Aqua registry YAML file (uses 'packages' key).
type AquaRegistryFile struct {
	Packages []AquaPackage `yaml:"packages"`
}

// HasDownloadedFile reports whether any meaningful field is set on a sidecar
// file descriptor. Used to decide whether an override should be applied.
func HasDownloadedFile(f *DownloadedFile) bool {
	defer perf.Track(nil, "registry.HasDownloadedFile")()

	return f != nil && (f.Type != "" || f.RepoOwner != "" || f.RepoName != "" || f.Asset != "" || f.URL != "")
}

// HasChecksumConfig reports whether any meaningful field is set on a checksum
// configuration.
func HasChecksumConfig(c *ChecksumConfig) bool {
	defer perf.Track(nil, "registry.HasChecksumConfig")()

	if c == nil {
		return false
	}
	return hasChecksumScalarConfig(c) ||
		hasChecksumPatternConfig(c) ||
		len(c.Replacements) > 0 ||
		HasCosignConfig(&c.Cosign) ||
		HasMinisignConfig(&c.Minisign) ||
		HasGitHubArtifactAttestations(&c.GitHubArtifactAttestations)
}

func hasChecksumScalarConfig(c *ChecksumConfig) bool {
	return c.Enabled != nil || c.Type != "" || c.Asset != "" || c.URL != "" || c.Algorithm != "" || c.FileFormat != ""
}

func hasChecksumPatternConfig(c *ChecksumConfig) bool {
	return c.Pattern.Checksum != "" || c.Pattern.File != ""
}

// HasCosignConfig reports whether any meaningful field is set on a cosign
// verification configuration.
func HasCosignConfig(c *CosignConfig) bool {
	defer perf.Track(nil, "registry.HasCosignConfig")()

	if c == nil {
		return false
	}
	return c.Enabled != nil ||
		len(c.Opts) > 0 ||
		HasDownloadedFile(&c.Signature) ||
		HasDownloadedFile(&c.Certificate) ||
		HasDownloadedFile(&c.Key) ||
		HasDownloadedFile(&c.Bundle)
}

// HasSLSAProvenance reports whether any meaningful field is set on a SLSA
// provenance configuration.
func HasSLSAProvenance(s *SLSAProvenance) bool {
	defer perf.Track(nil, "registry.HasSLSAProvenance")()

	if s == nil {
		return false
	}
	return s.Enabled != nil ||
		s.Type != "" ||
		s.RepoOwner != "" ||
		s.RepoName != "" ||
		s.Asset != "" ||
		s.URL != "" ||
		s.SourceURI != "" ||
		s.SourceTag != ""
}

// HasMinisignConfig reports whether any meaningful field is set on a minisign
// verification configuration.
func HasMinisignConfig(m *MinisignConfig) bool {
	defer perf.Track(nil, "registry.HasMinisignConfig")()

	if m == nil {
		return false
	}
	return m.Enabled != nil ||
		m.Type != "" ||
		m.RepoOwner != "" ||
		m.RepoName != "" ||
		m.Asset != "" ||
		m.URL != "" ||
		m.PublicKey != ""
}

// HasGitHubArtifactAttestations reports whether any meaningful field is set on
// a GitHub artifact attestation configuration.
func HasGitHubArtifactAttestations(g *GitHubArtifactAttestations) bool {
	defer perf.Track(nil, "registry.HasGitHubArtifactAttestations")()

	if g == nil {
		return false
	}
	return g.Enabled != nil || g.PredicateType != "" || g.SignerWorkflow != ""
}
