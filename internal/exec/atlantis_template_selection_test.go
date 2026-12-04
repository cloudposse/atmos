package exec

import (
	"io"
	"strings"
	"testing"

	"github.com/charmbracelet/huh"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/flags"
	"github.com/cloudposse/atmos/pkg/telemetry"
)

func TestChooseAtlantisTemplate(t *testing.T) {
	originalInteractive := viper.GetBool("interactive")
	t.Cleanup(func() { viper.Set("interactive", originalInteractive) })
	originalEnv := telemetry.PreserveCIEnvVars()
	t.Cleanup(func() { telemetry.RestoreCIEnvVars(originalEnv) })
	t.Setenv("ATMOS_FORCE_TTY", "true")
	viper.Set("interactive", true)
	names := []string{"standard", "audited"}

	t.Run("select second sorted template", func(t *testing.T) {
		t.Cleanup(flags.SetFormRunnerForTest(func(form *huh.Form) error {
			return form.WithAccessible(true).WithInput(strings.NewReader("2\n")).WithOutput(io.Discard).Run()
		}))
		name, err := chooseAtlantisTemplate("config", names)
		require.NoError(t, err)
		require.Equal(t, "standard", name)
	})

	t.Run("cancel", func(t *testing.T) {
		t.Cleanup(flags.SetFormRunnerForTest(func(*huh.Form) error { return huh.ErrUserAborted }))
		name, err := chooseAtlantisTemplate("project", names)
		require.ErrorIs(t, err, errUtils.ErrUserAborted)
		require.Empty(t, name)
	})

	t.Run("CI prints available names and flag", func(t *testing.T) {
		t.Setenv("CI", "true")
		name, err := chooseAtlantisTemplate("project", names)
		require.Empty(t, name)
		require.ErrorIs(t, err, errUtils.ErrMissingInput)
		require.ErrorContains(t, err, "audited, standard")
		require.ErrorContains(t, err, "--project-template")
	})

	t.Run("noninteractive terminal", func(t *testing.T) {
		t.Setenv("ATMOS_FORCE_TTY", "false")
		t.Setenv("TERM", "dumb")
		name, err := chooseAtlantisTemplate("config", names)
		require.Empty(t, name)
		require.ErrorIs(t, err, errUtils.ErrMissingInput)
		require.ErrorContains(t, err, "--config-template")
	})

	t.Run("disabled interactivity", func(t *testing.T) {
		viper.Set("interactive", false)
		name, err := chooseAtlantisTemplate("config", names)
		require.Empty(t, name)
		require.ErrorIs(t, err, errUtils.ErrMissingInput)
		require.ErrorContains(t, err, "--config-template")
	})
}
