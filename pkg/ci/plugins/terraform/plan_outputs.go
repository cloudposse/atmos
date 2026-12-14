package terraform

import (
	"strconv"

	"github.com/cloudposse/atmos/pkg/ci/internal/plugin"
	log "github.com/cloudposse/atmos/pkg/logger"
)

// Plan-only CI output variable names.
const (
	outputHasAdditions    = "has_additions"
	outputHasDestructions = "has_destructions"
	outputPlanSummary     = "plan_summary"
	outputArtifactKey     = "artifact_key"
)

// addPlanOutputVariables adds the plan-only output variables. A replacement both creates and
// destroys a resource, so it counts toward has_additions and has_destructions.
func addPlanOutputVariables(vars map[string]string, data *plugin.TerraformOutputData) {
	if data == nil {
		return
	}
	counts := data.ResourceCounts
	vars[outputHasAdditions] = strconv.FormatBool(counts.Create+counts.Replace > 0)
	vars[outputHasDestructions] = strconv.FormatBool(counts.Destroy+counts.Replace > 0)
	if summary := planSummaryLine(data); summary != "" {
		vars[outputPlanSummary] = summary
	}
}

// planSummaryLine returns the plan summary in Terraform's own format, for example
// "Plan: 3 to add, 1 to change, 0 to destroy.". Terraform counts a replacement in both
// the add and destroy totals. A plan without resource changes keeps the readable
// ChangedResult text (for example the no-changes message), which may be empty.
func planSummaryLine(data *plugin.TerraformOutputData) string {
	counts := data.ResourceCounts
	if counts.Create+counts.Change+counts.Replace+counts.Destroy == 0 {
		return data.ChangedResult
	}
	var prefix string
	if counts.Import > 0 {
		prefix = strconv.Itoa(counts.Import) + " to import, "
	}
	return "Plan: " + prefix +
		strconv.Itoa(counts.Create+counts.Replace) + " to add, " +
		strconv.Itoa(counts.Change) + " to change, " +
		strconv.Itoa(counts.Destroy+counts.Replace) + " to destroy."
}

// planArtifactKey returns the planfile storage key a plan is uploaded under, or "" when the command
// is not a plan, planfile storage is not configured, or the key cannot be built.
func (p *Plugin) planArtifactKey(ctx *plugin.HookContext) string {
	if ctx == nil || ctx.Command != "plan" || !isPlanfileStorageEnabled(ctx.Config) {
		return ""
	}
	key, err := p.getArtifactKey(ctx.Info, ctx.CICtx)
	if err != nil {
		log.Debug("Planfile artifact key unavailable for CI output", "error", err)
		return ""
	}
	return key
}
