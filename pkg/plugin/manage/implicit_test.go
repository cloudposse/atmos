package manage

import (
	"testing"

	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/plugin/config"
	pluginlock "github.com/cloudposse/atmos/pkg/plugin/lock"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestFrozenComparisonRecognizesOnlyOfficialImplicitDesktop(t *testing.T) {
	file := pluginlock.New()
	entry := pluginlock.Entry{Plugin: config.DesktopName, Source: config.DesktopSource, Constraint: config.DesktopVersion}
	file.Spec.Packages[config.DesktopAlias] = entry
	require.NoError(t, pluginlock.CheckDeclarations(enabledLock(file, nil), nil))
	require.Contains(t, file.Spec.Packages, config.DesktopAlias)
	explicit := map[string]schema.PluginPackage{config.DesktopAlias: {Source: entry.Source, Version: "^2.0.0"}}
	require.ErrorIs(t, pluginlock.CheckDeclarations(enabledLock(file, explicit), explicit), errUtils.ErrPluginFrozenDrift)
	entry.Source = "oci://untrusted.example/other/plugin"
	file.Spec.Packages[config.DesktopAlias] = entry
	require.ErrorIs(t, pluginlock.CheckDeclarations(enabledLock(file, nil), nil), errUtils.ErrPluginFrozenDrift)
}
