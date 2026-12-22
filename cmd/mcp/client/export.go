package client

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"strings"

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

//go:embed markdown/atmos_mcp_export.md
var exportLongMarkdown string

const (
	configFilePermissions      = 0o600
	configDirectoryPermissions = 0o700
)

var exportCmd = &cobra.Command{
	Use:   "export",
	Short: "Export .mcp.json from atmos.yaml MCP server configuration",
	Long:  exportLongMarkdown,
	Args:  cobra.NoArgs,
	RunE:  executeMCPExport,
}

func init() {
	exportCmd.Flags().StringP("output", "o", ".mcp.json", "Output file path (.toml uses Codex format, otherwise JSON)")
	internal.RegisterCommandMetadata(
		exportCmd,
		internal.WithDocumentationURL("https://atmos.tools/cli/commands/mcp/export"),
	)
	mcpcmd.McpCmd.AddCommand(exportCmd)
}

func executeMCPExport(cmd *cobra.Command, _ []string) error {
	defer perf.Track(nil, "cmd.mcpExport")()
	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, false)
	if err != nil {
		return err
	}

	if len(atmosConfig.MCP.Servers) == 0 {
		ui.Info("No MCP servers configured. Add servers under `mcp.servers` in `atmos.yaml`.")
		return nil
	}

	outputFile, _ := cmd.Flags().GetString("output")

	// Delegate to the shared package builder so the exported .mcp.json matches
	// what the in-process MCP client uses (env-key normalization, `atmos auth
	// exec` wrapping for identity-having servers). No PATH override: baking an
	// install-time snapshot of the local machine's PATH into a shared config
	// file just made it non-portable across contributors' machines.
	config := mcpclient.GenerateMCPConfig(atmosConfig.MCP.Servers, "")

	data, err := marshalMCPExport(*config, outputFile)
	if err != nil {
		return fmt.Errorf("%w: %w", errUtils.ErrMCPConfigMarshalFailed, err)
	}

	if err := os.MkdirAll(filepath.Dir(outputFile), configDirectoryPermissions); err != nil {
		return fmt.Errorf("%w: %s: %w", errUtils.ErrMCPConfigWriteFailed, outputFile, err)
	}
	if err := os.WriteFile(outputFile, append(data, '\n'), configFilePermissions); err != nil {
		return fmt.Errorf("%w: %s: %w", errUtils.ErrMCPConfigWriteFailed, outputFile, err)
	}
	// Enforce permissions on existing files (WriteFile only sets perms on new files).
	if err := os.Chmod(outputFile, configFilePermissions); err != nil {
		return fmt.Errorf("%w: %s: %w", errUtils.ErrMCPConfigPermsFailed, outputFile, err)
	}

	ui.Success(fmt.Sprintf("Generated %s with %d server(s)", outputFile, len(config.MCPServers)))
	warnClearTextSecrets(outputFile, config)
	return nil
}

// warnClearTextSecrets warns when a generated client config holds values that look like
// secrets. Values from YAML functions such as `!env` are resolved before export, so the
// file can contain a credential in clear text even though atmos.yaml only references it.
func warnClearTextSecrets(file string, config *mcpclient.MCPJSONConfig) {
	found := mcpclient.ClearTextSecrets(config)
	if len(found) == 0 {
		return
	}
	ui.Warningf("Values that look like secrets were written in clear text to %s: %s. "+
		"Do not commit these files, or replace the values with environment variable references your AI client supports.",
		file, strings.Join(found, ", "))
}
