package bootstrap

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/plugin/config"
	"github.com/cloudposse/atmos/pkg/plugin/extension"
	"github.com/cloudposse/atmos/pkg/plugin/install"
	pluginlock "github.com/cloudposse/atmos/pkg/plugin/lock"
	pluginv1 "github.com/cloudposse/atmos/pkg/plugin/proto/atmos/plugin/v1"
	"github.com/cloudposse/atmos/pkg/schema"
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

func TestTerminalGrantMatchesOnlyTheSelectedVerb(t *testing.T) {
	metadata := map[string]any{"terminal_subcommand": "shell", "terminal_value_flags": []any{"-n", "--namespace", "--context"}}
	for _, args := range [][]string{{"shell", "message"}, {"--context", "east", "-n", "one", "shell", "message"}, {"--namespace=one", "shell"}, {"-none", "shell"}} {
		require.True(t, requestsTerminal(metadata, args), args)
	}
	for _, args := range [][]string{{"exec", "message", "--", "shell"}, {"--namespace", "shell", "logs"}, {"--", "shell"}, {"--unknown", "shell"}, {"-n"}, {}} {
		require.False(t, requestsTerminal(metadata, args), args)
	}
}

func TestExplicitCallerIdentityLeavesProjectDefaultsIntact(t *testing.T) {
	defaults := map[string]any{"identity": "reader", "namespace": "team"}
	meta := map[string]any{"caller_identity_setting": "identity"}
	configured, err := commandSettings(defaults, meta, "")
	require.NoError(t, err)
	require.Equal(t, defaults, configured)
	unbound, err := commandSettings(defaults, nil, "writer")
	require.NoError(t, err)
	require.Equal(t, defaults, unbound)
	disabled, err := commandSettings(defaults, meta, "false")
	require.NoError(t, err)
	require.Equal(t, map[string]any{"namespace": "team"}, disabled)
	_, err = commandSettings(defaults, meta, "__SELECT__")
	require.ErrorIs(t, err, errUtils.ErrInvalidArguments)
	overridden, err := commandSettings(defaults, meta, "writer")
	require.NoError(t, err)
	require.Equal(t, "writer", overridden["identity"])
	require.Equal(t, "reader", defaults["identity"])
}

func TestInteractiveArgumentsGrantOnlyDeclaredVerbs(t *testing.T) {
	meta := map[string]any{"instance_flag": "--instance", "prompt_subcommands": []any{"reconcile", "exec"}, "terminal_value_flags": []any{"--namespace"}}
	require.True(t, requestsTerminal(meta, []string{"--instance", "alias", "reconcile"}))
	require.True(t, requestsTerminal(meta, []string{"--instance=alias", "reconcile"}))
	require.True(t, requestsTerminal(meta, []string{"--interactive=true", "--namespace", "team", "reconcile"}))
	for _, args := range [][]string{{"logs"}, {"get"}, {"--interactive=false", "reconcile"}, {"--namespace", "exec", "get"}, {"--", "reconcile"}} {
		require.False(t, requestsTerminal(meta, args))
	}
}

func TestInstanceSelectionRequiresSamePackageAndArtifact(t *testing.T) {
	release := schema.PluginPackage{Source: "oci://registry.example.org/operator"}
	first := extension.Activation{Package: "cloudposse/operator", Executable: "/cache/sha/bin", Description: &pluginv1.DescribeResponse{ManifestDigest: "same"}}
	first.Name = "operator"
	other := first
	require.True(t, sameCommandSource(&release, &release, &first, &other))
	other.Package = "unrelated/operator"
	require.False(t, sameCommandSource(&release, &release, &first, &other))
	other = first
	other.Executable = "/cache/different/bin"
	require.False(t, sameCommandSource(&release, &release, &first, &other))
	other = first
	other.Name = "other"
	require.False(t, sameCommandSource(&release, &release, &first, &other))
	unrelated := schema.PluginPackage{Source: "oci://elsewhere/operator"}
	require.False(t, sameCommandSource(&release, &unrelated, &first, &first))
	meta := map[string]any{"terminal_value_flags": []any{"--context"}}
	for _, args := range [][]string{{"exec", "target", "--", "tool", "--instance", "remote"}, {"logs", "--context", "--instance"}} {
		name, err := readInstanceFlag(args, "--instance", meta)
		require.NoError(t, err)
		require.Empty(t, name)
	}
}

func TestDefaultShortcutRequiresCanonicalAliasAndSameLockedExport(t *testing.T) {
	entry := pluginlock.Entry{Plugin: "example/command", Source: "oci://example/command", IndexDigest: "digest", Version: "1", Platforms: map[string]string{"linux/amd64": "payload"}, Exports: []pluginlock.Export{{Capability: "command", Name: "command"}}}
	canonical := CommandShortcut{Alias: "command", Name: "command", instanceFlag: "--instance"}
	sibling := canonical
	sibling.Alias = "another"
	for _, tc := range []struct {
		name      string
		edit      func(*pluginlock.Entry)
		canonical bool
		want      bool
	}{
		{"same release", func(*pluginlock.Entry) {}, true, true},
		{"no default", func(*pluginlock.Entry) {}, false, false},
		{"different release", func(e *pluginlock.Entry) { e.IndexDigest = "other" }, true, false},
		{"different source", func(e *pluginlock.Entry) { e.Source = "oci://other" }, true, false},
		{"different export", func(e *pluginlock.Entry) { e.Exports = nil }, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lock := pluginlock.New()
			lock.Spec.Packages["command"] = entry
			other := entry
			tc.edit(&other)
			lock.Spec.Packages["another"] = other
			group := []CommandShortcut{sibling, canonical}
			if !tc.canonical {
				group[1].Alias = "secondary"
				lock.Spec.Packages["secondary"] = entry
			}
			got, ok := defaultShortcut(group, &config.Selections{}, lock)
			require.Equal(t, tc.want, ok)
			if ok {
				require.Equal(t, canonical, got)
			}
		})
	}
}
