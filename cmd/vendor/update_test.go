package vendor

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/vendoring/lockfile"
	"github.com/cloudposse/atmos/pkg/vendoring/updater"
	"github.com/cloudposse/atmos/pkg/vendoring/version"
)

// TestVendorUpdateCommand_MalformedLabelsErrors proves an unparsable --labels value (missing the
// "=" or ":" key/value separator) is rejected before any manifest/config resolution is attempted.
func TestVendorUpdateCommand_MalformedLabelsErrors(t *testing.T) {
	resetCommandFlags(t, vendorUpdateCmd)
	require.NoError(t, vendorUpdateCmd.Flags().Set("labels", "notkeyvalue"))

	err := vendorUpdateCmd.RunE(vendorUpdateCmd, nil)

	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrInvalidFlag)
}

// TestVendorUpdateCommand_ComponentAndStackRejected drives validateUpdateSelectorFlags' rejection
// of an explicit --component combined with --stack through vendorUpdateCmd.RunE itself -- the
// function has its own direct unit coverage (TestValidateUpdateSelectorFlags in
// component_updater_test.go), but was never previously exercised through the command path.
func TestVendorUpdateCommand_ComponentAndStackRejected(t *testing.T) {
	resetCommandFlags(t, vendorUpdateCmd)
	require.NoError(t, vendorUpdateCmd.Flags().Set("component", "vpc"))
	require.NoError(t, vendorUpdateCmd.Flags().Set("stack", "dev"))

	err := vendorUpdateCmd.RunE(vendorUpdateCmd, nil)

	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrInvalidArgumentError)
}

// TestVendorUpdateCommand_StackSelectorInitCliConfigErrorPropagates proves resolveUpdateSelectors'
// cfg.InitCliConfig failure (an explicit --config file that does not exist) surfaces as RunE's
// error, mirroring TestVendorCleanCmd_InitCliConfigError (clean_test.go) for the equivalent call in
// vendorCleanCmd -- resolveUpdateSelectors only reaches cfg.InitCliConfig when --stack/--labels is
// given, so this must set --stack.
func TestVendorUpdateCommand_StackSelectorInitCliConfigErrorPropagates(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	resetCommandFlags(t, vendorUpdateCmd)
	root := t.TempDir()
	chdirTest(t, root)

	require.NoError(t, vendorUpdateCmd.Flags().Set("stack", "dev"))
	viper.GetViper().Set("config", []string{filepath.Join(root, "does-not-exist.yaml")})
	t.Cleanup(func() { viper.GetViper().Set("config", nil) })

	err := vendorUpdateCmd.RunE(vendorUpdateCmd, nil)

	require.Error(t, err)
}

// TestVendorUpdateCommand_StackSelectorDescribeStacksErrorPropagates proves resolveUpdateSelectors'
// resolveVendorStackLabelsSelector error (a stack manifest that fails to parse, as opposed to one
// that merely resolves to zero components -- see TestVendorUpdateCommand_LabelsSelector's sibling
// "matched nothing" coverage elsewhere) surfaces as RunE's error rather than being swallowed.
func TestVendorUpdateCommand_StackSelectorDescribeStacksErrorPropagates(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	resetCommandFlags(t, vendorUpdateCmd)
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "stacks"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "atmos.yaml"), []byte(
		"base_path: \".\"\nstacks:\n  base_path: stacks\n  included_paths:\n    - \"**/*.yaml\"\n  excluded_paths: []\ncomponents:\n  terraform:\n    base_path: components/terraform\n",
	), 0o644))
	// Malformed YAML (unterminated flow sequence) makes stack loading fail outright, distinct from
	// a well-formed stack that simply has no matching components.
	require.NoError(t, os.WriteFile(filepath.Join(dir, "stacks", "dev.yaml"), []byte("vars: [\n"), 0o644))
	chdirTest(t, dir)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", ".")

	require.NoError(t, vendorUpdateCmd.Flags().Set("stack", "dev"))

	err := vendorUpdateCmd.RunE(vendorUpdateCmd, nil)

	require.Error(t, err)
}

