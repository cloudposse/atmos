package registry

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/charmbracelet/bubbles/table"
	"github.com/charmbracelet/lipgloss"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"golang.org/x/term"

	"github.com/cloudposse/atmos/cmd/internal"
	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/data"
	"github.com/cloudposse/atmos/pkg/flags"
	"github.com/cloudposse/atmos/pkg/flags/compat"
	"github.com/cloudposse/atmos/pkg/flags/global"
	"github.com/cloudposse/atmos/pkg/pager"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/toolchain"
	toolchainregistry "github.com/cloudposse/atmos/pkg/toolchain/registry"
	"github.com/cloudposse/atmos/pkg/ui"
	"github.com/cloudposse/atmos/pkg/ui/theme"
)

const (
	defaultListLimit     = 50
	minColumnWidthOwner  = 8   // Minimum width for OWNER column.
	minColumnWidthRepo   = 8   // Minimum width for REPO column.
	minColumnWidthType   = 8   // Minimum width for TYPE column.
	defaultTerminalWidth = 120 // Fallback if terminal width cannot be detected.
	columnPaddingPerSide = 2   // Padding on each side of column content.
	totalColumnPadding   = columnPaddingPerSide * 2
	statusIndicator      = "●" // Dot character for installation status.
)

// toolRow represents a single row in the tools table.
type toolRow struct {
	status      string
	owner       string
	repo        string
	toolType    string
	isInstalled bool
	isInConfig  bool
}

var listParser *flags.StandardParser

// ListOptions contains parsed flags for the registry list command, including embedded global flags such as pager settings and display options (limit, offset, format, sort).
type ListOptions struct {
	global.Flags // Embed global flags (includes Pager).
	Limit        int
	Offset       int
	Format       string
	Sort         string
}

// listCmd represents the 'toolchain registry list' command.
var listCmd = &cobra.Command{
	Use:   "list [registry-name]",
	Short: "List registries or tools in a registry",
	Long: `List configured registries, or list all tools from a specific registry.

If no registry name is provided, displays all configured registries.
If a registry name is provided, displays all tools in that registry.`,
	Args: cobra.MaximumNArgs(1),
	RunE: executeListCommand,
}

func init() {
	// Create parser with list-specific flags.
	listParser = flags.NewStandardParser(
		flags.WithIntFlag("limit", "", defaultListLimit, "Maximum number of results to show"),
		flags.WithIntFlag("offset", "", 0, "Skip first N results (pagination)"),
		flags.WithStringFlag("format", "", "table", "Output format (table, json, yaml)"),
		flags.WithStringFlag("sort", "", "name", "Sort order (name, date, popularity)"),
		flags.WithEnvVars("limit", "ATMOS_TOOLCHAIN_LIMIT"),
		flags.WithEnvVars("offset", "ATMOS_TOOLCHAIN_OFFSET"),
		flags.WithEnvVars("format", "ATMOS_TOOLCHAIN_FORMAT"),
		flags.WithEnvVars("sort", "ATMOS_TOOLCHAIN_SORT"),
	)

	// Register flags.
	listParser.RegisterFlags(listCmd)

	// Bind flags to Viper.
	if err := listParser.BindToViper(viper.GetViper()); err != nil {
		panic(err)
	}
	internal.RegisterCommandMetadata(
		listCmd,
		internal.WithDocumentationURL("https://atmos.tools/cli/commands/toolchain/registry/registry-list"),
	)
}

func executeListCommand(cmd *cobra.Command, args []string) error {
	defer perf.Track(nil, "registry.executeListCommand")()

	// Bind flags to Viper for precedence handling.
	v := viper.GetViper()
	if err := listParser.BindFlagsToViper(cmd, v); err != nil {
		return err
	}

	ctx := context.Background()

	// Parse options.
	opts, err := parseListOptions(cmd, v, args)
	if err != nil {
		return err
	}

	if len(args) == 0 {
		return listConfiguredRegistries(ctx, opts)
	}

	// List tools from specific registry.
	registryName := args[0]
	return listRegistryTools(ctx, registryName, opts)
}

