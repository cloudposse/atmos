package toolchain

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/table"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/lipgloss"
	lipglosstable "github.com/charmbracelet/lipgloss/table"
	"github.com/mattn/go-isatty"
	"golang.org/x/term"
	"gopkg.in/yaml.v3"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/internal/tui/templates"
	"github.com/cloudposse/atmos/pkg/data"
	"github.com/cloudposse/atmos/pkg/github"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/toolchain/registry"
	"github.com/cloudposse/atmos/pkg/ui"
	"github.com/cloudposse/atmos/pkg/ui/theme"
)

const (
	defaultVersionLimit   = 10
	dateFormatYYYYMMDDLen = 10  // Length of "YYYY-MM-DD".
	fallbackTerminalWidth = 120 // Default terminal width when detection fails.
	emptyValuePlaceholder = " " // Placeholder for empty values in output.
	indicatorColumnWidth  = 3   // 1-char indicator plus horizontal padding.
)

// InfoExec handles the core logic for retrieving and formatting tool information.
func InfoExec(toolName, outputFormat string) error {
	defer perf.Track(nil, "toolchain.InfoExec")()

	name, pin, parseErr := ParseToolVersionArg(toolName)
	if parseErr != nil {
		return parseErr
	}
	if s, err := inspectSystem(name, pin); err != nil || s != nil {
		if err != nil {
			return err
		}
		if err := s.LoadNativeMetadata(GetAtmosConfig()); err != nil {
			return err
		}
		return s.display(outputFormat)
	}
	ctx := context.Background()
	base := NewInstaller()
	key, configured, err := inspectionManifestEntry(base, name, pin, GetToolVersionsFilePath())
	if err != nil {
		return err
	}
	if pin == "" {
		pin = configured
	}
	installer, owner, repo, err := base.BindToolSpec(name, pin)
	if err != nil {
		return fmt.Errorf("failed to resolve tool '%s': %w", toolName, err)
	}

	// Get version information.
	versionInfo, err := resolveToolVersions(key, owner, repo, installer)
	if err != nil {
		// Error loading tool-versions file - continue with empty version info.
		versionInfo = toolVersionInfo{}
	}

	// Resolve latest version if needed.
	if pin == "" {
		pin = versionInfo.ResolvedVersion
	}
	version := pin
	if _, backend := installer.BoundSource(); backend == "" {
		version = resolveLatestVersion(version, owner, repo)
	} else if version == "" || version == "latest" {
		installer, owner, repo, err = base.BindToolSpec(name, "latest")
		if err != nil {
			return err
		}
		installer, owner, repo, version, err = installer.LatestTool(owner, repo)
		if err != nil {
			return fmt.Errorf("resolve latest version for %s: %w", name, err)
		}
	}

	// Find the tool configuration.
	tool, err := installer.FindTool(owner, repo, version)
	if err != nil {
		return fmt.Errorf("failed to find tool %s: %w", toolName, err)
	}

	// Get registry name from tool (already set by FindTool) and available versions.
	registryName := tool.Registry
	if registryName == "" {
		registryName = getRegistryName(ctx)
	}
	if outputFormat == "json" {
		binary, err := installer.FindBinaryPath(owner, repo, version)
		if err != nil && !errors.Is(err, ErrToolNotFound) && !os.IsNotExist(err) {
			return err
		}
		result := map[string]any{
			"name": name, "owner": owner, "repo": repo,
			"type": tool.Type, "registry": registryName,
			"backend": tool.Backend, "selected_version": version,
			"installed_versions":  versionInfo.InstalledVersions,
			"configured_versions": versionInfo.ConfiguredVersions, "binary": binary,
		}
		if config := GetAtmosConfig(); config != nil && config.Toolchain.Aliases[name] != "" {
			result["alias"] = config.Toolchain.Aliases[name]
		}
		return data.WriteJSON(result)
	}
	availableVersions := inspectionAvailableVersions(installer, key, owner, repo, version)

	// Build context for display.
	toolCtx := &toolContext{
		Name:               toolName,
		Owner:              owner,
		Repo:               repo,
		Tool:               tool,
		Version:            version,
		Installer:          installer,
		Registry:           registryName,
		InstalledVersions:  versionInfo.InstalledVersions,
		ConfiguredVersions: versionInfo.ConfiguredVersions,
		AvailableVersions:  availableVersions,
		DefaultVersion:     versionInfo.DefaultVersion,
	}

	// Display output based on format.
	return displayFormattedOutput(outputFormat, tool, version, installer, toolCtx)
}

