package terraform

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/ci/internal/plugin"
	"github.com/cloudposse/atmos/pkg/ci/internal/provider"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestGetOutputVariables_PlanVariables(t *testing.T) {
	p := &Plugin{}

	tests := []struct {
		name             string
		counts           plugin.ResourceCounts
		changedResult    string
		wantAdditions    string
		wantDestructions string
		wantSummary      string
	}{
		{
			name:             "creates only",
			counts:           plugin.ResourceCounts{Create: 3, Change: 1},
			changedResult:    "3 resources to add, 1 resource to change",
			wantAdditions:    "true",
			wantDestructions: "false",
			wantSummary:      "Plan: 3 to add, 1 to change, 0 to destroy.",
		},
		{
			name:             "destroys only",
			counts:           plugin.ResourceCounts{Destroy: 2},
			changedResult:    "2 resources to destroy",
			wantAdditions:    "false",
			wantDestructions: "true",
			wantSummary:      "Plan: 0 to add, 0 to change, 2 to destroy.",
		},
		{
			name:             "replacement creates and destroys",
			counts:           plugin.ResourceCounts{Replace: 1},
			changedResult:    "1 resource to replace",
			wantAdditions:    "true",
			wantDestructions: "true",
			wantSummary:      "Plan: 1 to add, 0 to change, 1 to destroy.",
		},
		{
			name:             "imports are reported first",
			counts:           plugin.ResourceCounts{Create: 1, Import: 2},
			changedResult:    "1 resource to add",
			wantAdditions:    "true",
			wantDestructions: "false",
			wantSummary:      "Plan: 2 to import, 1 to add, 0 to change, 0 to destroy.",
		},
		{
			name:             "no changes",
			changedResult:    "No changes. Your infrastructure matches the configuration.",
			wantAdditions:    "false",
			wantDestructions: "false",
			wantSummary:      "No changes. Your infrastructure matches the configuration.",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			result := &plugin.OutputResult{Data: &plugin.TerraformOutputData{ResourceCounts: tc.counts, ChangedResult: tc.changedResult}}
			vars := p.getOutputVariables(result, "plan")
			assert.Equal(t, tc.wantAdditions, vars[outputHasAdditions])
			assert.Equal(t, tc.wantDestructions, vars[outputHasDestructions])
			assert.Equal(t, tc.wantSummary, vars[outputPlanSummary])
		})
	}

	t.Run("empty summary is not written", func(t *testing.T) {
		vars := p.getOutputVariables(&plugin.OutputResult{Data: &plugin.TerraformOutputData{}}, "plan")
		_, ok := vars[outputPlanSummary]
		assert.False(t, ok)
	})

	t.Run("apply does not get plan variables", func(t *testing.T) {
		result := &plugin.OutputResult{Data: &plugin.TerraformOutputData{ResourceCounts: plugin.ResourceCounts{Create: 1}, ChangedResult: "x"}}
		vars := p.getOutputVariables(result, "apply")
		for _, key := range []string{outputHasAdditions, outputHasDestructions, outputPlanSummary} {
			_, ok := vars[key]
			assert.False(t, ok, key)
		}
	})
}

func TestAddPlanOutputVariables_NilData(t *testing.T) {
	vars := map[string]string{}
	addPlanOutputVariables(vars, nil)
	assert.Empty(t, vars)
}

func TestWriteOutputs_PlanArtifactKey(t *testing.T) {
	storage := schema.Components{Terraform: schema.Terraform{Planfiles: schema.PlanfilesConfig{Default: "s3"}}}
	info := &schema.ConfigAndStacksInfo{Stack: "dev", ComponentFromArg: "vpc"}
	ciCtx := &provider.Context{SHA: "abc123", Branch: "main"}

	newCtx := func(command string, components schema.Components, ci *provider.Context) *plugin.HookContext {
		return &plugin.HookContext{
			Config:   &schema.AtmosConfiguration{CI: schema.CIConfig{Enabled: true}, Components: components},
			Provider: newMockProvider(),
			Command:  command,
			Info:     info,
			CICtx:    ci,
		}
	}

	t.Run("plan with storage writes the artifact key", func(t *testing.T) {
		p := &Plugin{}
		ctx := newCtx("plan", storage, ciCtx)
		require.NoError(t, p.writeOutputs(ctx, &plugin.OutputResult{}, ""))
		wantKey, err := p.getArtifactKey(info, ciCtx)
		require.NoError(t, err)
		assert.Equal(t, wantKey, ctx.Provider.(*mockProvider).writer.outputs[outputArtifactKey])
	})

	for _, tc := range []struct {
		name       string
		command    string
		components schema.Components
		ciCtx      *provider.Context
	}{
		{name: "plan without storage", command: "plan", components: schema.Components{}, ciCtx: ciCtx},
		{name: "apply with storage", command: "apply", components: storage, ciCtx: ciCtx},
		{name: "plan without a commit SHA", command: "plan", components: storage, ciCtx: &provider.Context{}},
	} {
		t.Run(tc.name+" omits the artifact key", func(t *testing.T) {
			p := &Plugin{}
			ctx := newCtx(tc.command, tc.components, tc.ciCtx)
			require.NoError(t, p.writeOutputs(ctx, &plugin.OutputResult{}, ""))
			_, ok := ctx.Provider.(*mockProvider).writer.outputs[outputArtifactKey]
			assert.False(t, ok)
		})
	}

	t.Run("nil context", func(t *testing.T) {
		assert.Empty(t, (&Plugin{}).planArtifactKey(nil))
	})
}
