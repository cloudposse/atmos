package toolchain

import (
	"fmt"
	"os"
	"path"
	"sort"

	"github.com/Masterminds/semver/v3"
	log "github.com/charmbracelet/log"

	"github.com/cloudposse/atmos/pkg/ui"
)

// toolRowInfo holds basic information about a tool for building a row.
type toolRowInfo struct {
	owner     string
	repo      string
	alias     string
	version   string
	isDefault bool
}

// handleToolVersionsLoadError handles errors from loading .tool-versions file.
func handleToolVersionsLoadError(err error, toolVersionsFile string) error {
	// Handle missing file gracefully with a helpful message.
	if os.IsNotExist(err) {
		message := "# No Configuration Found\n\n" +
			fmt.Sprintf("No `.tool-versions` file found at: `%s`\n\n", toolVersionsFile) +
			"## To get started:\n\n" +
			"Add a tool to automatically create your configuration:\n\n" +
			"```shell\n" +
			"atmos toolchain add terraform@1.6.0\n" +
			"```\n\n" +
			"Then list your tools:\n\n" +
			"```shell\n" +
			"atmos toolchain list\n" +
			"```\n"
		ui.MarkdownMessage(message)
		return nil
	}
	return fmt.Errorf("failed to load .tool-versions: %w", err)
}

// buildToolRows binds each pin independently: one mise shorthand may move between upstream tools.
func buildToolRows(versions *ToolVersions, inst *Installer) []toolRow {
	var rows []toolRow
	for name, pins := range versions.Tools {
		for index, pin := range pins {
			scoped, owner, repo, err := inst.BindToolSpec(name, pin)
			if err != nil {
				ui.Warningf("Could not resolve tool '%s@%s': %v", name, pin, err)
				continue
			}
			alias := findAliasForTool(owner, repo)
			rows = append(rows, buildToolRow(scoped, toolRowInfo{owner: owner, repo: repo, alias: alias, version: pin, isDefault: index == 0}))
		}
	}
	return rows
}

// findAliasForTool finds a configured alias that maps to the given owner/repo.
// Returns the shortest matching alias (prefers "tofu" over "opentofu").
func findAliasForTool(owner, repo string) string {
	atmosConfig := GetAtmosConfig()
	if atmosConfig == nil || len(atmosConfig.Toolchain.Aliases) == 0 {
		return ""
	}

	target := owner + "/" + repo
	var shortestAlias string
	for alias, fullName := range atmosConfig.Toolchain.Aliases {
		if fullName == target {
			if shortestAlias == "" || len(alias) < len(shortestAlias) {
				shortestAlias = alias
			}
		}
	}
	return shortestAlias
}

// buildToolRow creates a single toolRow for a specific tool version.
func buildToolRow(installer *Installer, info toolRowInfo) toolRow {
	// Binary name defaults to repo name.
	binaryName := path.Base(info.repo)

	// Check installation status.
	binaryPath, err := installer.FindBinaryPath(info.owner, info.repo, info.version)
	isInstalled := err == nil

	// Debug: log the binary path.
	if isInstalled {
		log.Debug("Found binary path", "path", binaryPath, "owner", info.owner, "repo", info.repo, versionLogKey, info.version)
	}

	// Get installation metadata.
	status, installDate, size := getInstallationMetadata(binaryPath, isInstalled)

	return toolRow{
		alias:       info.alias,
		registry:    fmt.Sprintf("%s/%s", info.owner, info.repo),
		binary:      binaryName,
		version:     info.version,
		status:      status,
		installDate: installDate,
		size:        size,
		isDefault:   info.isDefault,
		isInstalled: isInstalled,
	}
}

// getInstallationMetadata retrieves status, install date, and size for a binary.
// Status uses consistent 2-char width: "  " for not installed, " ●" for installed.
func getInstallationMetadata(binaryPath string, isInstalled bool) (status, installDate, size string) {
	status = "  " // Two spaces for not installed - maintains column width.
	installDate = notAvailablePlaceholder
	size = notAvailablePlaceholder

	if !isInstalled {
		return status, installDate, size
	}

	status = " " + installedIndicatorChar // Space + dot for consistent 2-char visual width.
	fileInfo, err := os.Stat(binaryPath)
	if err != nil {
		// Debug: log the error.
		log.Debug("Failed to get file info", "path", binaryPath, "error", err)
		return status, installDate, size
	}

	size = formatFileSize(fileInfo.Size())
	installDate = fileInfo.ModTime().Format("2006-01-02 15:04")

	// Debug: log the file size.
	log.Debug("File size calculated", "path", binaryPath, sizeLogKey, size, "raw_size", fileInfo.Size())

	return status, installDate, size
}

// sortToolRows sorts rows by registry, then by semantic version (newest first).
func sortToolRows(rows []toolRow) {
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].registry != rows[j].registry {
			return rows[i].registry < rows[j].registry
		}
		// If same registry, sort by semantic version (newest first).
		vi, errI := semver.NewVersion(rows[i].version)
		vj, errJ := semver.NewVersion(rows[j].version)
		if errI != nil || errJ != nil {
			// Fallback to lexicographic comparison if versions aren't valid semver.
			return rows[i].version > rows[j].version
		}
		return vi.GreaterThan(vj)
	})
}
