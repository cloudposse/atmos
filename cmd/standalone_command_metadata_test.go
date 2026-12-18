package cmd

import (
	"bytes"
	"errors"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/flags"
	"github.com/cloudposse/atmos/pkg/script"
)

// lifecycleSpec declares a standalone program that uses every help and lifecycle field.
func lifecycleSpec() script.CommandSpec {
	return script.CommandSpec{
		Name:            "tool",
		Description:     "Deploy a component",
		LongDescription: "Deploy a component to a stack.",
		Examples:        []string{"# Deploy the VPC\natmos tool.star vpc", "atmos tool.star eks"},
		Experimental:    true,
		Deprecated:      "use atmos deploy instead",
		Flags: []flags.Flag{
			&flags.StringFlag{Name: "stack", Description: "Target stack"},
			&flags.StringFlag{Name: "environment", Description: "Old stack flag"},
			&flags.BoolFlag{Name: "dump", Description: "Dump context"},
		},
		FlagStatus: map[string]script.FlagStatus{
			"environment": {Deprecated: "use --stack instead"},
			"dump":        {Internal: true},
		},
	}
}

func TestStandaloneCommandHelpShowsLifecycle(t *testing.T) {
	var stdout bytes.Buffer
	file := &script.File{Path: "tool.star", Args: []string{"--help"}}
	input, err := standaloneCommandParser(file, &stdout, withExperimentalMode(experimentalModeDisable))(t.Context(), lifecycleSpec())
	require.NoError(t, err, "help is never refused, even when experimental programs are disabled")
	assert.True(t, input.Help)

	help := stdout.String()
	assert.Contains(t, help, "[EXPERIMENTAL]\n\nDeploy a component to a stack.")
	assert.Contains(t, help, "  # Deploy the VPC\n  atmos tool.star vpc\n\n  atmos tool.star eks")
	assert.Contains(t, help, "--stack")
	assert.NotContains(t, help, "--environment", "a deprecated flag is hidden from help")
	assert.NotContains(t, help, "--dump", "an internal flag is hidden from help")
}

func TestStandaloneCommandDeprecatedAndInternalFlagsStillWork(t *testing.T) {
	var stdout bytes.Buffer
	file := &script.File{Path: "tool.star", Args: []string{"--environment", "dev", "--dump"}}
	input, err := standaloneCommandParser(file, &stdout, withExperimentalMode(experimentalModeSilence))(t.Context(), lifecycleSpec())
	require.NoError(t, err)

	assert.Equal(t, "dev", input.Flags["environment"])
	assert.Equal(t, true, input.Flags["dump"])
	assert.Empty(t, stdout.String(), "deprecation notices stay off the program's data channel")
}

func TestStandaloneCommandExperimentalModes(t *testing.T) {
	notices := captureExperimentalNotices(t)
	t.Setenv("ATMOS_STARTUP_NOTICES_SHOWN", "")
	tests := []struct {
		mode    string
		want    error
		notices []string
	}{
		{mode: experimentalModeSilence},
		{mode: experimentalModeWarn, notices: []string{"tool"}},
		{mode: experimentalModeDisable, want: errUtils.ErrExperimentalDisabled},
		{mode: experimentalModeError, want: errUtils.ErrExperimentalRequiresIn, notices: []string{"tool"}},
	}
	for _, tc := range tests {
		t.Run(tc.mode, func(t *testing.T) {
			*notices = nil
			var stdout bytes.Buffer
			file := &script.File{Path: "tool.star"}
			_, err := standaloneCommandParser(file, &stdout, withExperimentalMode(tc.mode))(t.Context(), lifecycleSpec())
			if tc.want == nil {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, tc.want)
				var refusal *script.HostRefusal
				assert.True(t, errors.As(err, &refusal), "a refusal is the host's, reported without a traceback")
			}
			assert.Equal(t, tc.notices, *notices)
		})
	}
}

func TestStandaloneCommandNotExperimentalIgnoresMode(t *testing.T) {
	notices := captureExperimentalNotices(t)
	spec := lifecycleSpec()
	spec.Experimental = false
	var stdout bytes.Buffer
	_, err := standaloneCommandParser(&script.File{Path: "tool.star"}, &stdout, withExperimentalMode(experimentalModeDisable))(t.Context(), spec)
	require.NoError(t, err, "settings.experimental applies only to programs declared experimental")
	assert.Empty(t, *notices)

	stdout.Reset()
	_, err = standaloneCommandParser(&script.File{Path: "tool.star", Args: []string{"--help"}}, &stdout)(t.Context(), spec)
	require.NoError(t, err)
	assert.NotContains(t, stdout.String(), "[EXPERIMENTAL]")
}

func TestExperimentalCommandErrorModes(t *testing.T) {
	notices := captureExperimentalNotices(t)
	t.Setenv("ATMOS_STARTUP_NOTICES_SHOWN", "")
	tests := []struct {
		mode    string
		want    error
		notices []string
	}{
		{mode: experimentalModeSilence},
		{mode: experimentalModeWarn, notices: []string{"feature"}},
		{mode: experimentalModeDisable, want: errUtils.ErrExperimentalDisabled},
		{mode: experimentalModeError, want: errUtils.ErrExperimentalRequiresIn, notices: []string{"feature"}},
		{mode: "unknown-mode"},
	}
	for _, tc := range tests {
		t.Run(tc.mode, func(t *testing.T) {
			*notices = nil
			err := experimentalCommandError(&cobra.Command{Use: "feature"}, "feature", "feature", tc.mode)
			if tc.want == nil {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, tc.want)
			}
			assert.Equal(t, tc.notices, *notices)
		})
	}
}

// captureExperimentalNotices records experimental notices instead of printing them.
func captureExperimentalNotices(t *testing.T) *[]string {
	t.Helper()
	notices := &[]string{}
	original := writeExperimentalNotice
	writeExperimentalNotice = func(feature string) { *notices = append(*notices, feature) }
	t.Cleanup(func() { writeExperimentalNotice = original })
	return notices
}
