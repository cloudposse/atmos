package toolchain

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"

	"github.com/Masterminds/semver/v3"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/data"
	"github.com/cloudposse/atmos/pkg/github"
	"github.com/cloudposse/atmos/pkg/perf"
	nativeinstaller "github.com/cloudposse/atmos/pkg/toolchain/installer"
	"github.com/cloudposse/atmos/pkg/ui"
	"github.com/cloudposse/atmos/pkg/ui/theme"
)

// ToolVersionInfo is the --format=json output shape for a single resolved tool version
// (i.e. `atmos toolchain get <tool> --format=json`, without --all).
type ToolVersionInfo struct {
	Backend   string `json:"backend,omitempty" yaml:"backend,omitempty"`
	Source    string `json:"source,omitempty" yaml:"source,omitempty"`
	Tool      string `json:"tool" yaml:"tool"`
	Version   string `json:"version" yaml:"version"`
	Installed bool   `json:"installed" yaml:"installed"`
}

// ToolVersionListEntry is one entry in ToolVersionList.Versions.
type ToolVersionListEntry struct {
	Version   string `json:"version" yaml:"version"`
	Installed bool   `json:"installed" yaml:"installed"`
	Default   bool   `json:"default" yaml:"default"`
}

// ToolVersionList is the --format=json output shape for `atmos toolchain get <tool> --all --format=json`.
type ToolVersionList struct {
	Backend        string                 `json:"backend,omitempty" yaml:"backend,omitempty"`
	Enumeration    string                 `json:"enumeration,omitempty" yaml:"enumeration,omitempty"`
	Source         string                 `json:"source,omitempty" yaml:"source,omitempty"`
	Tool           string                 `json:"tool" yaml:"tool"`
	DefaultVersion string                 `json:"default_version,omitempty" yaml:"default_version,omitempty"`
	Versions       []ToolVersionListEntry `json:"versions" yaml:"versions"`
}

// supportedListFormats are the values ListToolVersions accepts for format.
var supportedListFormats = []string{"table", "plain", "json"}

// ListToolVersions handles the logic for listing tool versions.
func ListToolVersions(showAll bool, limit int, toolName, format string) error {
	defer perf.Track(nil, "toolchain.ListToolVersions")()

	if !slices.Contains(supportedListFormats, format) {
		return fmt.Errorf("%w: %q (supported: %v)", errUtils.ErrInvalidFlagValue, format, supportedListFormats)
	}
	if format == "plain" && showAll {
		return errUtils.ErrToolchainPlainFormatWithAllFlag
	}

	if toolName == "" {
		return listConfiguredToolVersions(showAll, limit, format)
	}

	selection, err := inspectSystem(toolName, "")
	if err != nil {
		return err
	}
	if selection != nil {
		list, err := selection.versionList(showAll, limit)
		if err != nil {
			return err
		}
		return printNamedVersionList(&list, showAll, format)
	}
	filePath := GetToolVersionsFilePath()
	installer := NewInstaller()

	key, pin, err := inspectionManifestEntry(installer, toolName, "", filePath)
	if err != nil {
		return fmt.Errorf("invalid tool name: %w", err)
	}
	installer, owner, repo, err := installer.BindToolSpec(toolName, pin)
	if err != nil {
		return fmt.Errorf("invalid tool name: %w", err)
	}
	resolvedKey := owner + "/" + repo

	versions, defaultVersion, err := getVersions(installer, &versionOptions{showAll, limit, owner, repo, key, resolvedKey, filePath})
	if err != nil {
		return err
	}

	versions = dedupeAndSort(versions)
	installed := markSelectedInstalled(installer, toolName, owner, repo, versions)

	source, backend := installer.BoundSource()
	switch format {
	case "plain":
		return printVersionsPlain(defaultVersion)
	case "json":
		return printVersionsJSON(ToolVersionInfo{Tool: resolvedKey, Source: source, Backend: backend, Version: defaultVersion, Installed: installed[defaultVersion]}, showAll, versions, installed)
	default:
		if backend != "" {
			ui.Writef("Source %s %s\n", source, backend)
		}
		installedStyle, notInstalledStyle := selectStyles()
		printVersionsTable(versions, defaultVersion, installed, &installedStyle, &notInstalledStyle)
		return nil
	}
}

