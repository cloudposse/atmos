package cmd

import (
	"errors"
	"runtime"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/schema"
)

// Compile-time sentinels for the schema fields these tests exercise.
var (
	_ = schema.Command{LongDescription: "", Examples: nil, Experimental: false, Deprecated: ""}
	_ = schema.CommandFlag{Internal: false, Deprecated: "", Env: ""}
)

// registerMetadataTestCommands registers the given custom commands on RootCmd and returns
// RootCmd's subcommand with the given name.
func registerMetadataTestCommands(t *testing.T, commands []schema.Command, name string) *cobra.Command {
	t.Helper()
	testDir := "../tests/fixtures/scenarios/atmos-auth-mock"
	t.Setenv("ATMOS_CLI_CONFIG_PATH", testDir)
	t.Setenv("ATMOS_BASE_PATH", testDir)

	_ = NewTestKit(t)

	atmosConfig, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{}, false)
	require.NoError(t, err)

	atmosConfig.Commands = commands
	require.NoError(t, processCustomCommands(atmosConfig, atmosConfig.Commands, RootCmd))

	found := findSubcommand(RootCmd, name)
	require.NotNil(t, found, "%s command should be registered", name)
	return found
}

func TestCustomCommand_HelpAndLifecycleMetadata(t *testing.T) {
	commands := []schema.Command{
		{
			Name:            "md-deploy",
			Description:     "Deploy a component",
			LongDescription: "Deploy a component to a stack.\n\nRuns plan, then apply.",
			Examples: []string{
				"# Deploy the VPC to dev.\natmos md-deploy vpc -s dev",
				"  ",
				"atmos md-deploy eks -s prod\n",
			},
			Experimental: true,
			Deprecated:   "use `atmos deploy` instead",
			Steps:        schema.Tasks{{Type: "shell", Command: "true"}},
			Commands: []schema.Command{
				{Name: "md-sub", Description: "Subcommand", Steps: schema.Tasks{{Type: "shell", Command: "true"}}},
			},
		},
	}
	deployCmd := registerMetadataTestCommands(t, commands, "md-deploy")

	assert.Equal(t, "Deploy a component", deployCmd.Short)
	assert.Equal(t, "Deploy a component to a stack.\n\nRuns plan, then apply.", deployCmd.Long)
	assert.Equal(t, "# Deploy the VPC to dev.\natmos md-deploy vpc -s dev\n\natmos md-deploy eks -s prod", deployCmd.Example)
	assert.Empty(t, deployCmd.Deprecated, "Cobra's Deprecated would print the notice to stdout")
	assert.Equal(t, "use `atmos deploy` instead", deployCmd.Annotations[annotationDeprecated])
	assert.False(t, deployCmd.IsAvailableCommand(), "a deprecated command must be excluded from help listings")

	assert.True(t, isExperimentalCommand(deployCmd), "experimental: true must set the experimental annotation")
	assert.Equal(t, "md-deploy", findExperimentalParent(deployCmd))

	subCmd := findSubcommand(deployCmd, "md-sub")
	require.NotNil(t, subCmd)
	assert.False(t, isExperimentalCommand(subCmd), "the annotation belongs to the parent only")
	assert.Equal(t, "md-deploy", findExperimentalParent(subCmd), "subcommands inherit experimental status from the parent")
}

func TestCustomCommand_MetadataDefaults(t *testing.T) {
	commands := []schema.Command{
		{
			Name:        "md-plain",
			Description: "Plain command",
			Steps:       schema.Tasks{{Type: "shell", Command: "true"}},
		},
	}
	plainCmd := registerMetadataTestCommands(t, commands, "md-plain")

	assert.Equal(t, "Plain command", plainCmd.Long, "help falls back to description without long_description")
	assert.Empty(t, plainCmd.Example)
	assert.Empty(t, plainCmd.Annotations[annotationDeprecated])
	assert.True(t, plainCmd.IsAvailableCommand())
	assert.False(t, isExperimentalCommand(plainCmd))
	assert.Empty(t, findExperimentalParent(plainCmd))
}

