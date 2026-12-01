package cmd

import (
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

func deprecationTestCommands() []schema.Command {
	return []schema.Command{{
		Name:       "dep-old",
		Deprecated: "use atmos deploy instead",
		Steps:      schema.Tasks{{Type: "shell", Command: "true"}},
		Flags: []schema.CommandFlag{
			{Name: "stack"},
			{Name: "environment", Deprecated: "use --stack instead", Env: "DEP_OLD_ENV"},
		},
	}}
}

func TestCustomCommandDeprecationNoticesGoToUIStream(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Skipping on Windows: pipe/stderr capture interacts poorly with background goroutines")
	}
	commands := deprecationTestCommands()
	cmd := registerMetadataTestCommands(t, commands, "dep-old")

	tests := []struct {
		name    string
		args    []string
		env     string
		want    []string
		notWant []string
	}{
		{
			name: "command only", args: nil,
			want:    []string{`Command "dep-old" is deprecated, use atmos deploy instead`},
			notWant: []string{"Flag --environment"},
		},
		{
			name: "flag on the command line", args: []string{"--environment", "dev"},
			want: []string{"Flag --environment has been deprecated, use --stack instead"},
		},
		{
			name: "flag through env", env: "dev",
			want: []string{"Flag --environment (set by DEP_OLD_ENV) has been deprecated, use --stack instead"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("DEP_OLD_ENV", tc.env)
			resetCustomFlags(cmd)
			require.NoError(t, cmd.ParseFlags(tc.args))
			stderr := captureUIStderr(t, func() {
				fromEnv, err := applyCustomFlagEnvironment(cmd, &commands[0])
				require.NoError(t, err)
				warnDeprecatedCustomInputs(cmd, &commands[0], fromEnv)
			})
			for _, want := range tc.want {
				assert.Contains(t, stderr, want)
			}
			for _, notWant := range tc.notWant {
				assert.NotContains(t, stderr, notWant)
			}
		})
	}
}

func TestCustomFlagEnvironmentValueOutsideValuesNamesVariable(t *testing.T) {
	commands := []schema.Command{{
		Name:  "env-values",
		Steps: schema.Tasks{{Type: "shell", Command: "true"}},
		Flags: []schema.CommandFlag{{Name: "tier", Values: []string{"web", "api"}, Env: "ENV_VALUES_TIER"}},
	}}
	cmd := registerMetadataTestCommands(t, commands, "env-values")
	resetCustomFlags(cmd)
	t.Setenv("ENV_VALUES_TIER", "db")
	require.NoError(t, cmd.ParseFlags(nil))

	_, err := applyCustomFlagEnvironment(cmd, &commands[0])
	require.ErrorIs(t, err, errUtils.ErrInvalidFlagValue)
	assert.Contains(t, errUtils.Format(err, errUtils.DefaultFormatterConfig()), "ENV_VALUES_TIER")
	assert.False(t, cmd.Flag("tier").Changed, "a rejected env value is not applied")
}