type versionOptions struct {
	ShowAll     bool
	Limit       int
	Owner       string
	Repo        string
	ToolName    string
	ResolvedKey string
	FilePath    string
}

func getVersions(installer *Installer, opts *versionOptions) ([]string, string, error) {
	primaryKey, alternateKey := opts.ResolvedKey, opts.ToolName
	_, backend := installer.BoundSource()
	if backend != "" {
		// A qualified declaration can select a different recipe than its canonical ID.
		primaryKey, alternateKey = opts.ToolName, opts.ResolvedKey
	}
	if opts.ShowAll {
		defaultVersion := getDefaultFromFile(opts.FilePath, primaryKey, alternateKey)
		allVersions, err := selectedVersions(installer, opts, defaultVersion)
		if err != nil {
			return nil, "", fmt.Errorf("failed to fetch versions from GitHub: %w", err)
		}
		return allVersions, defaultVersion, nil
	}

	toolVersions, err := LoadToolVersions(opts.FilePath)
	if err != nil {
		return nil, "", fmt.Errorf("failed to load .tool-versions: %w", err)
	}

	fileVersions, exists := toolVersions.Tools[primaryKey]
	if !exists {
		fileVersions, exists = toolVersions.Tools[alternateKey]
		if !exists {
			return nil, "", fmt.Errorf("%w: tool '%s' not found in %s", ErrToolNotFound, opts.ToolName, opts.FilePath)
		}
	}
	if len(fileVersions) == 0 {
		return nil, "", fmt.Errorf("%w: no versions configured for tool '%s' in %s", ErrNoVersionsFound, opts.ToolName, opts.FilePath)
	}
	return fileVersions, fileVersions[0], nil
}

// inspectionManifestEntry permits copying a catalog locator from discovery even
// when the project declared an alias of the same catalog entry.
func inspectionManifestEntry(inst *Installer, name, version, file string) (string, string, error) {
	manifest, err := LoadToolVersions(file)
	if errors.Is(err, os.ErrNotExist) || (err != nil && version != "") {
		return name, "", nil
	}
	if err != nil {
		return "", "", err
	}
	if versions := manifest.Tools[name]; len(versions) > 0 {
		return name, versions[0], nil
	}
	if len(manifest.Tools) == 0 {
		return name, "", nil
	}
	scoped, _, _, err := inst.BindToolSpec(name, version)
	if err != nil {
		return "", "", err
	}
	key, err := scoped.MiseManifestKey(manifest.Tools)
	if err != nil {
		return "", "", err
	}
	if key == "" {
		return name, "", nil
	}
	return key, manifest.Tools[key][0], nil
}

func selectedVersions(inst *Installer, opts *versionOptions, pin string) ([]string, error) {
	_, backend := inst.BoundSource()
	if backend == "" {
		return nativeRecipeVersions(context.Background(), opts.Owner, opts.Repo, versionSource{}, opts.Limit)
	}
	candidates, err := inst.BoundCandidates()
	if err != nil {
		return nil, err
	}
	var all []string
	for _, candidate := range candidates {
		versions, err := candidateVersions(inst, candidate, pin)
		if err != nil {
			return nil, err
		}
		for _, v := range versions {
			if candidate.AcceptsVersion(v) {
				all = append(all, v)
			}
		}
	}
	all = dedupeAndSort(all)
	if opts.Limit > 0 && len(all) > opts.Limit {
		all = all[len(all)-opts.Limit:]
	}
	return all, nil
}

