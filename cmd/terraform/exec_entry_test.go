package terraform

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/pro/dtos"
)

func TestTerraformOperation(t *testing.T) {
	tests := []struct {
		subCommand string
		want       dtos.Operation
		ok         bool
	}{
		{subCommand: "plan", want: dtos.OperationPlan, ok: true},
		{subCommand: "apply", want: dtos.OperationApply, ok: true},
		{subCommand: "deploy", want: dtos.OperationApply, ok: true},
		{subCommand: "destroy", want: dtos.OperationDestroy, ok: true},
		{subCommand: "output", ok: false},
		{subCommand: "", ok: false},
	}

	for _, tt := range tests {
		t.Run(tt.subCommand, func(t *testing.T) {
			got, ok := terraformOperation(tt.subCommand)
			assert.Equal(t, tt.ok, ok)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestTerraformMapping(t *testing.T) {
	tests := []struct {
		name string
		op   dtos.Operation
		code int
		want dtos.State
	}{
		{name: "plan no changes", op: dtos.OperationPlan, code: 0, want: dtos.StateInSync},
		{name: "plan changes", op: dtos.OperationPlan, code: 2, want: dtos.StateOutOfSync},
		{name: "plan error", op: dtos.OperationPlan, code: 1, want: dtos.StateFailed},
		{name: "apply success", op: dtos.OperationApply, code: 0, want: dtos.StateInSync},
		{name: "apply code two is not success", op: dtos.OperationApply, code: 2, want: dtos.StateFailed},
		{name: "apply error", op: dtos.OperationApply, code: 1, want: dtos.StateFailed},
		{name: "destroy success", op: dtos.OperationDestroy, code: 0, want: dtos.StateOutOfSync},
		{name: "destroy error", op: dtos.OperationDestroy, code: 1, want: dtos.StateFailed},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, terraformMapping(tt.op).Classify(tt.code))
		})
	}
}

// TestBuildTerraformExecData_AddsClassifiedEntryFields proves each Terraform
// entry carries the operation, the raw exit code and the classified state,
// and keeps every field that existed before.
func TestBuildTerraformExecData_AddsClassifiedEntryFields(t *testing.T) {
	tests := []struct {
		name       string
		subCommand string
		exitCode   int
		operation  string
		state      string
	}{
		{name: "plan with changes", subCommand: "plan", exitCode: 2, operation: "plan", state: "out_of_sync"},
		{name: "plan without changes", subCommand: "plan", exitCode: 0, operation: "plan", state: "in_sync"},
		{name: "plan error", subCommand: "plan", exitCode: 1, operation: "plan", state: "failed"},
		{name: "apply success", subCommand: "apply", exitCode: 0, operation: "apply", state: "in_sync"},
		{name: "apply failure", subCommand: "apply", exitCode: 1, operation: "apply", state: "failed"},
		{name: "deploy is apply", subCommand: "deploy", exitCode: 0, operation: "apply", state: "in_sync"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := buildTerraformExecData(tt.subCommand, "not terraform output at all", "web", "plat-use2-dev", tt.exitCode)
			require.NotNil(t, result)
			entry, ok := result.(map[string]any)
			require.True(t, ok)

			assert.Equal(t, tt.operation, entry["operation"])
			assert.Equal(t, tt.exitCode, entry["exit_code"])
			assert.Equal(t, tt.state, entry["state"])

			// Fields that existed before stay.
			for _, key := range []string{"version", "logs", "resource_counts", "outputs", "warnings", "changes", "has_changes", "has_errors", "errors", "component", "stack"} {
				assert.Contains(t, entry, key)
			}
			for _, key := range []string{"emulated", "deleted", "deletion_type"} {
				assert.NotContains(t, entry, key)
			}
		})
	}
}