func parseListOptions(cmd *cobra.Command, v *viper.Viper, _ []string) (*ListOptions, error) {
	defer perf.Track(nil, "registry.parseListOptions")()

	format := strings.ToLower(v.GetString("format"))

	// Validate format flag.
	switch format {
	case "table", "json", "yaml":
		// Valid formats.
	default:
		return nil, fmt.Errorf("%w: format must be one of: table, json, yaml (got: %s)",
			errUtils.ErrInvalidFlag, format)
	}

	return &ListOptions{
		Flags:  flags.ParseGlobalFlags(cmd, v),
		Limit:  v.GetInt("limit"),
		Offset: v.GetInt("offset"),
		Format: format,
		Sort:   v.GetString("sort"),
	}, nil
}

func listConfiguredRegistries(_ context.Context, opts *ListOptions) error {
	defer perf.Track(nil, "registry.listConfiguredRegistries")()
	registries := toolchainregistry.ConfiguredRegistries(toolchain.GetAtmosConfig())
	switch opts.Format {
	case "json":
		return data.WriteJSON(registries)
	case "yaml":
		return data.WriteYAML(registries)
	}
	var message strings.Builder
	message.WriteString("**Available registries:**\n\n")
	for _, reg := range registries {
		fmt.Fprintf(&message, "  - %s (%s, priority: %d)", reg.Name, reg.Type, reg.Priority)
		if reg.Source != "" {
			fmt.Fprintf(&message, " %s", reg.Source)
		}
		message.WriteString("\n")
	}
	ui.MarkdownMessage(message.String())
	return nil
}

// displayTableParams holds parameters for displaying the tools table.
type displayTableParams struct {
	ctx          context.Context
	reg          toolchainregistry.ToolRegistry
	tools        []*toolchainregistry.Tool
	registryName string
	opts         *ListOptions
	pagerEnabled bool
}

// displayToolsTable displays tools in table format with paging support.
func displayToolsTable(params *displayTableParams) error {
	ctx := params.ctx
	reg := params.reg
	tools := params.tools
	registryName := params.registryName
	opts := params.opts
	pagerEnabled := params.pagerEnabled
	// Get metadata for total count.
	meta, err := reg.GetMetadata(ctx)
	if err != nil {
		return fmt.Errorf("failed to get registry metadata: %w", err)
	}

	// Calculate range being displayed.
	start := opts.Offset + 1
	end := opts.Offset + len(tools)
	total := meta.ToolCount

	// Show info toast before pager content.
	if end == total {
		// Showing all tools.
		ui.Infof("Showing **%d tools** from registry `%s` (%s)", total, registryName, meta.Type)
	} else {
		// Showing a subset.
		ui.Infof("Showing **%d-%d** of **%d tools** from registry `%s` (%s)", start, end, total, registryName, meta.Type)
	}
	ui.Writef("Source: %s\n\n", meta.Source)

	// Get table content.
	var tableContent string
	if meta.Type == "mise" {
		tableContent = buildSearchTable(tools)
	} else {
		tableContent = buildToolsTable(tools)
	}

	// Use pager if enabled, otherwise print directly.
	pageCreator := pager.NewWithAtmosConfig(pagerEnabled)
	title := fmt.Sprintf("Registry '%s' Tools", registryName)
	if err := pageCreator.Run(title, tableContent); err != nil {
		return fmt.Errorf("failed to display output: %w", err)
	}

	// Show helpful hints after pager closes (so they're visible).
	ui.Writeln("")
	ui.Hintf("Use `atmos toolchain info <tool>` for details")
	ui.Hintf("Use `atmos toolchain install <tool>@<version>` to install")

	return nil
}