func candidateVersions(inst *Installer, candidate nativeinstaller.ToolCandidate, pin string) ([]string, error) {
	scoped, err := inst.BindCandidate(candidate)
	if err != nil {
		return nil, err
	}
	if !candidate.AcceptsVersion(pin) {
		pin = ""
	}
	recipe, err := scoped.FindTool(candidate.Owner, candidate.Repo, pin)
	if err != nil {
		return nil, err
	}
	return nativeRecipeVersions(context.Background(), recipe.RepoOwner, recipe.RepoName, versionSource{recipe.VersionSource, recipe.VersionPrefix}, 0)
}

func markSelectedInstalled(inst *Installer, name, owner, repo string, versions []string) map[string]bool {
	_, backend := inst.BoundSource()
	if backend == "" {
		return markInstalled(inst, owner, repo, versions)
	}
	installed := make(map[string]bool, len(versions))
	for _, v := range versions {
		scoped, o, r, err := inst.BindToolSpec(name, v)
		if err != nil {
			continue
		}
		_, err = scoped.FindBinaryPath(o, r, v)
		installed[v] = err == nil
	}
	return installed
}

var errUnsupportedVersionSource = errors.New("version enumeration unavailable")

type versionSource struct{ kind, prefix string }

func nativeRecipeVersions(ctx context.Context, owner, repo string, source versionSource, limit int) ([]string, error) {
	switch source.kind {
	case "", "github_release":
		return nativeReleaseVersions(owner, repo, source.prefix, limit)
	case "github_tag":
		tags, err := github.ListToolchainTags(ctx, owner, repo)
		if err != nil {
			return nil, err
		}
		versions := make([]string, 0, len(tags))
		for _, tag := range tags {
			version, ok := strings.CutPrefix(tag.GetName(), source.prefix)
			if !ok || version == "" {
				continue
			}
			versions = append(versions, version)
			if limit > 0 && len(versions) == limit {
				break
			}
		}
		return versions, nil
	default:
		return nil, fmt.Errorf("%w for %s", errUnsupportedVersionSource, source.kind)
	}
}

func nativeReleaseVersions(owner, repo, prefix string, limit int) ([]string, error) {
	versions, err := fetchAllGitHubVersions(owner, repo, limit)
	if err != nil {
		return nil, err
	}
	versions = slices.Clone(versions)
	for i, version := range versions {
		versions[i] = strings.TrimPrefix(version, prefix)
	}
	return versions, nil
}

func getDefaultFromFile(filePath, resolvedKey, toolName string) string {
	toolVersions, err := LoadToolVersions(filePath)
	if err != nil {
		return ""
	}
	if configured, ok := toolVersions.Tools[resolvedKey]; ok && len(configured) > 0 {
		return configured[0]
	}
	if configured, ok := toolVersions.Tools[toolName]; ok && len(configured) > 0 {
		return configured[0]
	}
	return ""
}

func dedupeAndSort(versions []string) []string {
	seen := make(map[string]struct{})
	unique := []string{}
	for _, v := range versions {
		if _, exists := seen[v]; !exists {
			seen[v] = struct{}{}
			unique = append(unique, v)
		}
	}
	return sortVersionsSemver(unique)
}

func markInstalled(installer *Installer, owner, repo string, versions []string) map[string]bool {
	installed := make(map[string]bool, len(versions))
	for _, v := range versions {
		_, err := installer.FindBinaryPath(owner, repo, v)
		installed[v] = err == nil
	}
	return installed
}

// selectStyles distinguishes installed versions using theme colors or bold text when color is unavailable.
func selectStyles() (lipgloss.Style, lipgloss.Style) {
	// Use ui.GetColorProfile() instead of termenv.ColorProfile() to respect
	// atmos's terminal detection (handles Terminal.app 256-color limitation).
	profile := ui.GetColorProfile()
	if profile == termenv.ANSI256 || profile == termenv.TrueColor {
		return lipgloss.NewStyle().Foreground(lipgloss.Color(theme.GetCurrentColorScheme().TextPrimary)), // white
			lipgloss.NewStyle().Foreground(lipgloss.Color(theme.GetCurrentColorScheme().TextMuted)) // gray
	}
	return lipgloss.NewStyle().Bold(true), lipgloss.NewStyle()
}