func TestCustomCommand_FlagInternalAndDeprecated(t *testing.T) {
	commands := []schema.Command{
		{
			Name:  "md-flags",
			Steps: schema.Tasks{{Type: "shell", Command: "true"}},
			Flags: []schema.CommandFlag{
				{Name: "debug-dump", Type: "bool", Internal: true},
				{Name: "env-name", Deprecated: "use --stack instead"},
				{Name: "region"},
			},
		},
	}
	flagsCmd := registerMetadataTestCommands(t, commands, "md-flags")

	debugDump := flagsCmd.PersistentFlags().Lookup("debug-dump")
	require.NotNil(t, debugDump)
	assert.True(t, debugDump.Hidden, "internal: true must hide the flag")
	assert.Empty(t, debugDump.Deprecated)

	envName := flagsCmd.PersistentFlags().Lookup("env-name")
	require.NotNil(t, envName)
	assert.Empty(t, envName.Deprecated, "pflag's Deprecated would print the notice itself")
	assert.True(t, envName.Hidden, "a deprecated flag is excluded from help")

	region := flagsCmd.PersistentFlags().Lookup("region")
	require.NotNil(t, region)
	assert.False(t, region.Hidden)
	assert.Empty(t, region.Deprecated)

	// The deprecated flag keeps working.
	require.NoError(t, flagsCmd.PersistentFlags().Set("env-name", "dev"))
	value, err := flagsCmd.PersistentFlags().GetString("env-name")
	require.NoError(t, err)
	assert.Equal(t, "dev", value)
}

func TestInvalidCustomCommandStub_KeepsMetadata(t *testing.T) {
	cause := errors.New("bad step")
	stub := newInvalidCustomCommandStub(&schema.Command{
		Name:            "md-stub",
		Description:     "Short",
		LongDescription: "Long body",
		Examples:        []string{"atmos md-stub"},
		Experimental:    true,
	}, cause)

	assert.Equal(t, "Long body", stub.Long)
	assert.Equal(t, "atmos md-stub", stub.Example)
	assert.True(t, isExperimentalCommand(stub))
	assert.True(t, isCustomCommand(stub), "the custom command annotation must survive")
	assert.ErrorIs(t, stub.RunE(stub, nil), cause)
}