// listRegistryTools retrieves registry tools and renders them with the requested filtering and pager options.
func listRegistryTools(ctx context.Context, registryName string, opts *ListOptions) error {
	defer perf.Track(nil, "registry.listRegistryTools")()

	// Use pager with proper PagerSelector.
	pagerEnabled := opts.Pager.IsEnabled()

	reg, err := toolchainregistry.LoadNamedFromConfig(toolchain.GetAtmosConfig(), registryName)
	if err != nil {
		return err
	}

	// Get tools from registry.
	tools, err := reg.ListAll(
		ctx,
		toolchainregistry.WithListLimit(opts.Limit),
		toolchainregistry.WithListOffset(opts.Offset),
		toolchainregistry.WithSort(opts.Sort),
	)
	if err != nil {
		return fmt.Errorf("failed to list tools: %w", err)
	}

	if len(tools) == 0 {
		ui.Infof("No tools found in registry '%s'", registryName)
		return nil
	}

	// Output based on format.
	switch opts.Format {
	case "json":
		return data.WriteJSON(tools)
	case "yaml":
		return data.WriteYAML(tools)
	case "table":
		return displayToolsTable(&displayTableParams{
			ctx:          ctx,
			reg:          reg,
			tools:        tools,
			registryName: registryName,
			opts:         opts,
			pagerEnabled: pagerEnabled,
		})
	default:
		// Should never reach here due to validation in parseListOptions.
		return fmt.Errorf("%w: unsupported format: %s", errUtils.ErrInvalidFlag, opts.Format)
	}
}

func buildToolsTable(tools []*toolchainregistry.Tool) string {
	defer perf.Track(nil, "registry.buildToolsTable")()

	width := getTerminalWidthOrDefault()
	toolVersions, installer := loadToolVersionsAndInstaller()
	rows, widths := buildToolRows(tools, toolVersions, installer)
	widths = applyColumnPaddingAndTruncation(widths, width)

	return renderToolsTable(rows, widths)
}

// getTerminalWidthOrDefault returns the terminal width or a default value.
func getTerminalWidthOrDefault() int {
	width, _, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil || width == 0 {
		return defaultTerminalWidth
	}
	return width
}

// loadToolVersionsAndInstaller loads tool versions and creates an installer.
func loadToolVersionsAndInstaller() (*toolchain.ToolVersions, *toolchain.Installer) {
	installer := toolchain.NewInstaller()
	toolVersionsFile := toolchain.GetToolVersionsFilePath()
	toolVersions, err := toolchain.LoadToolVersions(toolVersionsFile)
	if err != nil && !os.IsNotExist(err) {
		ui.Warningf("Could not load .tool-versions: %v", err)
	}
	return toolVersions, installer
}

// columnWidths holds the calculated widths for each table column.
type columnWidths struct {
	status int
	owner  int
	repo   int
	tType  int
}

// buildToolRows processes tools and returns rows with column widths.
func buildToolRows(tools []*toolchainregistry.Tool, toolVersions *toolchain.ToolVersions, installer *toolchain.Installer) ([]toolRow, columnWidths) {
	widths := columnWidths{
		status: 1, // For single dot character.
		owner:  len("OWNER"),
		repo:   len("REPO"),
		tType:  len("TYPE"),
	}

	rows := make([]toolRow, 0, len(tools))
	for _, tool := range tools {
		row := buildSingleToolRow(tool, toolVersions, installer)
		widths = updateColumnWidths(widths, tool)
		rows = append(rows, row)
	}
	return rows, widths
}

// buildSingleToolRow creates a toolRow for a single tool.
func buildSingleToolRow(tool *toolchainregistry.Tool, toolVersions *toolchain.ToolVersions, installer *toolchain.Installer) toolRow {
	row := toolRow{
		owner:    tool.RepoOwner,
		repo:     tool.RepoName,
		toolType: catalogType(tool),
	}

	if toolVersions != nil && toolVersions.Tools != nil {
		row.isInConfig, row.isInstalled = checkToolStatus(tool, toolVersions, installer)
	}

	row.status = getStatusIndicator(row.isInstalled, row.isInConfig)
	return row
}

// checkToolStatus checks if a tool is in config and installed.
func checkToolStatus(tool *toolchainregistry.Tool, toolVersions *toolchain.ToolVersions, installer *toolchain.Installer) (inConfig, installed bool) {
	fullName := tool.RepoOwner + "/" + tool.RepoName
	_, foundFull := toolVersions.Tools[fullName]
	_, foundRepo := toolVersions.Tools[tool.RepoName]
	inConfig = foundFull || foundRepo

	if !inConfig {
		return inConfig, false
	}

	version := getToolVersion(fullName, tool.RepoName, toolVersions, foundFull, foundRepo)
	if version == "" {
		return inConfig, false
	}

	_, err := installer.FindBinaryPath(tool.RepoOwner, tool.RepoName, version, tool.BinaryName)
	return inConfig, err == nil
}