func inspectionAvailableVersions(inst *Installer, name, owner, repo, pin string) []versionItem {
	_, backend := inst.BoundSource()
	if backend == "" {
		return getAvailableVersions(owner, repo, defaultVersionLimit)
	}
	versions, err := selectedVersions(inst, &versionOptions{Owner: owner, Repo: repo, ToolName: name, Limit: defaultVersionLimit}, pin)
	if err != nil {
		return nil
	}
	var rows []versionItem
	for i := len(versions) - 1; i >= 0; i-- {
		rows = append(rows, versionItem{version: versions[i], title: versions[i]})
	}
	return rows
}

type toolContext struct {
	Name               string
	Owner              string
	Repo               string
	Version            string
	Tool               *registry.Tool
	Installer          *Installer
	Registry           string
	InstalledVersions  []string
	ConfiguredVersions []string
	AvailableVersions  []versionItem // Changed to versionItem for rich metadata
	DefaultVersion     string
}

// displayToolInfo displays tool information using structured table UI.
func displayToolInfo(ctx *toolContext) {
	defer perf.Track(nil, "toolchain.displayToolInfo")()

	// Get terminal width.
	width, _, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil || width == 0 {
		width = fallbackTerminalWidth
	}

	// Display tool header.
	displayToolHeader(ctx)

	// Display installed versions table.
	if len(ctx.InstalledVersions) > 0 {
		ui.Writeln("")
		ui.Writeln("Installed Versions:")
		displayVersionsTable(ctx.InstalledVersions, ctx.DefaultVersion, width, true)
	} else {
		ui.Writeln("")
		ui.Writeln("No versions installed")
	}

	// Display available versions with rich metadata.
	if len(ctx.AvailableVersions) > 0 {
		ui.Writeln("")
		ui.Writeln("Available Versions (latest 10):")
		displayVersionsWithMetadata(ctx.AvailableVersions, ctx.InstalledVersions, ctx.ConfiguredVersions, width)
	}

	// Display helpful hints.
	ui.Writeln("")
	name, _, _ := strings.Cut(ctx.Name, "@")
	version := ctx.Version
	if version == "" {
		version = "<version>"
	}
	ui.Hintf("Use `atmos toolchain install %s@%s` to install", name, version)
}

// displayToolHeader displays tool metadata in a clean format.
func displayToolHeader(ctx *toolContext) {
	// Tool name and registry.
	toolInfo := fmt.Sprintf("%s/%s", ctx.Owner, ctx.Repo)
	if ctx.Registry != "" {
		toolInfo += fmt.Sprintf(" (registry: %s)", ctx.Registry)
	}
	ui.Writeln(toolInfo)
	if ctx.Tool.Backend != "" {
		ui.Writef("Backend %s\n", ctx.Tool.Backend)
	}

	// Tool type.
	ui.Writef("Type: %s", ctx.Tool.Type)
	ui.Writeln("")

	// Repository link. Toolchain-scoped: tool sources live on public github.com by default
	// even for GHES users (see ToolchainEndpoints).
	if ctx.Tool.RepoOwner != "" && ctx.Tool.RepoName != "" {
		ui.Writef("Repository: %s/%s/%s", github.ToolchainEndpoints().ServerURL, ctx.Tool.RepoOwner, ctx.Tool.RepoName)
		ui.Writeln("")
	}
}

// versionRow represents a row in the versions table.
type versionRow struct {
	status      string
	version     string
	isDefault   bool
	isInstalled bool
}

// displayVersionsTable displays a table of versions using Charm Bracelet table UI.
func displayVersionsTable(versions []string, defaultVersion string, terminalWidth int, showInstalled bool) {
	defer perf.Track(nil, "toolchain.displayVersionsTable")()

	// Build row data and calculate column widths.
	rows, statusWidth, versionWidth := buildVersionRows(versions, defaultVersion, showInstalled)

	// Adjust column widths to fit terminal.
	statusWidth, versionWidth = adjustColumnWidths(statusWidth, versionWidth, terminalWidth)

	// Create table columns.
	columns := createVersionTableColumns(statusWidth, versionWidth)

	// Convert rows to table format.
	tableRows := convertVersionRowsToTableFormat(rows)

	// Create and configure table.
	t := table.New(
		table.WithColumns(columns),
		table.WithRows(tableRows),
		table.WithFocused(false),
		table.WithHeight(len(tableRows)+1), // +1 for header row.
	)

	// Apply theme styles.
	applyTableStyles(&t)

	// Render and print.
	ui.Writeln(t.View())
}

