package client

import (
	"context"
	_ "embed"
	"errors"

	"github.com/spf13/cobra"

	"github.com/cloudposse/atmos/cmd/internal"
	"github.com/cloudposse/atmos/cmd/mcp/mcpcmd"
	errUtils "github.com/cloudposse/atmos/errors"
	cfg "github.com/cloudposse/atmos/pkg/config"
	log "github.com/cloudposse/atmos/pkg/logger"
	mcpclient "github.com/cloudposse/atmos/pkg/mcp/client"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/ui"
)

//go:embed markdown/atmos_mcp_restart.md
var restartLongMarkdown string

var restartCmd = &cobra.Command{
	Use:   "restart <name>",
	Short: "Validate that an MCP server can stop and restart cleanly (does not leave the server running)",
	Long:  restartLongMarkdown,
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		defer perf.Track(nil, "cmd.mcpRestart")()

		name := args[0]

		atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, false)
		if err != nil {
			return err
		}

		mgr, err := mcpclient.NewManager(atmosConfig.MCP.Servers)
		if err != nil {
			return err
		}

		ctx := cmd.Context()
		if ctx == nil {
			ctx = context.Background()
		}

		// Start fresh with toolchain resolution.
		return restartServer(ctx, mgr, name, buildStartOptions(&atmosConfig)...)
	},
}

// restartServer checks that the server can go through a stop and start cycle, and stops it again.
// It reports success only when that last stop is confirmed.
func restartServer(ctx context.Context, mgr *mcpclient.Manager, name string, startOpts ...mcpclient.StartOption) error {
	// Stop if running (ignore error — it may not be running).
	_ = mgr.Stop(name)

	if err := mgr.Start(ctx, name, startOpts...); err != nil {
		// The server can be connected although its start failed. StopAll waits until it is closed, and logs
		// a warning when the server does not confirm that.
		_ = mgr.StopAll()
		return err
	}

	session, err := mgr.Get(name)
	if err != nil {
		return err
	}
	toolCount := len(session.Tools())

	// Clean up — MCP servers are subprocess-based and started on-demand by AI commands.
	// This command verifies the server can restart successfully (stop + start cycle).
	err = mgr.Stop(name)
	if errors.Is(err, errUtils.ErrMCPServerStopUnconfirmed) {
		return errUtils.Build(err).
			WithExplanationf("MCP server `%s` started (%d tools available), but did not confirm that it stopped. It may still be running.", name, toolCount).
			WithHint("Check for a leftover server process, or a session that is still open on an HTTP server").
			Err()
	}
	if err != nil {
		// The close finished with an error. For example, the server exited with a non-zero status.
		log.Debug("MCP server reported an error when it stopped", "name", name, "error", err)
	}

	ui.Successf("Restarted MCP server `%s` (%d tools available)", name, toolCount)
	return nil
}

func init() {
	internal.RegisterCommandMetadata(
		restartCmd,
		internal.WithDocumentationURL("https://atmos.tools/cli/commands/mcp/restart"),
	)
	mcpcmd.McpCmd.AddCommand(restartCmd)
}