func TestCustomCommand_FlagEnvironment(t *testing.T) {
	commands := []schema.Command{
		{
			Name:  "md-env",
			Steps: schema.Tasks{{Type: "shell", Command: "true"}},
			Flags: []schema.CommandFlag{
				{Name: "stack", Required: true, Env: "MD_ENV_STACK"},
				{Name: "dump", Type: "bool", Internal: true, Env: "MD_ENV_DUMP"},
				{Name: "count", Type: "int", Default: 1, Env: "MD_ENV_COUNT"},
				{Name: "region", Default: "east"},
			},
		},
	}
	envCmd := registerMetadataTestCommands(t, commands, "md-env")

	assert.Contains(t, envCmd.PersistentFlags().Lookup("stack").Usage, "[env: MD_ENV_STACK]", "help names the variable")
	assert.NotContains(t, envCmd.PersistentFlags().Lookup("region").Usage, "[env:")

	reset := func() {
		resetCustomFlags(envCmd)
	}

	t.Run("env supplies unset flags and satisfies required", func(t *testing.T) {
		reset()
		t.Setenv("MD_ENV_STACK", "from-env")
		t.Setenv("MD_ENV_DUMP", "true")
		t.Setenv("MD_ENV_COUNT", "010")
		require.NoError(t, envCmd.ParseFlags(nil))
		fromEnv, err := applyCustomFlagEnvironment(envCmd)
		require.NoError(t, err)
		assert.Equal(t, map[string]string{"stack": "MD_ENV_STACK", "dump": "MD_ENV_DUMP", "count": "MD_ENV_COUNT"}, fromEnv)
		require.NoError(t, envCmd.ValidateRequiredFlags(), "an env value satisfies required")

		assert.Equal(t, "from-env", envCmd.Flag("stack").Value.String())
		assert.Equal(t, "true", envCmd.Flag("dump").Value.String(), "an internal flag still reads its env value")
		assert.Equal(t, "10", envCmd.Flag("count").Value.String(), "int env values are read as base 10")
		assert.Equal(t, "east", envCmd.Flag("region").Value.String(), "a flag without env keeps its default")
	})

	t.Run("command line wins over env", func(t *testing.T) {
		reset()
		t.Setenv("MD_ENV_STACK", "from-env")
		require.NoError(t, envCmd.ParseFlags([]string{"--stack", "from-cli"}))
		fromEnv, err := applyCustomFlagEnvironment(envCmd)
		require.NoError(t, err)
		assert.Empty(t, fromEnv["stack"])
		assert.Equal(t, "from-cli", envCmd.Flag("stack").Value.String())
	})

	t.Run("empty env counts as unset", func(t *testing.T) {
		reset()
		t.Setenv("MD_ENV_STACK", "")
		require.NoError(t, envCmd.ParseFlags(nil))
		_, err := applyCustomFlagEnvironment(envCmd)
		require.NoError(t, err)
		assert.False(t, envCmd.Flag("stack").Changed)
		assert.Error(t, envCmd.ValidateRequiredFlags(), "a required flag with an empty env value is still missing")
	})

	t.Run("malformed env value is rejected", func(t *testing.T) {
		reset()
		t.Setenv("MD_ENV_STACK", "ok")
		t.Setenv("MD_ENV_DUMP", "maybe")
		require.NoError(t, envCmd.ParseFlags(nil))
		_, err := applyCustomFlagEnvironment(envCmd)
		require.ErrorIs(t, err, errUtils.ErrInvalidFlagValue)
		assert.Contains(t, err.Error(), "invalid value for flag")
	})
}

// resetCustomFlags returns every flag of cmd to its default and unset state between subtests.
func resetCustomFlags(cmd *cobra.Command) {
	cmd.PersistentFlags().VisitAll(func(f *pflag.Flag) {
		_ = f.Value.Set(f.DefValue)
		f.Changed = false
	})
}

func TestCustomCommand_InheritedFlagEnvironment(t *testing.T) {
	commands := []schema.Command{{
		Name: "md-parent",
		Flags: []schema.CommandFlag{
			{Name: "region", Required: true, Env: "MD_PARENT_REGION", Values: []string{"east", "west"}},
			{Name: "zone", Env: "MD_PARENT_ZONE", Deprecated: "use --region instead"},
		},
		Commands: []schema.Command{{Name: "md-child", Steps: schema.Tasks{{Type: "shell", Command: "true"}}}},
	}}
	parent := registerMetadataTestCommands(t, commands, "md-parent")
	child := findSubcommand(parent, "md-child")
	require.NotNil(t, child)
	resetCustomFlags(parent)

	t.Setenv("MD_PARENT_REGION", "west")
	t.Setenv("MD_PARENT_ZONE", "a")
	require.NoError(t, child.ParseFlags(nil))

	fromEnv, err := applyCustomFlagEnvironment(child)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"region": "MD_PARENT_REGION", "zone": "MD_PARENT_ZONE"}, fromEnv)
	assert.Equal(t, "west", child.Flag("region").Value.String(), "a child applies its parent's env bindings")
	require.NoError(t, child.ValidateRequiredFlags(), "the parent's required flag is satisfied by its env value on the child path")

	if runtime.GOOS != "windows" {
		stderr := captureUIStderr(t, func() { warnDeprecatedCustomInputs(child, fromEnv) })
		assert.Contains(t, stderr, "Flag --zone (set by MD_PARENT_ZONE) has been deprecated, use --region instead")
	}

	resetCustomFlags(parent)
	t.Setenv("MD_PARENT_REGION", "north")
	require.NoError(t, child.ParseFlags(nil))
	_, err = applyCustomFlagEnvironment(child)
	require.ErrorIs(t, err, errUtils.ErrInvalidFlagValue, "the parent's values still apply")
}
