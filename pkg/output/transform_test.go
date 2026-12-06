package output

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
)

// TestTransformOutputKeys_Collisions verifies that every key transformation that maps two outputs to the same name
// fails with ErrOutputKeyCollision naming both outputs, instead of silently keeping one value (issue #3812).
func TestTransformOutputKeys_Collisions(t *testing.T) {
	tests := []struct {
		name    string
		outputs map[string]any
		opts    FormatOptions
		// wantMsg is the full error message: both outputs, in sorted traversal order, and the shared name.
		wantMsg string
	}{
		{
			name:    "uppercase: port and PORT",
			outputs: map[string]any{"port": float64(80), "PORT": float64(443)},
			opts:    FormatOptions{Uppercase: true},
			wantMsg: `two outputs map to the same name: "PORT" and "port" both become "PORT"`,
		},
		{
			name:    "uppercase: mixed case variants",
			outputs: map[string]any{"vpc_id": "a", "Vpc_Id": "b"},
			opts:    FormatOptions{Uppercase: true},
			wantMsg: `two outputs map to the same name: "Vpc_Id" and "vpc_id" both become "VPC_ID"`,
		},
		{
			name: "flatten: nested map key and top-level output",
			outputs: map[string]any{
				"db":      map[string]any{"host": "nested.example.com"},
				"db_host": "top.example.com",
			},
			opts:    FormatOptions{Flatten: true},
			wantMsg: `two outputs map to the same name: "db.host" and "db_host" both become "db_host"`,
		},
		{
			name: "flatten: list index and top-level output",
			outputs: map[string]any{
				"hosts":   []any{"a", "b"},
				"hosts_0": "c",
			},
			opts:    FormatOptions{Flatten: true},
			wantMsg: `two outputs map to the same name: "hosts[0]" and "hosts_0" both become "hosts_0"`,
		},
		{
			name: "flatten: two nested paths",
			outputs: map[string]any{
				"a":   map[string]any{"b_c": "x"},
				"a_b": map[string]any{"c": "y"},
			},
			opts:    FormatOptions{Flatten: true},
			wantMsg: `two outputs map to the same name: "a.b_c" and "a_b.c" both become "a_b_c"`,
		},
		{
			name: "flatten then uppercase: names the original nested path",
			outputs: map[string]any{
				"db":      map[string]any{"host": "nested.example.com"},
				"DB_HOST": "top.example.com",
			},
			opts:    FormatOptions{Flatten: true, Uppercase: true},
			wantMsg: `two outputs map to the same name: "DB_HOST" and "db.host" both become "DB_HOST"`,
		},
		{
			name: "flatten with a custom separator",
			outputs: map[string]any{
				"db":       map[string]any{"host": "nested.example.com"},
				"db__host": "top.example.com",
			},
			opts:    FormatOptions{Flatten: true, FlattenSeparator: "__"},
			wantMsg: `two outputs map to the same name: "db.host" and "db__host" both become "db__host"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Run several times: the reported pair must not depend on map iteration order.
			for range 20 {
				result, err := TransformOutputKeys(tt.outputs, tt.opts)
				require.Error(t, err)
				assert.True(t, errors.Is(err, errUtils.ErrOutputKeyCollision), "got %v", err)
				assert.Equal(t, tt.wantMsg, err.Error())
				assert.Nil(t, result)
			}
		})
	}
}

// TestTransformOutputKeys_NoCollision verifies that distinct names pass through every transformation unchanged.
func TestTransformOutputKeys_NoCollision(t *testing.T) {
	outputs := map[string]any{
		"db":      map[string]any{"host": "h", "port": float64(5432)},
		"hosts":   []any{"a", map[string]any{"name": "b"}},
		"vpc_id":  "vpc-123",
		"empty":   map[string]any{},
		"nothing": nil,
	}

	t.Run("no transformation returns the outputs as-is", func(t *testing.T) {
		result, err := TransformOutputKeys(outputs, FormatOptions{})
		require.NoError(t, err)
		assert.Equal(t, outputs, result)
	})

	t.Run("flatten", func(t *testing.T) {
		result, err := TransformOutputKeys(outputs, FormatOptions{Flatten: true})
		require.NoError(t, err)
		assert.Equal(t, map[string]any{
			"db_host":      "h",
			"db_port":      float64(5432),
			"hosts_0":      "a",
			"hosts_1_name": "b",
			"vpc_id":       "vpc-123",
			"nothing":      nil,
		}, result)
	})

	t.Run("flatten and uppercase", func(t *testing.T) {
		result, err := TransformOutputKeys(outputs, FormatOptions{Flatten: true, Uppercase: true})
		require.NoError(t, err)
		assert.Equal(t, map[string]any{
			"DB_HOST":      "h",
			"DB_PORT":      float64(5432),
			"HOSTS_0":      "a",
			"HOSTS_1_NAME": "b",
			"VPC_ID":       "vpc-123",
			"NOTHING":      nil,
		}, result)
	})

	t.Run("a custom separator avoids a default-separator collision", func(t *testing.T) {
		result, err := TransformOutputKeys(map[string]any{
			"db":      map[string]any{"host": "nested"},
			"db_host": "top",
		}, FormatOptions{Flatten: true, FlattenSeparator: "__"})
		require.NoError(t, err)
		assert.Equal(t, map[string]any{"db__host": "nested", "db_host": "top"}, result)
	})
}

// TestTransformOutputKeys_DoesNotMutateInput verifies that the transformations build new maps in both directions:
// the input is unchanged after the call, and changing the input afterwards does not change the result.
func TestTransformOutputKeys_DoesNotMutateInput(t *testing.T) {
	outputs := map[string]any{"db": map[string]any{"host": "h"}, "port": float64(80)}

	result, err := TransformOutputKeys(outputs, FormatOptions{Flatten: true, Uppercase: true})
	require.NoError(t, err)

	// Result -> input isolation.
	result["PORT"] = float64(1)
	assert.Equal(t, float64(80), outputs["port"])
	assert.Equal(t, map[string]any{"host": "h"}, outputs["db"])
	assert.NotContains(t, outputs, "DB_HOST")

	// Input -> result isolation.
	outputs["port"] = float64(2)
	outputs["db"].(map[string]any)["host"] = "changed"
	assert.Equal(t, "h", result["DB_HOST"])
}

// TestTransformOutputKeys_ErrorHasHintsAndContext verifies the collision error explains the problem and how to fix it.
func TestTransformOutputKeys_ErrorHasHintsAndContext(t *testing.T) {
	_, err := TransformOutputKeys(map[string]any{"port": 1, "PORT": 2}, FormatOptions{Uppercase: true})
	require.Error(t, err)

	formatted := errUtils.Format(err, errUtils.DefaultFormatterConfig())
	assert.Contains(t, formatted, `--uppercase maps the outputs "PORT" and "port" to the same name "PORT"`)
	assert.Contains(t, formatted, "Rename one of the outputs")
	assert.Contains(t, formatted, "Run without --uppercase")
}

// TestFormatOutputsWithOptions_KeyCollisionFailsForEveryFormat verifies that a collision fails before any format
// writes output, so a partial env file or $GITHUB_OUTPUT is never produced.
func TestFormatOutputsWithOptions_KeyCollisionFailsForEveryFormat(t *testing.T) {
	outputs := map[string]any{
		"db":      map[string]any{"host": "nested.example.com"},
		"db_host": "top.example.com",
	}
	for _, format := range []Format{
		FormatJSON, FormatYAML, FormatHCL, FormatEnv, FormatDotenv, FormatBash,
		FormatCSV, FormatTSV, FormatGitHub, FormatTable,
	} {
		t.Run(string(format), func(t *testing.T) {
			formatted, err := FormatOutputsWithOptions(outputs, format, FormatOptions{Flatten: true})
			require.ErrorIs(t, err, errUtils.ErrOutputKeyCollision)
			assert.Empty(t, formatted)
		})
	}

	t.Run("uppercase", func(t *testing.T) {
		formatted, err := FormatOutputsWithOptions(map[string]any{"port": 1, "PORT": 2}, FormatEnv, FormatOptions{Uppercase: true})
		require.ErrorIs(t, err, errUtils.ErrOutputKeyCollision)
		assert.Empty(t, formatted)
	})
}

// TestFlattenMap_CollisionKeepsFirstInSortedOrder verifies that FlattenMap, which has no error return, keeps a
// deterministic value on a collision instead of one chosen by map iteration order.
func TestFlattenMap_CollisionKeepsFirstInSortedOrder(t *testing.T) {
	m := map[string]any{
		"db":      map[string]any{"host": "nested"},
		"db_host": "top",
	}
	for range 20 {
		result := FlattenMap(m, "", "_")
		assert.Equal(t, map[string]any{"db_host": "nested"}, result)
	}

	// With a prefix, the prefix is part of every flattened key.
	assert.Equal(t, map[string]any{"p_db_host": "nested"}, FlattenMap(m, "p", "_"))
}