// printVersionsTable displays versions with caller-supplied styles and marks the default version.
func printVersionsTable(versions []string, defaultVersion string, installed map[string]bool, installedStyle, notInstalledStyle *lipgloss.Style) {
	for _, v := range versions {
		indicator := " "
		if v == defaultVersion {
			indicator = theme.GetCurrentStyles().Checkmark.Render()
		}
		if installed[v] {
			ui.Writef("%s %s", indicator, installedStyle.Render(v))
		} else {
			ui.Writef("%s %s", indicator, notInstalledStyle.Render(v))
		}
	}
}

// printVersionsPlain writes just the bare resolved version string to the data channel (stdout),
// with no styling — intended for shell substitution in scripts/CI.
func printVersionsPlain(defaultVersion string) error {
	return data.Writeln(defaultVersion)
}

// printVersionsJSON writes structured tool-version data to the data channel (stdout).
func printVersionsJSON(info ToolVersionInfo, showAll bool, versions []string, installed map[string]bool) error {
	if showAll {
		entries := make([]ToolVersionListEntry, 0, len(versions))
		for _, v := range versions {
			entries = append(entries, ToolVersionListEntry{
				Version:   v,
				Installed: installed[v],
				Default:   v == info.Version,
			})
		}
		return data.WriteJSON(ToolVersionList{
			Source: info.Source, Backend: info.Backend, Tool: info.Tool,
			DefaultVersion: info.Version,
			Versions:       entries,
		})
	}

	return data.WriteJSON(info)
}

// sortVersionsSemver sorts versions in semantic version order.
func sortVersionsSemver(versions []string) []string {
	// Create a slice of semver versions
	var semverVersions []*semver.Version
	var nonSemverVersions []string

	for _, version := range versions {
		// Handle special versions like "latest", "system", etc.
		if isSpecialVersion(version) {
			nonSemverVersions = append(nonSemverVersions, version)
			continue
		}

		// Try to parse as semver
		v, err := semver.NewVersion(version)
		if err != nil {
			// If it's not a valid semver, treat it as a special version
			nonSemverVersions = append(nonSemverVersions, version)
			continue
		}
		semverVersions = append(semverVersions, v)
	}

	// Sort semver versions
	sort.Sort(semver.Collection(semverVersions))

	// Convert back to strings
	var result []string
	for _, v := range semverVersions {
		result = append(result, v.Original())
	}

	// Add non-semver versions at the end, sorted alphabetically
	sort.Strings(nonSemverVersions)
	result = append(result, nonSemverVersions...)

	return result
}

// isSpecialVersion checks if a version string is a special version (not semver).
func isSpecialVersion(version string) bool {
	specialVersions := []string{
		"latest", "system", "current", "stable", "nightly", "dev", "master", "main",
		"head", "tip", "edge", "beta", "alpha", "rc", "pre", "snapshot",
	}

	versionLower := strings.ToLower(version)
	for _, special := range specialVersions {
		if versionLower == special || strings.HasPrefix(versionLower, special) {
			return true
		}
	}

	return false
}

func printNamedVersionList(list *ToolVersionList, showAll bool, format string) error {
	switch format {
	case "json":
		if showAll {
			return data.WriteJSON(list)
		}
		return data.WriteJSON(configuredDefaultVersions([]ToolVersionList{*list})[0])
	case "plain":
		return printVersionsPlain(list.DefaultVersion)
	default:
		return printConfiguredToolVersions([]ToolVersionList{*list}, showAll, format)
	}
}
