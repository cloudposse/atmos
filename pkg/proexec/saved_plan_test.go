package proexec

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/cloudposse/atmos/pkg/schema"
)

func TestAppliesSavedPlan(t *testing.T) {
	tests := []struct {
		name    string
		command string
		info    *schema.ConfigAndStacksInfo
		want    bool
	}{
		{name: "apply from plan flag", command: "apply", info: &schema.ConfigAndStacksInfo{UseTerraformPlan: true}, want: true},
		{name: "deploy from plan file", command: "deploy", info: &schema.ConfigAndStacksInfo{PlanFile: "plan.tfplan"}, want: true},
		{name: "plain apply", command: "apply", info: &schema.ConfigAndStacksInfo{}, want: false},
		{name: "plan with plan file", command: "plan", info: &schema.ConfigAndStacksInfo{PlanFile: "plan.tfplan"}, want: false},
		{name: "destroy with plan file", command: "destroy", info: &schema.ConfigAndStacksInfo{UseTerraformPlan: true}, want: false},
		{name: "nil info", command: "apply", info: nil, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, AppliesSavedPlan(tt.command, tt.info))
		})
	}
}

func TestWithholdStateOnSuccess(t *testing.T) {
	t.Run("successful entry loses its state and keeps the exit code", func(t *testing.T) {
		entry := map[string]any{"exit_code": 0, "state": "in_sync", "operation": "apply"}
		WithholdStateOnSuccess(entry)
		assert.NotContains(t, entry, "state")
		assert.Equal(t, 0, entry["exit_code"])
		assert.Equal(t, "apply", entry["operation"])
	})

	t.Run("failed entry keeps its failed state", func(t *testing.T) {
		entry := map[string]any{"exit_code": 1, "state": "failed"}
		WithholdStateOnSuccess(entry)
		assert.Equal(t, "failed", entry["state"])
	})

	t.Run("successful entry already failed by a hook is not mistaken for success", func(t *testing.T) {
		entry := map[string]any{"exit_code": 0, "state": "failed"}
		WithholdStateOnSuccess(entry)
		assert.Equal(t, "failed", entry["state"])
	})

	t.Run("wrapper applies to every component", func(t *testing.T) {
		ok := map[string]any{"exit_code": 0, "state": "in_sync"}
		bad := map[string]any{"exit_code": 1, "state": "failed"}
		WithholdStateOnSuccess(map[string]any{"version": 1, "components": []any{ok, bad}})
		assert.NotContains(t, ok, "state")
		assert.Equal(t, "failed", bad["state"])
	})

	t.Run("nil and non-map data are ignored", func(t *testing.T) {
		assert.NotPanics(t, func() { WithholdStateOnSuccess(nil) })
		assert.NotPanics(t, func() { WithholdStateOnSuccess("text") })
	})
}