// TestVendorPullRequestConfig proves vendorPullRequestConfig maps every vendor.ci.pull_request.*
// viper key onto the matching schema.VendorPullRequestConfig field -- including Organization,
// Project, and Repository, which only the azuredevops provider consumes (see
// pkg/vendoring/updater.resolveRepositoryAddress) -- so a key/field typo or spelling drift is
// caught by a failing assertion rather than silently reading as an empty string at runtime.
func TestVendorPullRequestConfig(t *testing.T) {
	v := viper.New()
	v.Set("vendor.ci.pull_request.provider", "azuredevops")
	v.Set("vendor.ci.pull_request.base_branch", "main")
	v.Set("vendor.ci.pull_request.branch_prefix", "atmos-update/")
	v.Set("vendor.ci.pull_request.title", "chore: update components")
	v.Set("vendor.ci.pull_request.body", "automated component update")
	v.Set("vendor.ci.pull_request.labels", []string{"component-update", "automated"})
	v.Set("vendor.ci.pull_request.draft", true)
	v.Set("vendor.ci.pull_request.reviewers", []string{"reviewer-guid"})
	v.Set("vendor.ci.pull_request.assignees", []string{"assignee-guid"})
	v.Set("vendor.ci.pull_request.organization", "acme-org")
	v.Set("vendor.ci.pull_request.project", "platform")
	v.Set("vendor.ci.pull_request.repository", "infra")

	got := vendorPullRequestConfig(v)

	assert.Equal(t, schema.VendorPullRequestConfig{
		Provider:     "azuredevops",
		BaseBranch:   "main",
		BranchPrefix: "atmos-update/",
		Title:        "chore: update components",
		Body:         "automated component update",
		Labels:       []string{"component-update", "automated"},
		Draft:        true,
		Reviewers:    []string{"reviewer-guid"},
		Assignees:    []string{"assignee-guid"},
		Organization: "acme-org",
		Project:      "platform",
		Repository:   "infra",
	}, got)
}

// TestVendorUpdateCommand_LabelsSelector proves --labels alone (no --stack) resolves through
// RunE's stack-resolution branch and scopes the update to just the matching component, leaving a
// differently-labeled sibling untouched -- mirrors clean_test.go's
// TestVendorCleanCmd_LabelsFilterScopesRemoval, adapted to update's --check/--format=json result
// shape since update mutates vendor.yaml in place rather than deleting files.
func TestVendorUpdateCommand_LabelsSelector(t *testing.T) {
	resetCommandFlags(t, vendorUpdateCmd)
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "stacks"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "atmos.yaml"), []byte(
		"base_path: \".\"\nstacks:\n  base_path: stacks\n  included_paths:\n    - \"**/*.yaml\"\n  excluded_paths: []\ncomponents:\n  terraform:\n    base_path: components/terraform\n",
	), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "stacks", "dev.yaml"), []byte(
		"vars:\n  stage: dev\ncomponents:\n  terraform:\n    first:\n      metadata:\n        labels:\n          tier: \"1\"\n    second:\n      metadata:\n        labels:\n          tier: \"2\"\n",
	), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, DefaultVendorManifest), []byte(`apiVersion: atmos/v1
kind: AtmosVendorConfig
spec:
  sources:
    - component: first
      source: github.com/cloudposse/mock-first
      version: 1.0.0
      targets: ["components/terraform/first"]
    - component: second
      source: github.com/cloudposse/mock-second
      version: 1.0.0
      targets: ["components/terraform/second"]
`), 0o644))
	chdirTest(t, dir)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", ".")

	lister := &componentUpdaterLister{tags: []string{"1.0.0", "1.1.0"}}
	previous := version.DefaultLister
	version.DefaultLister = lister
	t.Cleanup(func() { version.DefaultLister = previous })

	stdout := captureVendorStdout(t)
	require.NoError(t, vendorUpdateCmd.Flags().Set("labels", "tier=1"))
	require.NoError(t, vendorUpdateCmd.Flags().Set("check", "true"))
	require.NoError(t, vendorUpdateCmd.Flags().Set("format", "json"))

	err := vendorUpdateCmd.RunE(vendorUpdateCmd, nil)
	require.NoError(t, err)

	var result updater.Result
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &result))
	require.Len(t, result.Updates, 1, "only the tier=1-labeled component must be selected")
	assert.Equal(t, "first", result.Updates[0].Component)
	assert.Equal(t, "updated", result.Status)
}

