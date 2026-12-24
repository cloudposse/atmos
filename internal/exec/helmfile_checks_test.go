package exec

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/provisioner/target"
	"github.com/cloudposse/atmos/pkg/schema"
)

func helmfileProvisionSection() map[string]any {
	return map[string]any{
		cfg.ProvisionSectionName: map[string]any{
			"default": "deploy-repo",
			"targets": map[string]any{
				"deploy-repo": map[string]any{"kind": "git"},
				"other-repo":  map[string]any{"kind": "git"},
			},
		},
	}
}

// TestSelectHelmfileTarget verifies that Helmfile apply, sync, and deploy honor
// provision.default like native Helm apply, that read-only subcommands keep running
// against the cluster, that an explicit --target always wins, and that earlier
// edition pins keep ignoring provision.default.
func TestSelectHelmfileTarget(t *testing.T) {
	tests := []struct {
		name       string
		edition    string
		subCommand string
		flagTarget string
		section    map[string]any
		wantName   string
		wantNil    bool
	}{
		{name: "apply honors provision.default", subCommand: "apply", section: helmfileProvisionSection(), wantName: "deploy-repo"},
		{name: "sync honors provision.default", subCommand: "sync", section: helmfileProvisionSection(), wantName: "deploy-repo"},
		{name: "deploy honors provision.default", subCommand: "deploy", section: helmfileProvisionSection(), wantName: "deploy-repo"},
		{name: "pin on the change date honors provision.default", edition: "2026-12-14", subCommand: "apply", section: helmfileProvisionSection(), wantName: "deploy-repo"},
		{name: "diff ignores provision.default", subCommand: "diff", section: helmfileProvisionSection(), wantNil: true},
		{name: "destroy ignores provision.default", subCommand: "destroy", section: helmfileProvisionSection(), wantNil: true},
		{name: "earlier pin ignores provision.default", edition: "2026-12-13", subCommand: "apply", section: helmfileProvisionSection(), wantNil: true},
		{name: "explicit target wins over provision.default", subCommand: "apply", flagTarget: "other-repo", section: helmfileProvisionSection(), wantName: "other-repo"},
		{name: "explicit target honored on earlier pins", edition: "2026-12-13", subCommand: "diff", flagTarget: "other-repo", section: helmfileProvisionSection(), wantName: "other-repo"},
		{name: "no provision section selects the cluster", subCommand: "apply", section: map[string]any{}, wantName: target.DefaultClusterTargetName},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			atmosConfig := &schema.AtmosConfiguration{Edition: tt.edition}
			info := &schema.ConfigAndStacksInfo{SubCommand: tt.subCommand, ComponentSection: tt.section}

			selected, err := selectHelmfileTarget(atmosConfig, info, tt.flagTarget)
			require.NoError(t, err)
			if tt.wantNil {
				assert.Nil(t, selected)
				return
			}
			require.NotNil(t, selected)
			assert.Equal(t, tt.wantName, selected.Name)
		})
	}
}

func TestSelectHelmfileTargetErrors(t *testing.T) {
	_, err := selectHelmfileTarget(&schema.AtmosConfiguration{Edition: "not-a-date"},
		&schema.ConfigAndStacksInfo{SubCommand: "apply", ComponentSection: helmfileProvisionSection()}, "")
	require.Error(t, err, "an invalid edition pin must fail instead of picking a code path")

	_, err = selectHelmfileTarget(&schema.AtmosConfiguration{},
		&schema.ConfigAndStacksInfo{SubCommand: "apply", ComponentSection: helmfileProvisionSection()}, "missing")
	require.ErrorIs(t, err, errUtils.ErrProvisionTargetNotFound)
}

// writeHelmfilePreviewProject writes a minimal Helmfile project with the given
// component body and chdirs into it.
func writeHelmfilePreviewProject(t *testing.T, componentBody string, createComponentDir bool) {
	t.Helper()
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "stacks"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "schemas"), 0o755))
	if createComponentDir {
		require.NoError(t, os.MkdirAll(filepath.Join(root, "components", "helmfile", "app"), 0o755))
	}
	require.NoError(t, os.WriteFile(filepath.Join(root, "atmos.yaml"), []byte(`base_path: .
components:
  helmfile:
    base_path: components/helmfile
stacks:
  base_path: stacks
  included_paths: ['*.yaml']
  name_template: '{{ .vars.stage }}'
schemas:
  jsonschema:
    base_path: schemas
`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "schemas", "app.json"), []byte(`{
  "$schema": "http://json-schema.org/draft-07/schema#",
  "type": "object",
  "properties": {"vars": {"type": "object", "required": ["replicas"]}}
}`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "stacks", "dev.yaml"), []byte(`vars: {stage: dev}
components:
  helmfile:
    app:
`+componentBody), 0o600))
	t.Chdir(root)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", root)
	t.Setenv("ATMOS_BASE_PATH", root)
}

const helmfileValidationSettings = `      settings:
        validation:
          check-app:
            schema_type: jsonschema
            schema_path: app.json
`

func helmfileDryRunInfo() schema.ConfigAndStacksInfo {
	return schema.ConfigAndStacksInfo{
		Stack: "dev", ComponentType: "helmfile", ComponentFromArg: "app", SubCommand: "diff",
		ProcessTemplates: true, ProcessFunctions: true, DryRun: true,
	}
}