// displayVersionsWithMetadata displays versions with full GitHub release metadata in table format.
// Matches the look and feel of `atmos version list` exactly.
func displayVersionsWithMetadata(versions []versionItem, installedVersions []string, configuredVersions []string, _ int) {
	defer perf.Track(nil, "toolchain.displayVersionsWithMetadata")()

	if len(versions) == 0 {
		return
	}

	// Styling to match atmos version list exactly.
	installedStyle := lipgloss.NewStyle().Foreground(lipgloss.Color(theme.GetCurrentColorScheme().Success))    // Green for installed.
	configuredStyle := lipgloss.NewStyle().Foreground(lipgloss.Color(theme.GetCurrentColorScheme().TextMuted)) // Gray for configured.
	emptyIndicator := emptyValuePlaceholder
	const tableBorderPadding = 8 // Account for column padding.

	// Build table rows.
	var rows [][]string
	for _, v := range versions {
		// Determine status indicator.
		indicator := emptyIndicator
		if isVersionInstalled(v.version, installedVersions) {
			indicator = installedStyle.Render("●") // Green dot for installed.
		} else if isVersionConfigured(v.version, configuredVersions) {
			indicator = configuredStyle.Render("●") // Gray dot for configured.
		}

		// Extract date from release notes if available.
		date := extractPublishedDate(v.releaseNotes)

		// Extract meaningful title from release body.
		title := extractMeaningfulTitle(v.releaseNotes, v.title, v.version)

		// Render markdown inline in title (preserve ANSI codes).
		title = renderMarkdownInline(title)

		rows = append(rows, []string{indicator, v.version, date, title})
	}

	// Keep the table within the terminal width.
	tableWidth := templates.GetTerminalWidth() - tableBorderPadding
	t, err := createVersionsTable(rows, tableWidth)
	if err != nil {
		ui.Writeln(err.Error())
		return
	}

	// Render and print to stderr (UI output).
	ui.Writeln(t.String())
}

// createVersionsTable creates a styled table for version listing (matching atmos version list).
func createVersionsTable(rows [][]string, tableWidth int) (*lipglosstable.Table, error) {
	defer perf.Track(nil, "toolchain.createVersionsTable")()

	// Styling to match atmos version list exactly.
	headerStyle := lipgloss.NewStyle().Bold(true)
	dateStyle := lipgloss.NewStyle().Foreground(lipgloss.Color(theme.GetCurrentColorScheme().TextMuted)) // Gray for date.
	// Create table with lipgloss/table - only border under header.
	t := lipglosstable.New().
		Headers("", "VERSION", "DATE", "TITLE").
		Rows(rows...).
		BorderHeader(true).                                                                                   // Show border under header.
		BorderTop(false).                                                                                     // No top border.
		BorderBottom(false).                                                                                  // No bottom border.
		BorderLeft(false).                                                                                    // No left border.
		BorderRight(false).                                                                                   // No right border.
		BorderRow(false).                                                                                     // No row separators.
		BorderColumn(false).                                                                                  // No column separators.
		BorderStyle(lipgloss.NewStyle().Foreground(lipgloss.Color(theme.GetCurrentColorScheme().TextMuted))). // Gray border.
		StyleFunc(func(row, col int) lipgloss.Style {
			switch {
			case col == 0:
				// The indicator column only ever holds a single glyph (a colored
				// dot) or a blank placeholder, in every row including the header.
				// Without a pinned width, lipgloss/table's auto-expand distributes
				// spare width round-robin across every under-sized column,
				// inflating this one well past what its content needs and
				// throwing off the VERSION/DATE/TITLE alignment relative to the
				// golden fixtures.
				return lipgloss.NewStyle().Padding(0, 1).Width(indicatorColumnWidth)
			case row == lipglosstable.HeaderRow:
				return headerStyle.Padding(0, 1)
			case col == 2: // Date column.
				return dateStyle.Padding(0, 1)
			default:
				return lipgloss.NewStyle().Padding(0, 1)
			}
		}).
		Width(tableWidth)

	return t, nil
}

// renderMarkdownInline renders inline markdown with proper ANSI colors preserved.
// This matches the implementation from cmd/version/formatters.go.
func renderMarkdownInline(text string) string {
	// Use the active theme and configured profile, including piped recordings.
	style, err := theme.GetCurrentGlamourStyle()
	if err != nil {
		return strings.ReplaceAll(text, "`", "")
	}
	renderer, err := glamour.NewTermRenderer(
		glamour.WithStylesFromJSONBytes(style),
		glamour.WithColorProfile(ui.GetColorProfile()),
		glamour.WithWordWrap(0),
	)
	if err != nil {
		// Fallback: just remove backticks if rendering fails.
		return strings.ReplaceAll(text, "`", "")
	}

	defer renderer.Close()

	rendered, err := renderer.Render(text)
	if err != nil {
		// Fallback: just remove backticks if rendering fails.
		return strings.ReplaceAll(text, "`", "")
	}

	// Remove newlines but preserve ANSI color codes.
	rendered = strings.TrimSpace(rendered)
	rendered = strings.ReplaceAll(rendered, "\n", " ")

	return rendered
}