func TestVendorUpdateCommand_LabelsPull(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	cmd := &cobra.Command{Use: "update", RunE: vendorUpdateCmd.RunE}
	vendorUpdateParser.RegisterFlags(cmd)
	cmd.Flags().String("base-path", "", "")
	cmd.Flags().StringSlice("config", nil, "")
	cmd.Flags().StringSlice("config-path", nil, "")
	cmd.Flags().StringSlice("profile", nil, "")
	root := t.TempDir()
	source := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(source, "main.tf"), []byte("# selected source\n"), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "stacks"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "atmos.yaml"), []byte(`base_path: "."
stacks:
  base_path: stacks
  included_paths: ["**/*.yaml"]
  excluded_paths: []
components:
  terraform:
    base_path: components/terraform
`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "stacks", "dev.yaml"), []byte(`vars:
  stage: dev
components:
  terraform:
    first:
      metadata:
        labels:
          team: platform
    second:
      metadata:
        labels:
          team: other
`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, DefaultVendorManifest), []byte(`apiVersion: atmos/v1
kind: AtmosVendorConfig
spec:
  sources:
    - component: first
      source: '`+filepath.ToSlash(source)+`'
      targets: ["components/terraform/first"]
    - component: second
      source: '`+filepath.ToSlash(source)+`'
      targets: ["components/terraform/second"]
`), 0o644))
	chdirTest(t, root)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", ".")
	captureVendorStdout(t)
	require.NoError(t, cmd.Flags().Set("labels", "team=platform"))
	require.NoError(t, cmd.Flags().Set("pull", "true"))
	require.NoError(t, cmd.RunE(cmd, nil))
	got, err := os.ReadFile(filepath.Join(root, "components", "terraform", "first", "main.tf"))
	require.NoError(t, err)
	assert.Equal(t, "# selected source\n", string(got))
	assert.NoDirExists(t, filepath.Join(root, "components", "terraform", "second"))
}

func TestVendorCommands_ScalarLabelsPreserveSpaces(t *testing.T) {
	for _, command := range []*cobra.Command{vendorUpdateCmd, vendorVerifyCmd, vendorDiffCmd} {
		t.Run(command.Name(), func(t *testing.T) {
			viper.Reset()
			t.Cleanup(viper.Reset)
			cmd := &cobra.Command{Use: command.Use, RunE: command.RunE}
			switch command {
			case vendorUpdateCmd:
				vendorUpdateParser.RegisterFlags(cmd)
			case vendorVerifyCmd:
				vendorVerifyParser.RegisterFlags(cmd)
			case vendorDiffCmd:
				vendorDiffParser.RegisterFlags(cmd)
			}
			cmd.Flags().String("base-path", "", "")
			cmd.Flags().StringSlice("config", nil, "")
			cmd.Flags().StringSlice("config-path", nil, "")
			cmd.Flags().StringSlice("profile", nil, "")
			viper.Set(vendorLabelsViperKey, "team = platform,owner=platform engineering")
			require.NoError(t, cmd.Flags().Set("component", "vpc"))
			err := cmd.RunE(cmd, nil)
			// Valid labels reach selector conflict validation instead of failing to parse.
			require.ErrorIs(t, err, errUtils.ErrInvalidArgumentError)
			assert.NotErrorIs(t, err, errUtils.ErrInvalidFlag)
		})
	}
}

