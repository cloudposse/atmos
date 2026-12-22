package bootstrap

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/config/homedir"
	"github.com/cloudposse/atmos/pkg/migration"
	"github.com/cloudposse/atmos/pkg/plugin/config"
	"github.com/cloudposse/atmos/pkg/plugin/extension"
	"github.com/cloudposse/atmos/pkg/plugin/lock"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestMigrationPolicyBoundaries(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	homedir.Reset()
	t.Cleanup(homedir.Reset)
	cfg := &schema.AtmosConfiguration{BasePath: t.TempDir()}
	ctx := t.Context()
	for _, path := range []string{"relative", filepath.Join(home, "absent"), t.TempDir()} {
		_, err := InspectMigrationPackage(ctx, cfg, path)
		require.Error(t, err)
	}
	policy := filepath.Join(home, ".config", "atmos", "migration.json")
	require.NoError(t, os.MkdirAll(filepath.Dir(policy), 0o700))
	require.NoError(t, os.WriteFile(policy, []byte("{"), 0o600))
	_, err := MigrationSources(ctx, cfg)
	require.ErrorIs(t, err, ErrMigrationTrust)
	_, _, err = applyPins(cfg, map[string]migrationPin{"fixture": {Path: "relative"}})
	require.ErrorIs(t, err, ErrMigrationTrust)
	cfg.Plugins.Packages = map[string]schema.PluginPackage{"fixture": {Path: t.TempDir()}}
	pin := migrationPin{Path: t.TempDir(), SHA256: strings.Repeat("1", 64), Source: "fixture"}
	_, _, err = applyPins(cfg, map[string]migrationPin{"fixture": pin})
	require.ErrorIs(t, err, ErrMigrationTrust)
	require.NoError(t, os.Remove(policy))
	require.NoError(t, os.Remove(filepath.Dir(policy)))
	require.NoError(t, os.WriteFile(filepath.Dir(policy), []byte("occupied"), 0o600))
	source := MigrationSource{}
	require.Error(t, source.writePolicy())
	_, err = migrationSelection(cfg, "uninstalled", &config.Selections{}, &lock.File{})
	require.Error(t, err)
	registry, err := Descriptors()
	require.NoError(t, err)
	_, err = migrationExports("missing", &config.Selection{Path: t.TempDir()}, registry)
	require.Error(t, err)
	require.False(t, hasMigration(nil))
}

func TestMigrationGrantAndCommandScope(t *testing.T) {
	source := MigrationSource{Source: migration.Source{Name: "fixture"}, credentialHost: "source.example", alias: "fixture", executable: "fixture", selection: config.Selection{Path: t.TempDir()}}
	require.ErrorIs(t, source.PinMigrationPackage("", "anything"), ErrMigrationTrust)
	require.ErrorIs(t, source.PinMigrationPackage("source.example", "wrong"), ErrMigrationTrust)
	_, err := source.ReadGrant(strings.NewReader("fixture"), nil)
	require.ErrorIs(t, err, ErrMigrationTrust)
	_, err = source.Discover(t.Context(), &schema.AtmosConfiguration{}, "org", "")
	require.ErrorIs(t, err, ErrMigrationTrust)
	body := []byte("fixture-only")
	require.NoError(t, os.WriteFile(filepath.Join(source.selection.Path, "fixture"), body, 0o600))
	source.pin.SHA256 = fmt.Sprintf("%x", sha256.Sum256(body))
	require.True(t, source.trusted())
	_, err = source.ReadGrant(nil, nil)
	require.ErrorIs(t, err, ErrMigrationLogin)
	for _, value := range []string{"", "first\nsecond", "a\x00b", strings.Repeat("x", 8193)} {
		_, err = source.ReadGrant(strings.NewReader(value), nil)
		require.ErrorIs(t, err, ErrMigrationLogin)
	}
	_, err = source.Discover(t.Context(), &schema.AtmosConfiguration{}, "../invalid", "")
	require.ErrorIs(t, err, migration.ErrInvalid)
	require.ErrorIs(t, source.SelectHost("other.example"), ErrMigrationTrust)
	_, err = source.commandRequest(nil, "org", "", make(chan int))
	require.Error(t, err)
	req, err := source.commandRequest(nil, "org", "fixture", map[string]string{"id": "one"})
	require.NoError(t, err)
	require.JSONEq(t, `{"id":"one"}`, req.Settings.Fields["selection"].GetStringValue())
	require.Equal(t, "source.example", req.Settings.Fields["credential_host"].GetStringValue())
	for _, host := range []any{"bad_host", 12, "bad:port"} {
		err = validateMigration(extension.Binding{Name: "fixture", Metadata: map[string]any{"description": "test", "credential_host": host}})
		require.ErrorIs(t, err, errUtils.ErrPluginInvalidConfig)
	}
}

func TestMigrationPolicyRereadBeforeInvocation(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	homedir.Reset()
	t.Cleanup(homedir.Reset)
	cfg := &schema.AtmosConfiguration{BasePath: t.TempDir()}
	s := MigrationSource{alias: "fixture", pin: migrationPin{Source: "fixture"}}
	require.ErrorIs(t, s.admit(t.Context(), cfg), ErrMigrationTrust)
	policy := filepath.Join(home, ".config", "atmos", "migration.json")
	require.NoError(t, os.MkdirAll(filepath.Dir(policy), 0o700))
	require.NoError(t, os.WriteFile(policy, []byte("invalid"), 0o600))
	require.ErrorIs(t, s.admit(t.Context(), cfg), ErrMigrationTrust)
	require.NoError(t, os.Remove(policy))
	cfg.Plugins.Packages = map[string]schema.PluginPackage{"fixture": {Path: t.TempDir()}}
	_, err := MigrationSources(t.Context(), cfg)
	require.Error(t, err)
	_, err = s.start(t.Context(), cfg)
	require.Error(t, err)
}
