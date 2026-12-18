package terraform

import (
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cfg "github.com/cloudposse/atmos/pkg/config"
)

// TestNewPlanDiffInfo_ForwardsCLIIdentityOverDefault is the CLI path that
// TestTerraformPlanDiff_AuthenticatesBeforeProcessingStacks skips. That test
// passes Identity: "ci" straight into TerraformPlanDiff. Here the default
// identity is dev (Viper/env), and --identity=ci must replace it before
// authentication. An empty identity is what makes auth fall back to dev.
func TestNewPlanDiffInfo_ForwardsCLIIdentityOverDefault(t *testing.T) {
	opts := &TerraformRunOptions{ProcessTemplates: true, ProcessFunctions: true}

	t.Run("flag overrides default dev", func(t *testing.T) {
		withPlanDiffIdentityFlag(t, "ci")
		v := viper.New()
		v.Set(cfg.IdentityFlagName, "dev")

		info := newPlanDiffInfo(planDiffCmd, v, "example", "prod", "orig.plan", "", opts)

		assert.Equal(t, "ci", info.Identity)
		assert.Equal(t, []string{"--orig=orig.plan"}, info.AdditionalArgsAndFlags)
	})

	t.Run("environment selects ci when the flag is omitted", func(t *testing.T) {
		clearPlanDiffIdentityFlag(t)
		v := viper.New()
		v.Set(cfg.IdentityFlagName, "ci")

		info := newPlanDiffInfo(planDiffCmd, v, "example", "prod", "orig.plan", "new.plan", opts)

		assert.Equal(t, "ci", info.Identity)
		assert.Equal(t, []string{"--orig=orig.plan", "--new=new.plan"}, info.AdditionalArgsAndFlags)
	})

	t.Run("unset identity stays empty so auth uses the configured default", func(t *testing.T) {
		clearPlanDiffIdentityFlag(t)
		info := newPlanDiffInfo(planDiffCmd, viper.New(), "example", "prod", "orig.plan", "", opts)
		assert.Empty(t, info.Identity)
	})
}

func withPlanDiffIdentityFlag(t *testing.T, value string) {
	t.Helper()
	flag := terraformCmd.PersistentFlags().Lookup(cfg.IdentityFlagName)
	require.NotNil(t, flag)
	previous := flag.Value.String()
	changed := flag.Changed
	t.Cleanup(func() {
		require.NoError(t, flag.Value.Set(previous))
		flag.Changed = changed
	})
	require.NoError(t, terraformCmd.PersistentFlags().Set(cfg.IdentityFlagName, value))
}

func clearPlanDiffIdentityFlag(t *testing.T) {
	t.Helper()
	flag := terraformCmd.PersistentFlags().Lookup(cfg.IdentityFlagName)
	require.NotNil(t, flag)
	previous := flag.Value.String()
	changed := flag.Changed
	t.Cleanup(func() {
		require.NoError(t, flag.Value.Set(previous))
		flag.Changed = changed
	})
	require.NoError(t, flag.Value.Set(""))
	flag.Changed = false
}
