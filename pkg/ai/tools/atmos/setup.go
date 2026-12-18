package atmos

import (
	"github.com/cloudposse/atmos/pkg/ai/tools"
	"github.com/cloudposse/atmos/pkg/ai/tools/permission"
	"github.com/cloudposse/atmos/pkg/lsp/client"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

// RegisterTools registers Atmos tools to the registry. When atmosConfig.AI.Tools.Allowed is
// non-empty, only tools matching one of those name patterns are registered — every other tool
// simply doesn't exist for this session (it won't appear in tools/list or atmos ai chat's tool
// set). An empty/unset Allowed list registers every tool, unchanged from prior behavior.
func RegisterTools(registry *tools.Registry, atmosConfig *schema.AtmosConfiguration, lspManager client.ManagerInterface) error {
	if err := registerCoreTools(registry, atmosConfig); err != nil {
		return err
	}

	// Register LSP validation tool if LSP manager is available and allowed.
	if lspManager != nil && isToolAllowed(atmosConfig, "validate_file_lsp") {
		if err := registry.Register(NewValidateFileLSPTool(atmosConfig, lspManager)); err != nil {
			return err
		}
	}

	return registerWriteAndExecutionTools(registry, atmosConfig)
}

// isToolAllowed returns true if toolName should be registered: either no allow-list is
// configured (everything registers), or toolName matches one of its patterns.
func isToolAllowed(atmosConfig *schema.AtmosConfiguration, toolName string) bool {
	allowed := atmosConfig.AI.Tools.Allowed
	if len(allowed) == 0 {
		return true
	}
	for _, pattern := range allowed {
		if permission.MatchesPattern(toolName, pattern) {
			return true
		}
	}
	return false
}

// unattendedExcludedToolNames lists tools that need no approval but still have effects an
// unattended caller must not offer: they reach the network (cloning or querying remote sources,
// AWS Security Hub), start authentication that can run a credential process and write
// credential files, evaluate YAML functions such as !exec across stacks (atmos_validate_component
// among them), or fetch remote JSON schemas (atmos_validate_stacks downloads a remote manifest schema).
var unattendedExcludedToolNames = map[string]bool{
	"atmos_vendor_check_updates": true,
	"atmos_version_track_status": true,
	"atmos_vendor_diff":          true,
	"atmos_list_findings":        true,
	"atmos_describe_finding":     true,
	"atmos_analyze_finding":      true,
	"atmos_compliance_report":    true,
	"atmos_auth_whoami":          true,
	"atmos_describe_dependents":  true,
	"get_template_context":       true,
	"describe_affected":          true,
	"atmos_secret_list":          true,
	"atmos_validate_file":        true,
	"atmos_validate_schema":      true,
	"atmos_validate_stacks":      true,
	"atmos_validate_component":   true,
}

// RegisterReadOnlyTools registers only the Atmos tools that never need approval: tools
// that read, describe, list, or validate. Tools that write files, change configuration,
// run commands, reach the network, or authenticate are left out, so a caller that cannot ask a person
// (for example unattended AI analysis) never offers them to the model. As with
// RegisterTools, a non-empty ai.tools.allowed list further limits the set.
//
// The stack readers that stay (describe component, list stacks, list components, list values)
// load the local stack files and the import cache without evaluating templates or YAML functions
// in stack values. Loading still renders Go templates in import paths when
// templates.settings.enabled is true, as every stack load does. On a cold cache they can fetch remote stack imports that the repository's own stack
// configuration declares; finding text cannot choose what they fetch.
func RegisterReadOnlyTools(registry *tools.Registry, atmosConfig *schema.AtmosConfiguration) error {
	defer perf.Track(atmosConfig, "atmos.RegisterReadOnlyTools")()

	candidates := append(coreToolList(atmosConfig), writeAndExecutionToolList(atmosConfig)...)
	readOnly := make([]tools.Tool, 0, len(candidates))
	for _, t := range candidates {
		if !t.RequiresPermission() && !t.IsRestricted() && !unattendedExcludedToolNames[t.Name()] {
			readOnly = append(readOnly, t)
		}
	}
	return registerAll(registry, atmosConfig, readOnly)
}

// registerCoreTools registers read-only, introspection, and search tools.
func registerCoreTools(registry *tools.Registry, atmosConfig *schema.AtmosConfiguration) error {
	return registerAll(registry, atmosConfig, coreToolList(atmosConfig))
}

// coreToolList builds the read-only, introspection, and search tools.
func coreToolList(atmosConfig *schema.AtmosConfiguration) []tools.Tool {
	return []tools.Tool{
		NewReadComponentFileTool(atmosConfig),
		NewReadStackFileTool(atmosConfig),
		NewDescribeComponentTool(atmosConfig),
		NewListStacksTool(atmosConfig),
		NewDescribeAffectedTool(atmosConfig),
		NewValidateStacksTool(atmosConfig),
		NewValidateSchemaTool(atmosConfig),
		NewReadFileTool(atmosConfig),
		NewSearchFilesTool(atmosConfig),
		NewListComponentFilesTool(atmosConfig),
		NewGetTemplateContextTool(atmosConfig),
		NewTerraformComponentHCLGetTool(atmosConfig),
		NewListFindingsTool(atmosConfig),
		NewDescribeFindingTool(atmosConfig),
		NewAnalyzeFindingTool(atmosConfig),
		NewComplianceReportTool(atmosConfig),
		NewConfigGetTool(atmosConfig),
		NewConfigListTool(atmosConfig),
		NewStackConfigGetTool(atmosConfig),
		NewStackConfigListTool(atmosConfig),
		NewVendorConfigGetTool(atmosConfig),
		NewVendorConfigListTool(atmosConfig),
		NewVendorCheckUpdatesTool(atmosConfig),
		NewVendorDiffTool(atmosConfig),
		NewVersionTrackStatusTool(atmosConfig),
		NewListCommandsTool(atmosConfig),
		NewCommandHelpTool(atmosConfig),
		NewDescribeDependentsTool(atmosConfig),
		NewDescribeWorkflowsTool(atmosConfig),
		NewListWorkflowsTool(atmosConfig),
		NewListComponentsTool(atmosConfig),
		NewListValuesTool(atmosConfig),
		NewAuthWhoamiTool(atmosConfig),
		NewAuthListTool(atmosConfig),
		NewToolchainListTool(atmosConfig),
		NewSecretListTool(atmosConfig),
		NewValidateComponentTool(atmosConfig),
		NewValidateFileTool(atmosConfig),
	}
}

// registerWriteAndExecutionTools registers write, execution, and web search tools.
func registerWriteAndExecutionTools(registry *tools.Registry, atmosConfig *schema.AtmosConfiguration) error {
	return registerAll(registry, atmosConfig, writeAndExecutionToolList(atmosConfig))
}

// writeAndExecutionToolList builds the write, execution, and web search tools.
func writeAndExecutionToolList(atmosConfig *schema.AtmosConfiguration) []tools.Tool {
	return []tools.Tool{
		NewWriteComponentFileTool(atmosConfig),
		NewTerraformComponentHCLEditTool(atmosConfig),
		NewWriteStackFileTool(atmosConfig),
		NewEditFileTool(atmosConfig),
		NewExecuteAtmosCommandTool(atmosConfig),
		NewExecuteBashCommandTool(atmosConfig),
		NewWebSearchTool(atmosConfig),
		NewConfigSetTool(atmosConfig),
		NewConfigDeleteTool(atmosConfig),
		NewConfigFormatTool(atmosConfig),
		NewStackConfigSetTool(atmosConfig),
		NewStackConfigDeleteTool(atmosConfig),
		NewStackConfigFormatTool(atmosConfig),
		NewVendorConfigSetTool(atmosConfig),
		NewVendorConfigDeleteTool(atmosConfig),
		NewVendorConfigFormatTool(atmosConfig),
		NewVendorUpdateTool(atmosConfig),
		NewVersionTrackAddTool(atmosConfig),
		NewVersionTrackSetTool(atmosConfig),
		NewVersionTrackRemoveTool(atmosConfig),
		NewVersionTrackUpdateTool(atmosConfig),
		NewToolchainAddTool(atmosConfig),
		NewToolchainRemoveTool(atmosConfig),
		NewToolchainSetTool(atmosConfig),
	}
}

// registerAll registers every tool in toolList that passes isToolAllowed to the registry.
func registerAll(registry *tools.Registry, atmosConfig *schema.AtmosConfiguration, toolList []tools.Tool) error {
	for _, t := range toolList {
		if !isToolAllowed(atmosConfig, t.Name()) {
			continue
		}
		if err := registry.Register(t); err != nil {
			return err
		}
	}
	return nil
}