// A dry run must report a missing component directory like a real run does.
func TestExecuteHelmfile_DryRunRejectsMissingComponentDirectory(t *testing.T) {
	writeHelmfilePreviewProject(t, "      vars: {replicas: 1}\n", false)

	err := ExecuteHelmfile(helmfileDryRunInfo())
	require.ErrorIs(t, err, errUtils.ErrInvalidComponent)
	assert.Contains(t, err.Error(), "does not exist")
}

// A dry run must run the component's settings.validation policies like a real run does.
func TestExecuteHelmfile_DryRunRunsValidationPolicies(t *testing.T) {
	writeHelmfilePreviewProject(t, "      vars: {name: app}\n"+helmfileValidationSettings, true)

	err := ExecuteHelmfile(helmfileDryRunInfo())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "replicas")
}

// A dry run of a valid component with an existing directory still previews the command.
func TestExecuteHelmfile_DryRunPassesValidComponent(t *testing.T) {
	writeHelmfilePreviewProject(t, "      vars: {replicas: 1}\n"+helmfileValidationSettings, true)

	require.NoError(t, ExecuteHelmfile(helmfileDryRunInfo()))
}

// TestHelmfileComponentIsGenerated verifies that a missing directory is only excused when
// auto_generate_files is on and the component has a generate section.
func TestHelmfileComponentIsGenerated(t *testing.T) {
	withGenerate := &schema.ConfigAndStacksInfo{ComponentSection: map[string]any{
		"generate": map[string]any{"helmfile.yaml": "releases: []\n"},
	}}
	without := &schema.ConfigAndStacksInfo{ComponentSection: map[string]any{}}
	enabled := &schema.AtmosConfiguration{}
	enabled.Components.Helmfile.AutoGenerateFiles = true
	disabled := &schema.AtmosConfiguration{}

	assert.True(t, helmfileComponentIsGenerated(enabled, withGenerate))
	assert.False(t, helmfileComponentIsGenerated(enabled, without), "no generate section")
	assert.False(t, helmfileComponentIsGenerated(disabled, withGenerate), "auto_generate_files is off")
}

func helmfileRealRunInfo() schema.ConfigAndStacksInfo {
	info := helmfileDryRunInfo()
	info.DryRun = false
	return info
}

// A real run must stop on a failed validation policy before it writes a varfile or runs helmfile.
func TestExecuteHelmfile_RealRunRejectsFailedValidationPolicies(t *testing.T) {
	writeHelmfilePreviewProject(t, "      vars: {name: app}\n"+helmfileValidationSettings, true)

	err := ExecuteHelmfile(helmfileRealRunInfo())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "replicas")
}

// A real run must report a component directory that does not exist.
func TestExecuteHelmfile_RealRunRejectsMissingComponentDirectory(t *testing.T) {
	writeHelmfilePreviewProject(t, "      vars: {replicas: 1}\n", false)

	err := ExecuteHelmfile(helmfileRealRunInfo())
	require.ErrorIs(t, err, errUtils.ErrInvalidComponent)
	assert.Contains(t, err.Error(), "does not exist")
}

// An unknown --target must fail before the varfile is written, so no file is left behind.
func TestExecuteHelmfile_UnknownTargetFailsBeforeWritingVarfile(t *testing.T) {
	writeHelmfilePreviewProject(t, "      vars: {replicas: 1}\n", true)
	componentDir := filepath.Join("components", "helmfile", "app")

	info := helmfileRealRunInfo()
	info.AdditionalArgsAndFlags = []string{"--target", "missing"}
	err := ExecuteHelmfile(info)

	require.ErrorIs(t, err, errUtils.ErrProvisionTargetNotFound)
	entries, readErr := os.ReadDir(componentDir)
	require.NoError(t, readErr)
	assert.Empty(t, entries, "no varfile may be written when target selection fails")
}

// A dry run must resolve the --target like a real run, so an unknown one is reported.
func TestExecuteHelmfile_DryRunRejectsUnknownTarget(t *testing.T) {
	writeHelmfilePreviewProject(t, "      vars: {replicas: 1}\n", true)

	info := helmfileDryRunInfo()
	info.AdditionalArgsAndFlags = []string{"--target", "missing"}

	require.ErrorIs(t, ExecuteHelmfile(info), errUtils.ErrProvisionTargetNotFound)
}

// A dry run lets a component whose directory comes from a generate section pass the
// directory check, but a directory-less component without one is still rejected.
func TestCheckHelmfilePreviewComponent_GeneratedDirectory(t *testing.T) {
	writeHelmfilePreviewProject(t, "      vars: {replicas: 1}\n      generate:\n        helmfile.yaml: \"releases: []\"\n", false)

	atmosConfig := schema.AtmosConfiguration{}
	atmosConfig.Components.Helmfile.AutoGenerateFiles = true
	atmosConfig.Components.Helmfile.BasePath = "components/helmfile"
	info := schema.ConfigAndStacksInfo{
		ComponentFromArg: "app", FinalComponent: "app",
		ComponentSection: map[string]any{"generate": map[string]any{"helmfile.yaml": "releases: []"}},
	}
	cwd, err := os.Getwd()
	require.NoError(t, err)
	atmosConfig.BasePath = cwd

	require.NoError(t, checkHelmfilePreviewComponent(&atmosConfig, &info))

	info.ComponentSection = map[string]any{}
	require.ErrorIs(t, checkHelmfilePreviewComponent(&atmosConfig, &info), errUtils.ErrInvalidComponent)
}
