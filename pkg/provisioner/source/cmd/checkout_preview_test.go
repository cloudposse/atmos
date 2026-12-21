package cmd

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/provisioner/source"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestCheckoutPullPreview(t *testing.T) {
	env := newDryRunEnv(t, dryRunScenario{})
	config := schema.AtmosConfiguration{BasePath: env.root, AnsibleDirAbsolutePath: filepath.Join(env.root, "ansible")}
	section := map[string]any{"atmos_component": "demo", "atmos_stack": "dev", "source": t.TempDir(), "provision": map[string]any{"workdir": map[string]any{"enabled": true}}}
	initCliConfigFunc = func(schema.ConfigAndStacksInfo, bool) (schema.AtmosConfiguration, error) { return config, nil }
	describeTypedComponentFunc = func(_, _, _ string) (map[string]any, error) { return section, nil }
	target, err := source.ResolveProvisionPath(&config, "ansible", "demo", section)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(target.Dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(target.Dir, "original"), []byte("keep"), 0o600))
	err = source.WithCheckoutLock(t.Context(), target.Dir, func(_ context.Context) error {
		return dryRunPull(&cobra.Command{}, &Config{ComponentType: "ansible", TypeLabel: "Ansible"}, "demo", "dev")
	})
	require.NoError(t, err, "preview read an in-flight owner receipt")
	require.NoDirExists(t, filepath.Join(target.Dir, ".atmos"))
}