// getToolVersion gets the version string for a tool from tool-versions.
func getToolVersion(fullName, repoName string, toolVersions *toolchain.ToolVersions, foundFull, foundRepo bool) string {
	if foundFull {
		if versions := toolVersions.Tools[fullName]; len(versions) > 0 {
			return versions[0]
		}
	} else if foundRepo {
		if versions := toolVersions.Tools[repoName]; len(versions) > 0 {
			return versions[0]
		}
	}
	return ""
}

// getStatusIndicator returns the status indicator character based on tool state.
func getStatusIndicator(isInstalled, isInConfig bool) string {
	switch {
	case isInstalled:
		return statusIndicator
	case isInConfig:
		return statusIndicator
	default:
		return " "
	}
}

// updateColumnWidths updates widths based on a tool's field lengths.
func updateColumnWidths(widths columnWidths, tool *toolchainregistry.Tool) columnWidths {
	if len(tool.RepoOwner) > widths.owner {
		widths.owner = len(tool.RepoOwner)
	}
	if len(tool.RepoName) > widths.repo {
		widths.repo = len(tool.RepoName)
	}
	if size := len(catalogType(tool)); size > widths.tType {
		widths.tType = size
	}
	return widths
}

// applyColumnPaddingAndTruncation adds padding and truncates if needed.
func applyColumnPaddingAndTruncation(widths columnWidths, termWidth int) columnWidths {
	const statusPadding = 2
	widths.owner += totalColumnPadding
	widths.repo += totalColumnPadding
	widths.tType += totalColumnPadding
	widths.status += statusPadding

	totalNeeded := widths.status + widths.owner + widths.repo + widths.tType
	if totalNeeded > termWidth {
		excess := totalNeeded - termWidth
		widths.owner -= min(excess*3/10, widths.owner-minColumnWidthOwner)
		widths.repo -= min(excess*5/10, widths.repo-minColumnWidthRepo)
		widths.tType -= min(excess*2/10, widths.tType-minColumnWidthType)
	}
	return widths
}

// renderToolsTable creates and renders the table with styling.
func renderToolsTable(rows []toolRow, widths columnWidths) string {
	columns := []table.Column{
		{Title: " ", Width: widths.status},
		{Title: "OWNER", Width: widths.owner},
		{Title: "REPO", Width: widths.repo},
		{Title: "TYPE", Width: widths.tType},
	}

	tableRows := make([]table.Row, 0, len(rows))
	for _, row := range rows {
		tableRows = append(tableRows, table.Row{row.status, row.owner, row.repo, row.toolType})
	}

	t := table.New(
		table.WithColumns(columns),
		table.WithRows(tableRows),
		table.WithFocused(false),
		table.WithHeight(len(tableRows)+1),
	)

	s := table.DefaultStyles()
	s.Header = s.Header.
		BorderStyle(lipgloss.NormalBorder()).
		BorderForeground(lipgloss.Color(theme.GetCurrentColorScheme().Border)).
		BorderBottom(true).
		Bold(true)
	s.Cell = s.Cell.PaddingLeft(1).PaddingRight(1)
	s.Selected = s.Cell
	t.SetStyles(s)

	return renderTableWithConditionalStyling(t.View(), rows)
}

// min returns the smaller of two integers.
func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// ListCommandProvider implements the CommandProvider interface for the 'toolchain registry list' command, wiring the list subcommand into the CLI framework with its associated flags and behaviors.
type ListCommandProvider struct{}

func (l *ListCommandProvider) GetCommand() *cobra.Command {
	return listCmd
}

func (l *ListCommandProvider) GetName() string {
	return "list"
}

func (l *ListCommandProvider) GetGroup() string {
	return "Toolchain Commands"
}

func (l *ListCommandProvider) GetFlagsBuilder() flags.Builder {
	return listParser
}

func (l *ListCommandProvider) GetPositionalArgsBuilder() *flags.PositionalArgsBuilder {
	return nil
}

func (l *ListCommandProvider) GetCompatibilityFlags() map[string]compat.CompatibilityFlag {
	return nil
}
