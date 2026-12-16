package exec

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/schema"
)

// TestValidateComponent_ValidationsRunInNameOrder verifies the settings.validation entries run
// in name order, so the first reported failure is the same on every run.
func TestValidateComponent_ValidationsRunInNameOrder(t *testing.T) {
	validations := map[string]any{}
	for _, name := range []string{"e-check", "c-check", "a-check", "d-check", "b-check"} {
		validations[name] = map[string]any{"schema_type": "jsonschema", "schema_path": name + ".json"}
	}
	componentSection := map[string]any{"settings": map[string]any{"validation": validations}}
	atmosConfig := &schema.AtmosConfiguration{BasePath: t.TempDir()}

	for range 25 {
		_, err := ValidateComponent(atmosConfig, "vpc", componentSection, "", "", nil, 0)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "a-check.json", "the first validation by name must fail first")
	}
}

// TestValidateComponent_DisabledValidationSkipped verifies a disabled validation is not run.
func TestValidateComponent_DisabledValidationSkipped(t *testing.T) {
	componentSection := map[string]any{"settings": map[string]any{"validation": map[string]any{
		"a-check": map[string]any{"schema_type": "jsonschema", "schema_path": "missing.json", "disabled": true},
	}}}
	ok, err := ValidateComponent(&schema.AtmosConfiguration{BasePath: t.TempDir()}, "vpc", componentSection, "", "", nil, 0)
	require.NoError(t, err)
	assert.True(t, ok)
}

func TestProcessValidateComponentStacks(t *testing.T) {
	notFound := func(componentType string) error {
		return fmt.Errorf("%w: component not found as %s", errUtils.ErrInvalidComponent, componentType)
	}
	errDenied := errors.New("denied by policy")

	t.Run("falls through to the type that defines the component", func(t *testing.T) {
		var tried []string
		info, err := processValidateComponentStacks(nil, &schema.ConfigAndStacksInfo{}, func(info schema.ConfigAndStacksInfo) (schema.ConfigAndStacksInfo, error) {
			tried = append(tried, info.ComponentType)
			if info.ComponentType == cfg.HelmfileComponentType {
				return info, nil
			}
			return info, notFound(info.ComponentType)
		})
		require.NoError(t, err)
		assert.Equal(t, cfg.HelmfileComponentType, info.ComponentType)
		assert.Equal(t, []string{cfg.TerraformComponentType, cfg.HelmfileComponentType}, tried)
	})

	t.Run("a non not-found error stops the lookup", func(t *testing.T) {
		var tried []string
		_, err := processValidateComponentStacks(nil, &schema.ConfigAndStacksInfo{}, func(info schema.ConfigAndStacksInfo) (schema.ConfigAndStacksInfo, error) {
			tried = append(tried, info.ComponentType)
			return info, errDenied
		})
		require.ErrorIs(t, err, errDenied)
		assert.Equal(t, []string{cfg.TerraformComponentType}, tried, "other types must not be tried after a real failure")
	})

	t.Run("an identity error under one type does not block another type", func(t *testing.T) {
		var tried []string
		info, err := processValidateComponentStacks(nil, &schema.ConfigAndStacksInfo{ComponentFromArg: "echo-server"}, func(info schema.ConfigAndStacksInfo) (schema.ConfigAndStacksInfo, error) {
			tried = append(tried, info.ComponentType)
			if info.ComponentType == cfg.HelmfileComponentType {
				return info, nil
			}
			return schema.ConfigAndStacksInfo{}, fmt.Errorf("%w: stage from a script", errUtils.ErrStarlarkStackIdentity)
		})
		require.NoError(t, err)
		assert.Equal(t, cfg.HelmfileComponentType, info.ComponentType)
		assert.Equal(t, "echo-server", info.ComponentFromArg, "each type starts from the caller's info, not a failed attempt's result")
		assert.Equal(t, []string{cfg.TerraformComponentType, cfg.HelmfileComponentType}, tried)
	})

	t.Run("an identity error is returned when no type finds the component", func(t *testing.T) {
		_, err := processValidateComponentStacks(nil, &schema.ConfigAndStacksInfo{}, func(info schema.ConfigAndStacksInfo) (schema.ConfigAndStacksInfo, error) {
			if info.ComponentType == cfg.TerraformComponentType {
				return info, fmt.Errorf("%w: stage from a script", errUtils.ErrStarlarkStackIdentity)
			}
			return info, notFound(info.ComponentType)
		})
		require.ErrorIs(t, err, errUtils.ErrStarlarkStackIdentity, "the identity error explains the miss better than not found")
	})

	t.Run("not found under every type returns the last not-found error", func(t *testing.T) {
		var tried []string
		_, err := processValidateComponentStacks(nil, &schema.ConfigAndStacksInfo{}, func(info schema.ConfigAndStacksInfo) (schema.ConfigAndStacksInfo, error) {
			tried = append(tried, info.ComponentType)
			return info, notFound(info.ComponentType)
		})
		require.ErrorIs(t, err, errUtils.ErrInvalidComponent)
		assert.Contains(t, err.Error(), cfg.CloudFormationComponentType)
		assert.Equal(t, validateComponentTypes, tried)
		assert.Equal(t, cfg.TerraformComponentType, tried[0])
		assert.Equal(t, cfg.CloudFormationComponentType, tried[len(tried)-1])
	})
}

// TestProcessComponentConfig_PhysicalStackMissesAreInvalidComponent verifies that a physical
// stack manifest lacking the component type section or the component entry reports
// ErrInvalidComponent, so `validate component` can fall back to the next component type.
func TestProcessComponentConfig_PhysicalStackMissesAreInvalidComponent(t *testing.T) {
	stacksMap := map[string]any{
		"deploy/dev": map[string]any{
			"components": map[string]any{
				"helmfile": map[string]any{"echo-server": map[string]any{}},
			},
		},
	}
	atmosConfig := &schema.AtmosConfiguration{}

	t.Run("missing component type section", func(t *testing.T) {
		info := &schema.ConfigAndStacksInfo{}
		err := processComponentConfig(atmosConfig, info, "deploy/dev", stacksMap, nil, cfg.TerraformComponentType, "echo-server", nil)
		require.ErrorIs(t, err, errUtils.ErrInvalidComponent)
	})

	t.Run("missing component entry", func(t *testing.T) {
		info := &schema.ConfigAndStacksInfo{}
		err := processComponentConfig(atmosConfig, info, "deploy/dev", stacksMap, nil, cfg.HelmfileComponentType, "missing", nil)
		require.ErrorIs(t, err, errUtils.ErrInvalidComponent)
	})

	t.Run("a missing stack is not an invalid component", func(t *testing.T) {
		info := &schema.ConfigAndStacksInfo{}
		err := processComponentConfig(atmosConfig, info, "deploy/prod", stacksMap, nil, cfg.TerraformComponentType, "echo-server", nil)
		require.Error(t, err)
		assert.NotErrorIs(t, err, errUtils.ErrInvalidComponent)
	})
}
