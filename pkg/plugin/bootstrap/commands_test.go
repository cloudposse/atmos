package bootstrap

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/plugin/install"
)

func TestInstalledCommandShortcutReadsOnlyMetadata(t *testing.T) {
	atmos, requests := automaticFixture(t)
	dir := t.TempDir()
	declareLocal(atmos, "fixture", dir)
	source := strings.ReplaceAll(automaticManifest, "PLATFORM", install.CurrentPlatform())
	path := filepath.Join(dir, "plugin.yaml")
	require.NoError(t, os.WriteFile(path, []byte(source), 0o600))
	shortcuts, err := CommandShortcuts(t.Context(), atmos)
	require.NoError(t, err)
	require.Equal(t, []CommandShortcut{{Alias: "fixture", Name: "about", Description: "Static automatic-install fixture"}}, shortcuts)
	require.Zero(t, requests.Load())

	source = strings.Replace(source, "{description:", "{shortcut: false, description:", 1)
	require.NoError(t, os.WriteFile(path, []byte(source), 0o600))
	shortcuts, err = CommandShortcuts(t.Context(), atmos)
	require.NoError(t, err)
	require.Empty(t, shortcuts)
}

func TestCommandEnvironmentRequiresNamedGrants(t *testing.T) {
	t.Setenv("APPROVED", "allowed")
	t.Setenv("PRIVATE", "private")
	t.Setenv("EMPTY", "")
	env, err := commandEnvironment([]string{"APPROVED", "EMPTY"})
	require.NoError(t, err)
	require.Equal(t, map[string]string{"APPROVED": "allowed", "EMPTY": ""}, env)
	process, err := commandProcessEnvironment([]any{"APPROVED", "PRIVATE"}, env)
	require.NoError(t, err)
	require.Equal(t, []string{"APPROVED=allowed"}, process)
	_, err = commandEnvironment([]string{"*"})
	require.ErrorIs(t, err, errUtils.ErrPluginInvalidConfig)
	for _, invalid := range []any{"APPROVED", []any{"*"}, []any{true}} {
		_, err = commandProcessEnvironment(invalid, env)
		require.ErrorIs(t, err, errUtils.ErrPluginInvalidConfig)
	}
}
