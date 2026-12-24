package client

import (
	"context"
	_ "embed"

	"github.com/spf13/cobra"

	"github.com/cloudposse/atmos/cmd/internal"
	"github.com/cloudposse/atmos/cmd/mcp/mcpcmd"
	errUtils "github.com/cloudposse/atmos/errors"
	cfg "github.com/cloudposse/atmos/pkg/config"
	mcpclient "github.com/cloudposse/atmos/pkg/mcp/client"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/ui"
)

//go:embed markdown/atmos_mcp_test.md
var testLongMarkdown string

var testCmd = &cobra.Command{
	Use:   "test <name>",
	Short: "Test connectivity to an MCP server",
	Long:  testLongMarkdown,
	Args:  cobra.ExactArgs(1),
	RunE:  executeMCPTest,
}

func init() {
	internal.RegisterCommandMetadata(
		testCmd,
		internal.WithDocumentationURL("https://atmos.tools/cli/commands/mcp/test"),
	)
	mcpcmd.McpCmd.AddCommand(testCmd)
}

func executeMCPTest(cmd *cobra.Command, args []string) error {
	defer perf.Track(nil, "cmd.mcpTest")()
	name := args[0]

	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, false)
	if err != nil {
		return err
	}

	mgr, err := mcpclient.NewManager(atmosConfig.MCP.Servers)
	if err != nil {
		return err
	}
	defer mgr.StopAll() //nolint:errcheck // Best-effort cleanup.

	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}

	startOpts := buildStartOptions(&atmosConfig)
	result := mgr.Test(ctx, name, startOpts...)
	printTestResult(result)

	return testResultError(result)
}

// testResultError returns nil when every check passed, and otherwise a silent exit-code
// error so the command exits non-zero (usable as a CI gate). It is silent because
// printTestResult already showed the failed step and its cause; rendering the error again
// would print a second copy of the same message.
func testResultError(result *mcpclient.TestResult) error {
	if result != nil && result.Error == nil && result.PingOK {
		return nil
	}
	return errUtils.ExitCodeError{Code: 1, Silent: true}
}

// printTestResult displays the test results with success/failure indicators.
func printTestResult(result *mcpclient.TestResult) {
	if result.ServerStarted {
		ui.Success("Server started successfully")
	} else {
		ui.Error("Server failed to start")
	}

	if result.Initialized {
		ui.Success("Initialization handshake complete")
	}

	if result.ToolCount > 0 {
		ui.Successf("%d tools available", result.ToolCount)
	} else if result.ServerStarted {
		ui.Warning("No tools available")
	}

	if result.PingOK {
		ui.Success("Server responds to ping")
	} else if result.ServerStarted {
		ui.Warning("Server did not respond to ping")
	}

	// Surface the underlying error message so users have something
	// actionable to investigate. The ✗/⚠️ markers above tell the user
	// WHICH stage failed; this line tells them WHY. Without it, a
	// "Server failed to start" line is uninformative.
	//
	// We print this here (rather than in executeMCPTest) so the single
	// "✗ ... + context" pair stays together in the output, and so that
	// printTestResult stays the single source of stderr output (the
	// command's error is silent, see testResultError).
	if result.Error != nil {
		ui.Errorf("Error: %v", result.Error)
	}
}
