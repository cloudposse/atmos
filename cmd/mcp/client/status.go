package client

import (
	"context"
	_ "embed"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/cloudposse/atmos/cmd/internal"
	"github.com/cloudposse/atmos/cmd/mcp/mcpcmd"
	cfg "github.com/cloudposse/atmos/pkg/config"
	mcpclient "github.com/cloudposse/atmos/pkg/mcp/client"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/ui"
	"github.com/cloudposse/atmos/pkg/ui/theme"
)

//go:embed markdown/atmos_mcp_status.md
var statusLongMarkdown string

var statusCmd = &cobra.Command{
	Use:   "status [name...]",
	Short: "Show status of configured MCP servers",
	Long:  statusLongMarkdown,
	Args:  cobra.ArbitraryArgs,
	RunE:  executeMCPStatus,
}

func init() {
	internal.RegisterCommandMetadata(
		statusCmd,
		internal.WithDocumentationURL("https://atmos.tools/cli/commands/mcp/status"),
	)
	mcpcmd.McpCmd.AddCommand(statusCmd)
}

// executeMCPStatus starts each selected server, checks it, and prints a summary table. Each
// server's start and ping are limited by its own `timeout` setting.
func executeMCPStatus(cmd *cobra.Command, args []string) error {
	defer perf.Track(nil, "cmd.mcpStatus")()

	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, false)
	if err != nil {
		return err
	}

	if nudge := atmosProNudge(&atmosConfig); nudge != "" {
		ui.Info(nudge)
	}

	// Without names, an empty configuration only needs the hint. Named servers go through the
	// normal lookup, so an unknown name is still an error.
	if len(atmosConfig.MCP.Servers) == 0 && len(args) == 0 {
		ui.Info(noServersConfiguredMessage(atmosConfig.MCP.IsEnabled()))
		return nil
	}

	mgr, err := mcpclient.NewManager(atmosConfig.MCP.Servers)
	if err != nil {
		return err
	}
	defer mgr.StopAll() //nolint:errcheck // Best-effort cleanup.

	sessions, err := selectStatusSessions(mgr, args)
	if err != nil {
		return err
	}

	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}

	startOpts := buildStartOptions(&atmosConfig)
	headers := []string{"NAME", "STATUS", "TOOLS", "DESCRIPTION"}
	rows := make([][]string, 0, len(sessions))
	for _, session := range sessions {
		result := mgr.Test(ctx, session.Name(), startOpts...)
		rows = append(rows, formatStatusRow(session.Name(), session.Config().Description, result))
	}

	ui.Writeln(theme.CreateMinimalTable(headers, rows))
	return nil
}

// selectStatusSessions returns every session when names is empty, otherwise the named
// sessions in the given order. An unknown name is an error, so a typo is not silently
// reported as an empty table.
func selectStatusSessions(mgr *mcpclient.Manager, names []string) ([]*mcpclient.Session, error) {
	if len(names) == 0 {
		return mgr.List(), nil
	}
	sessions := make([]*mcpclient.Session, 0, len(names))
	seen := make(map[string]bool, len(names))
	for _, name := range names {
		if seen[name] {
			continue
		}
		seen[name] = true
		session, err := mgr.Get(name)
		if err != nil {
			return nil, err
		}
		sessions = append(sessions, session)
	}
	return sessions, nil
}

// formatStatusRow builds a table row from a test result.
func formatStatusRow(name, description string, result *mcpclient.TestResult) []string {
	status := "error"
	toolCount := "0"

	if result.PingOK {
		status = "running"
	} else if result.ServerStarted {
		status = "degraded"
	}

	if result.ToolCount > 0 {
		toolCount = fmt.Sprintf("%d", result.ToolCount)
	}

	desc := description
	if result.Error != nil {
		const maxErrLen = 50
		errMsg := result.Error.Error()
		if len(errMsg) > maxErrLen {
			errMsg = errMsg[:maxErrLen-3] + "..."
		}
		if desc != "" {
			desc += " "
		}
		desc += "(" + errMsg + ")"
	}

	return []string{name, status, toolCount, desc}
}