// isVersionConfigured checks if a version is in the configured list (but not necessarily installed).
func isVersionConfigured(version string, configuredVersions []string) bool {
	// Normalize version for comparison (strip "v" prefix if present).
	normalizedVersion := strings.TrimPrefix(version, versionPrefix)
	for _, cv := range configuredVersions {
		normalizedCV := strings.TrimPrefix(cv, versionPrefix)
		if normalizedCV == normalizedVersion {
			return true
		}
	}
	return false
}

// extractPublishedDate extracts the published date from formatted release notes.
func extractPublishedDate(releaseNotes string) string {
	// Release notes are formatted as "# Title\n\n**Published:** DATE\n\n..."
	lines := strings.Split(releaseNotes, "\n")
	for _, line := range lines {
		if strings.HasPrefix(line, "**Published:**") {
			// Extract date (format: "**Published:** 2024-01-15T12:00:00Z").
			parts := strings.SplitN(line, "**Published:**", 2)
			if len(parts) == 2 {
				dateStr := strings.TrimSpace(parts[1])
				// Parse and format as YYYY-MM-DD.
				if len(dateStr) >= dateFormatYYYYMMDDLen {
					return dateStr[:dateFormatYYYYMMDDLen]
				}
			}
		}
	}
	return ""
}

// extractMeaningfulTitle extracts a meaningful title from release notes.
// This matches the logic from cmd/version/formatters.go for consistency.
func extractMeaningfulTitle(releaseNotes, fallbackTitle, version string) string {
	// The releaseNotes are formatted as:
	// # Title
	// **Published:** DATE
	// <actual body content>
	//
	// We need to extract the body content and look for meaningful headings.

	// Split by "**Published:**" to get to the body content.
	parts := strings.SplitN(releaseNotes, "**Published:**", 2)
	var body string
	if len(parts) == 2 {
		// Skip the date line and get the rest.
		bodyParts := strings.SplitN(parts[1], "\n\n", 2)
		if len(bodyParts) == 2 {
			body = bodyParts[1]
		}
	}

	// If we have body content, try to extract a meaningful title.
	if body != "" {
		if title := extractFirstHeading(body); title != "" {
			return title
		}
	}

	// If fallback title is different from version, use it.
	if fallbackTitle != "" && fallbackTitle != version && fallbackTitle != versionPrefix+version {
		return fallbackTitle
	}

	// Last resort: return the version.
	return version
}

// extractFirstHeading extracts the first meaningful heading from markdown text.
// It looks for <summary> tags first, then H1/H2 headings.
// This matches the logic from cmd/version/formatters.go for consistency.
func extractFirstHeading(markdown string) string {
	// Try to extract from <summary> tag first (common in GitHub releases).
	summaryRe := regexp.MustCompile(`<summary>(.+?)</summary>`)
	if matches := summaryRe.FindStringSubmatch(markdown); len(matches) > 1 {
		// Clean up the summary text (remove markdown, whitespace, etc.).
		summary := strings.TrimSpace(matches[1])
		// Remove any trailing author/PR references like "@user (#123)".
		summary = regexp.MustCompile(`\s+@\S+\s+\(#\d+\)$`).ReplaceAllString(summary, "")
		if summary != "" {
			return summary
		}
	}

	// Fall back to first H1 or H2 heading.
	headingRe := regexp.MustCompile(`(?m)^#{1,2}\s+(.+)$`)
	if matches := headingRe.FindStringSubmatch(markdown); len(matches) > 1 {
		return strings.TrimSpace(matches[1])
	}

	return ""
}

// isVersionInstalled checks if a version is in the installed list.
func isVersionInstalled(version string, installedVersions []string) bool {
	// Normalize version for comparison (strip "v" prefix if present).
	normalizedVersion := strings.TrimPrefix(version, versionPrefix)
	for _, iv := range installedVersions {
		normalizedIV := strings.TrimPrefix(iv, versionPrefix)
		if normalizedIV == normalizedVersion {
			return true
		}
	}
	return false
}

// versionFetchModel is the bubbletea model for fetching versions with a spinner.
type versionFetchModel struct {
	spinner  spinner.Model
	versions []versionItem
	err      error
	done     bool
	owner    string
	repo     string
}

