package auth

import (
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newPersistentFlagTree builds a fresh `auth`-like parent with a persistent
// --identity flag and two subcommands that inherit it, mirroring how the real
// `atmos auth exec` and `atmos auth env` share the `auth` command's flag. A
// fresh tree is needed because Cobra copies inherited flags into a
// subcommand's flag set only on its first ParseFlags call, and the shared
// global commands may already have been parsed by earlier tests.
func newPersistentFlagTree() (parent, first, second *cobra.Command) {
	parent = &cobra.Command{Use: "auth"}
	parent.PersistentFlags().String(IdentityFlagName, "", "identity")
	first = &cobra.Command{Use: "exec"}
	first.Flags().String("local", "", "local flag")
	second = &cobra.Command{Use: "env"}
	parent.AddCommand(first, second)
	return parent, first, second
}

// TestResetAuthCmdFlags_RestoresInheritedFlagOnFirstParse is the regression
// test for the cmd/auth test-order flake: when a test's first ParseFlags call
// on a subcommand set the parent's persistent --identity flag, the helper did
// not restore it, so later tests on sibling commands saw `--identity=false`.
func TestResetAuthCmdFlags_RestoresInheritedFlagOnFirstParse(t *testing.T) {
	parent, first, second := newPersistentFlagTree()

	t.Run("first parse sets the inherited flag", func(t *testing.T) {
		resetAuthCmdFlags(t, first)
		require.NoError(t, first.ParseFlags([]string{"--identity=false"}))
		require.Equal(t, "false", GetIdentityFromFlags(first))
	})

	flag := parent.PersistentFlags().Lookup(IdentityFlagName)
	require.NotNil(t, flag)
	assert.Empty(t, flag.Value.String(), "the parent's persistent flag value must be restored")
	assert.False(t, flag.Changed, "the parent's persistent flag must no longer be marked as set")
	assert.Empty(t, GetIdentityFromFlags(first), "the command that parsed the flag must not keep it")

	require.NoError(t, second.ParseFlags(nil))
	assert.Empty(t, GetIdentityFromFlags(second), "a sibling command must not inherit the leaked value")
}

// TestResetAuthCmdFlags_RestoresLocalAndInheritedFlagsAfterLaterParses checks
// that the restore also works once the inherited flags are already merged into
// the subcommand's flag set, and that both kinds of flags go back to the
// values they had before the test, not to their defaults.
func TestResetAuthCmdFlags_RestoresLocalAndInheritedFlagsAfterLaterParses(t *testing.T) {
	parent, first, _ := newPersistentFlagTree()
	require.NoError(t, first.ParseFlags([]string{"--identity=before", "--local=before"}))

	t.Run("later parse overrides both flags", func(t *testing.T) {
		resetAuthCmdFlags(t, first)
		require.NoError(t, first.ParseFlags([]string{"--identity=during", "--local=during"}))
		require.Equal(t, "during", GetIdentityFromFlags(first))
	})

	identity := parent.PersistentFlags().Lookup(IdentityFlagName)
	require.NotNil(t, identity)
	assert.Equal(t, "before", identity.Value.String())
	assert.True(t, identity.Changed, "a flag that was set before the test stays set")

	local := first.Flags().Lookup("local")
	require.NotNil(t, local)
	assert.Equal(t, "before", local.Value.String())
	assert.True(t, local.Changed)
}

// TestResetAuthCmdFlags_RestoresUnparsedState checks the negative path: a
// test that never parses flags leaves both the local and the inherited flag
// unset.
func TestResetAuthCmdFlags_RestoresUnparsedState(t *testing.T) {
	parent, first, _ := newPersistentFlagTree()

	t.Run("no parse", func(t *testing.T) {
		resetAuthCmdFlags(t, first)
	})

	identity := parent.PersistentFlags().Lookup(IdentityFlagName)
	require.NotNil(t, identity)
	assert.Empty(t, identity.Value.String())
	assert.False(t, identity.Changed)
	assert.False(t, first.Flags().Lookup("local").Changed)
}

// newSliceFlagTree builds a fresh parent with a persistent string-slice flag, like the root command's
// --config, and two subcommands that inherit it.
func newSliceFlagTree() (parent, first, second *cobra.Command) {
	parent = &cobra.Command{Use: "atmos"}
	parent.PersistentFlags().StringSlice("config", nil, "config files")
	first = &cobra.Command{Use: "exec"}
	second = &cobra.Command{Use: "env"}
	parent.AddCommand(first, second)
	return parent, first, second
}

// TestResetAuthCmdFlags_RestoresInheritedSliceFlags checks that restoring a slice flag does not turn
// its printed form into a value: restoring "[]" with Set would leave the list as ["[]"].
func TestResetAuthCmdFlags_RestoresInheritedSliceFlags(t *testing.T) {
	t.Run("unparsed slice stays empty", func(t *testing.T) {
		parent, first, _ := newSliceFlagTree()
		t.Run("no parse", func(t *testing.T) {
			resetAuthCmdFlags(t, first)
		})
		got, err := parent.PersistentFlags().GetStringSlice("config")
		require.NoError(t, err)
		assert.Empty(t, got)
		assert.False(t, parent.PersistentFlags().Lookup("config").Changed)
	})

	t.Run("parsed slice is restored and a sibling sees only its own value", func(t *testing.T) {
		parent, first, second := newSliceFlagTree()
		t.Run("first command parses the slice", func(t *testing.T) {
			resetAuthCmdFlags(t, first)
			require.NoError(t, first.ParseFlags([]string{"--config=a.yaml", "--config=b.yaml"}))
			got, err := first.Flags().GetStringSlice("config")
			require.NoError(t, err)
			require.Equal(t, []string{"a.yaml", "b.yaml"}, got)
		})

		got, err := parent.PersistentFlags().GetStringSlice("config")
		require.NoError(t, err)
		assert.Empty(t, got, "the parsed values must be removed")
		assert.False(t, parent.PersistentFlags().Lookup("config").Changed)

		t.Run("sibling command parses its own value", func(t *testing.T) {
			resetAuthCmdFlags(t, second)
			require.NoError(t, second.ParseFlags([]string{"--config=c.yaml"}))
			got, err := second.Flags().GetStringSlice("config")
			require.NoError(t, err)
			assert.Equal(t, []string{"c.yaml"}, got, "the sibling must not see the first command's values")
		})
	})

	t.Run("a value set before the test is kept", func(t *testing.T) {
		parent, first, _ := newSliceFlagTree()
		require.NoError(t, first.ParseFlags([]string{"--config=before.yaml"}))
		t.Run("later parse", func(t *testing.T) {
			resetAuthCmdFlags(t, first)
			require.NoError(t, first.ParseFlags([]string{"--config=during.yaml"}))
		})
		got, err := parent.PersistentFlags().GetStringSlice("config")
		require.NoError(t, err)
		assert.Equal(t, []string{"before.yaml"}, got)
		assert.True(t, parent.PersistentFlags().Lookup("config").Changed)
	})
}
