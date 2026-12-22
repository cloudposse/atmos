package config

import (
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
)

func TestValidateLoadedConfig_CICommentsBehavior(t *testing.T) {
	t.Run("unknown behavior fails at load", func(t *testing.T) {
		atmosConfig := &schema.AtmosConfiguration{CI: schema.CIConfig{Comments: schema.CICommentsConfig{Behavior: "upsret"}}}
		err := validateLoadedConfig(viper.New(), atmosConfig)
		require.ErrorIs(t, err, schema.ErrInvalidCICommentsBehavior)
	})

	t.Run("supported behavior loads", func(t *testing.T) {
		atmosConfig := &schema.AtmosConfiguration{CI: schema.CIConfig{Comments: schema.CICommentsConfig{Behavior: "create"}}}
		require.NoError(t, validateLoadedConfig(viper.New(), atmosConfig))
	})

	t.Run("unset behavior loads", func(t *testing.T) {
		require.NoError(t, validateLoadedConfig(viper.New(), &schema.AtmosConfiguration{}))
	})
}
