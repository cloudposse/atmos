package proexec

import (
	"github.com/cloudposse/atmos/pkg/pro/dtos"
	"github.com/cloudposse/atmos/pkg/schema"
)

const (
	commandApply  = "apply"
	commandDeploy = "deploy"
)

// AppliesSavedPlan reports whether a command applies a saved plan.
// The saved plan can describe a teardown, which the apply step cannot tell,
// so a successful run must not assert a sync state.
func AppliesSavedPlan(command string, info *schema.ConfigAndStacksInfo) bool { //nolint:lintroller // Pure predicate, no I/O.
	if command != commandApply && command != commandDeploy {
		return false
	}

	return info != nil && (info.UseTerraformPlan || info.PlanFile != "")
}

// WithholdStateOnSuccess removes the classified state from a successful component entry,
// so the record makes no claim that the component is in sync. It accepts one entry map
// or the {"components": [...]} wrapper. A failed entry keeps its failed state.
func WithholdStateOnSuccess(data any) { //nolint:lintroller // In-memory map edit, no I/O.
	m, ok := data.(map[string]any)
	if !ok {
		return
	}

	if components, ok := m["components"].([]any); ok {
		for _, component := range components {
			WithholdStateOnSuccess(component)
		}
		return
	}

	// A state of failed at exit code 0 comes from a failed hook, so it stays.
	if code, ok := m["exit_code"].(int); ok && code == 0 && m["state"] != string(dtos.StateFailed) {
		delete(m, "state")
	}
}