// TestVendorTargetRenderer renders a target with the template data pull uses, preferring the
// target's own version, and refuses a version-dependent target whose range no pull has locked yet.
func TestVendorTargetRenderer(t *testing.T) {
	render := vendorTargetRenderer(&schema.AtmosConfiguration{BasePath: t.TempDir()})
	src := &schema.AtmosVendorSource{
		Component: "vpc",
		Source:    "github.com/cloudposse/terraform-aws-vpc.git?ref={{ .Version }}",
		Version:   "1.2.0",
		Targets: schema.AtmosVendorTargets{
			{Path: "components/terraform/{{ .Component }}/{{ .Version }}"},
			{Path: "{{ .Component }}-{{ .Version }}", Version: "2.0.0"},
			{Path: "{{ .Missing.Field }}"},
			{Path: "{{ .Component }}/{{ .Version }}", Version: "^1.0.0"},
			{Path: `components/{{ "terraform" }}/{{ .Component }}`, Version: "^1.0.0"},
		},
	}

	got, err := render(src, 0)
	require.NoError(t, err)
	assert.Equal(t, "components/terraform/vpc/1.2.0", got)

	got, err = render(src, 1)
	require.NoError(t, err)
	assert.Equal(t, "vpc-2.0.0", got)

	_, err = render(src, 2)
	require.Error(t, err)

	// An unlocked range: a version-dependent target is refused, a version-independent one renders.
	_, err = render(src, 3)
	require.ErrorIs(t, err, errUtils.ErrVersionRangeNotLocked)

	got, err = render(src, 4)
	require.NoError(t, err)
	assert.Equal(t, "components/terraform/vpc", got)

	// An unlocked range whose target template is invalid reports the template error.
	broken := &schema.AtmosVendorSource{Component: "vpc", Targets: schema.AtmosVendorTargets{{Path: "{{ .Missing.Field }}", Version: "^1.0.0"}}}
	_, err = render(broken, 0)
	require.Error(t, err)
	assert.NotErrorIs(t, err, errUtils.ErrVersionRangeNotLocked)

	// A lock that cannot be read is reported, not treated as an unlocked range.
	dir := t.TempDir()
	unreadable := &schema.AtmosConfiguration{BasePath: dir}
	unreadable.Vendor.LockFile = filepath.Join(dir, "vendor.lock.yaml")
	require.NoError(t, os.WriteFile(unreadable.Vendor.LockFile, []byte("version: [not, a, number"), 0o600))
	_, err = vendorTargetRenderer(unreadable)(src, 3)
	require.ErrorIs(t, err, lockfile.ErrParseVendorLock)
}

// TestCheckTypeFilterLock fails a --type update on an unreadable lock, and allows a missing one.
func TestCheckTypeFilterLock(t *testing.T) {
	dir := t.TempDir()
	config := &schema.AtmosConfiguration{BasePath: dir}
	config.Vendor.LockFile = filepath.Join(dir, "vendor.lock.yaml")

	require.NoError(t, checkTypeFilterLock(config, "terraform"), "a missing lock is an empty lock")

	require.NoError(t, os.WriteFile(config.Vendor.LockFile, []byte("version: [not, a, number"), 0o600))
	require.ErrorIs(t, checkTypeFilterLock(config, "terraform"), lockfile.ErrParseVendorLock)
	require.NoError(t, checkTypeFilterLock(config, ""), "an update without --type does not read the lock")
}

// TestTypeFilterAnchor computes the anchor only for a --type update of a vendor manifest.
func TestTypeFilterAnchor(t *testing.T) {
	base := t.TempDir()
	config := &schema.AtmosConfiguration{BasePathAbsolute: base}
	manifest := filepath.Join(base, "components", "terraform", "vendor.yaml")

	anchor, err := typeFilterAnchor(config, "terraform", manifest, true)
	require.NoError(t, err)
	assert.Equal(t, "components/terraform", anchor)

	anchor, err = typeFilterAnchor(config, "", manifest, true)
	require.NoError(t, err)
	assert.Empty(t, anchor, "no type filter")

	anchor, err = typeFilterAnchor(config, "terraform", "", false)
	require.NoError(t, err)
	assert.Empty(t, anchor, "no vendor manifest")

	_, err = typeFilterAnchor(&schema.AtmosConfiguration{BasePathAbsolute: base, Edition: "not-a-date"}, "terraform", manifest, true)
	require.Error(t, err, "a malformed edition pin is reported")
}
