package exec

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

// TestExecuteForComponent_ComponentLocalsWithoutStackLocals verifies that component-level
// locals are returned when the stack itself defines no locals.
func TestExecuteForComponent_ComponentLocalsWithoutStackLocals(t *testing.T) {
	noStackLocals := func(_ *schema.AtmosConfiguration, filterByStack string) (map[string]any, error) {
		return nil, fmt.Errorf("%w: %s", errUtils.ErrStackHasNoLocals, filterByStack)
	}

	t.Run("component locals are returned", func(t *testing.T) {
		d := &describeLocalsExec{
			executeDescribeComponent: func(*ExecuteDescribeComponentParams) (map[string]any, error) {
				return map[string]any{
					"component_type": "terraform",
					"locals":         map[string]any{"name": "vpc-main"},
				}, nil
			},
			executeDescribeLocals: noStackLocals,
		}

		result, err := d.executeForComponent(&schema.AtmosConfiguration{}, &DescribeLocalsArgs{Component: "vpc", FilterByStack: "dev"})
		require.NoError(t, err)
		assert.Equal(t, map[string]any{
			"components": map[string]any{
				"terraform": map[string]any{
					"vpc": map[string]any{"locals": map[string]any{"name": "vpc-main"}},
				},
			},
		}, result)
	})

	t.Run("no stack or component locals still reports the stack has no locals", func(t *testing.T) {
		d := &describeLocalsExec{
			executeDescribeComponent: func(*ExecuteDescribeComponentParams) (map[string]any, error) {
				return map[string]any{"component_type": "terraform"}, nil
			},
			executeDescribeLocals: noStackLocals,
		}

		_, err := d.executeForComponent(&schema.AtmosConfiguration{}, &DescribeLocalsArgs{Component: "vpc", FilterByStack: "dev"})
		require.ErrorIs(t, err, errUtils.ErrStackHasNoLocals)
	})

	t.Run("other stack errors are still returned", func(t *testing.T) {
		d := &describeLocalsExec{
			executeDescribeComponent: func(*ExecuteDescribeComponentParams) (map[string]any, error) {
				return map[string]any{
					"component_type": "terraform",
					"locals":         map[string]any{"name": "vpc-main"},
				}, nil
			},
			executeDescribeLocals: func(_ *schema.AtmosConfiguration, filterByStack string) (map[string]any, error) {
				return nil, fmt.Errorf("%w: %s", errUtils.ErrStackNotFound, filterByStack)
			},
		}

		_, err := d.executeForComponent(&schema.AtmosConfiguration{}, &DescribeLocalsArgs{Component: "vpc", FilterByStack: "dev"})
		require.ErrorIs(t, err, errUtils.ErrStackNotFound)
	})
}