func (m *versionFetchModel) Init() tea.Cmd {
	defer perf.Track(nil, "toolchain.versionFetchModel.Init")()

	return tea.Batch(
		m.spinner.Tick,
		fetchVersionsCmd(m.owner, m.repo),
	)
}

func (m *versionFetchModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	defer perf.Track(nil, "toolchain.versionFetchModel.Update")()

	switch msg := msg.(type) {
	case tea.KeyMsg:
		return m, tea.Quit
	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd
	case []versionItem:
		m.versions = msg
		m.done = true
		return m, tea.Quit
	case error:
		m.err = msg
		m.done = true
		return m, tea.Quit
	default:
		return m, nil
	}
}

func (m *versionFetchModel) View() string {
	defer perf.Track(nil, "toolchain.versionFetchModel.View")()

	if m.done {
		return ""
	}
	return m.spinner.View() + " Fetching versions from GitHub..."
}

// fetchVersionsCmd returns a command that fetches versions from GitHub.
func fetchVersionsCmd(owner, repo string) tea.Cmd {
	return func() tea.Msg {
		versions, err := fetchGitHubVersions(owner, repo)
		if err != nil {
			return err
		}
		return versions
	}
}

// fetchGitHubVersionsWithSpinner fetches versions with a spinner if TTY is available.
func fetchGitHubVersionsWithSpinner(owner, repo string) ([]versionItem, error) {
	defer perf.Track(nil, "toolchain.fetchGitHubVersionsWithSpinner")()

	// Check if we have a TTY for the spinner.
	//nolint:nestif // Spinner logic requires nested conditions for TTY check.
	if isatty.IsTerminal(os.Stderr.Fd()) || isatty.IsCygwinTerminal(os.Stderr.Fd()) {
		// Create spinner model.
		s := ui.NewSpinner()

		// Fetch versions with spinner.
		m := &versionFetchModel{spinner: s, owner: owner, repo: repo}
		p := tea.NewProgram(m, tea.WithOutput(os.Stderr))

		// Run the spinner.
		finalModel, err := p.Run()
		if err != nil {
			return nil, fmt.Errorf("spinner execution failed: %w", err)
		}

		// Check for nil model.
		if finalModel == nil {
			return nil, fmt.Errorf("%w: spinner completed but returned nil model during version fetch", errUtils.ErrSpinnerReturnedNilModel)
		}

		// Get the final model with type assertion safety.
		final, ok := finalModel.(*versionFetchModel)
		if !ok {
			return nil, fmt.Errorf("%w: got %T", errUtils.ErrSpinnerUnexpectedModelType, finalModel)
		}

		if final.err != nil {
			return nil, fmt.Errorf("failed to fetch versions: %w", final.err)
		}

		return final.versions, nil
	}

	// No TTY - fetch without spinner.
	return fetchGitHubVersions(owner, repo)
}

// getEvaluatedToolYAML returns the tool configuration as YAML with all templates evaluated.
func getEvaluatedToolYAML(tool *registry.Tool, version string, installer *Installer) (string, error) {
	// Build the asset URL to evaluate templates (if Asset is set).
	assetURL := ""
	var err error
	if tool.Asset != "" {
		assetURL, err = installer.BuildAssetURL(tool, version)
		if err != nil {
			return "", fmt.Errorf("failed to build asset URL: %w", err)
		}
	}

	// Create a copy of the tool with evaluated templates.
	evaluatedTool := struct {
		Type         string              `yaml:"type"`
		RepoOwner    string              `yaml:"repo_owner"`
		RepoName     string              `yaml:"repo_name"`
		Asset        string              `yaml:"asset"`
		URL          string              `yaml:"url,omitempty"`
		Format       string              `yaml:"format,omitempty"`
		BinaryName   string              `yaml:"binary_name,omitempty"`
		Files        []registry.File     `yaml:"files,omitempty"`
		Overrides    []registry.Override `yaml:"overrides,omitempty"`
		Version      string              `yaml:"version"`
		ProcessedURL string              `yaml:"processed_url,omitempty"`
	}{
		Type:         tool.Type,
		RepoOwner:    tool.RepoOwner,
		RepoName:     tool.RepoName,
		Asset:        assetURL, // Use evaluated URL instead of template
		URL:          tool.URL,
		Format:       tool.Format,
		BinaryName:   tool.BinaryName,
		Files:        tool.Files,
		Overrides:    tool.Overrides,
		Version:      version,
		ProcessedURL: assetURL,
	}

	// Marshal to YAML.
	data, err := yaml.Marshal(evaluatedTool)
	if err != nil {
		return "", fmt.Errorf("failed to marshal tool to YAML: %w", err)
	}

	return string(data), nil
}
