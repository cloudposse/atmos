package devcontainer

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
)

// The tests in this file pin how mergeSpecMaps combines the items of a list-based spec.
// They describe the defined contract of the devcontainer spec merge, so that the merge
// implementation can be replaced without changing what users get from their configuration.
// The values use the types that YAML decoding produces on this code path:
// map[string]any, []any, string, int, bool, float64 and nil.

func TestMergeSpecMaps_NestedMapsMergePerKey(t *testing.T) {
	tests := []struct {
		name     string
		maps     []map[string]any
		expected map[string]any
	}{
		{
			name: "three levels deep, later map wins per key and siblings are kept",
			maps: []map[string]any{
				{
					"customizations": map[string]any{
						"vscode": map[string]any{
							"settings": map[string]any{
								"editor.tabsize":      4,
								"editor.formatonsave": true,
								"terminal.shell":      "/bin/sh",
							},
							"extensions": []any{"golang.go"},
						},
						"codespaces": map[string]any{"openfiles": []any{"README.md"}},
					},
				},
				{
					"customizations": map[string]any{
						"vscode": map[string]any{
							"settings": map[string]any{
								"terminal.shell": "/bin/bash",
								"editor.zoom":    1.5,
							},
						},
					},
				},
			},
			expected: map[string]any{
				"customizations": map[string]any{
					"vscode": map[string]any{
						"settings": map[string]any{
							"editor.tabsize":      4,
							"editor.formatonsave": true,
							"terminal.shell":      "/bin/bash",
							"editor.zoom":         1.5,
						},
						"extensions": []any{"golang.go"},
					},
					"codespaces": map[string]any{"openfiles": []any{"README.md"}},
				},
			},
		},
		{
			name: "keys only in a later map are added at every level",
			maps: []map[string]any{
				{
					"image":        "alpine:latest",
					"containerenv": map[string]any{"A": "1"},
				},
				{
					"remoteuser":   "vscode",
					"privileged":   true,
					"containerenv": map[string]any{"B": "2"},
					"build":        map[string]any{"args": map[string]any{"GO_VERSION": "1.26"}},
				},
			},
			expected: map[string]any{
				"image":        "alpine:latest",
				"remoteuser":   "vscode",
				"privileged":   true,
				"containerenv": map[string]any{"A": "1", "B": "2"},
				"build":        map[string]any{"args": map[string]any{"GO_VERSION": "1.26"}},
			},
		},
		{
			name: "three maps, the middle map sets nested keys and the last map overrides them",
			maps: []map[string]any{
				{
					"name":         "base",
					"containerenv": map[string]any{"STAGE": "dev"},
				},
				{
					"init":         true,
					"containerenv": map[string]any{"STAGE": "staging", "REGION": "us-east-1"},
				},
				{
					"init":         false,
					"shmsize":      "1g",
					"containerenv": map[string]any{"REGION": "us-west-2", "DEBUG": "1"},
				},
			},
			expected: map[string]any{
				"name":    "base",
				"init":    false,
				"shmsize": "1g",
				"containerenv": map[string]any{
					"STAGE":  "staging",
					"REGION": "us-west-2",
					"DEBUG":  "1",
				},
			},
		},
		{
			name: "scalar values keep the Go type of the winning map",
			maps: []map[string]any{
				{"count": 1, "ratio": 1.5, "flag": "yes", "label": 10},
				{"count": 2.5, "ratio": 3, "flag": true, "label": "ten"},
			},
			expected: map[string]any{"count": 2.5, "ratio": 3, "flag": true, "label": "ten"},
		},
		{
			name: "nil and empty list items contribute nothing",
			maps: []map[string]any{
				nil,
				{"image": "alpine:latest"},
				{},
				nil,
			},
			expected: map[string]any{"image": "alpine:latest"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := mergeSpecMaps(tt.maps, "test")
			require.NoError(t, err)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestMergeSpecMaps_SlicesAreReplacedNotAppended(t *testing.T) {
	tests := []struct {
		name     string
		maps     []map[string]any
		expected map[string]any
	}{
		{
			name: "non-empty slice replaces a longer non-empty slice",
			maps: []map[string]any{
				{"forwardports": []any{8080, 3000, 5432}},
				{"forwardports": []any{9090}},
			},
			expected: map[string]any{"forwardports": []any{9090}},
		},
		{
			name: "slice nested in a map is replaced while sibling keys are merged",
			maps: []map[string]any{
				{"build": map[string]any{"context": ".", "cachefrom": []any{"a", "b"}}},
				{"build": map[string]any{"cachefrom": []any{"c"}}},
			},
			expected: map[string]any{
				"build": map[string]any{"context": ".", "cachefrom": []any{"c"}},
			},
		},
		{
			name: "slice of maps is replaced as a whole, elements are not merged by index",
			maps: []map[string]any{
				{"mounts": []any{map[string]any{"type": "bind", "source": "/host"}}},
				{"mounts": []any{map[string]any{"target": "/data"}}},
			},
			expected: map[string]any{
				"mounts": []any{map[string]any{"target": "/data"}},
			},
		},
		{
			name: "three maps, the last slice wins",
			maps: []map[string]any{
				{"runargs": []any{"--init"}},
				{"runargs": []any{"--privileged", "--rm"}},
				{"runargs": []any{"--network=host"}},
			},
			expected: map[string]any{"runargs": []any{"--network=host"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := mergeSpecMaps(tt.maps, "test")
			require.NoError(t, err)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestMergeSpecMaps_TypeMismatchLaterValueReplacesEarlier(t *testing.T) {
	tests := []struct {
		name    string
		earlier any
		later   any
	}{
		{name: "map over scalar", earlier: "alpine:latest", later: map[string]any{"dockerfile": "Dockerfile"}},
		{name: "scalar over map", earlier: map[string]any{"dockerfile": "Dockerfile"}, later: "alpine:latest"},
		{name: "slice over map", earlier: map[string]any{"a": 1}, later: []any{8080, "3000"}},
		{name: "map over slice", earlier: []any{8080, "3000"}, later: map[string]any{"a": 1}},
		{name: "slice over scalar", earlier: "8080", later: []any{8080}},
		{name: "scalar over slice", earlier: []any{8080}, later: 8080},
		{name: "int over string", earlier: "8080", later: 8080},
		{name: "bool over int", earlier: 1, later: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// The mismatch is checked both at the top level and inside a nested map.
			result, err := mergeSpecMaps([]map[string]any{
				{"key": tt.earlier, "nested": map[string]any{"key": tt.earlier, "sibling": "kept"}},
				{"key": tt.later, "nested": map[string]any{"key": tt.later}},
			}, "test")
			require.NoError(t, err)
			assert.Equal(t, map[string]any{
				"key":    tt.later,
				"nested": map[string]any{"key": tt.later, "sibling": "kept"},
			}, result)
		})
	}
}

func TestMergeSpecMaps_EmptyAndZeroValuesInLaterMap(t *testing.T) {
	earlierValues := []struct {
		name  string
		value func() any
	}{
		{name: "string", value: func() any { return "value" }},
		{name: "int", value: func() any { return 7 }},
		{name: "bool", value: func() any { return true }},
		{name: "float64", value: func() any { return 1.5 }},
		{name: "slice", value: func() any { return []any{1, 2} }},
		{name: "map", value: func() any { return map[string]any{"a": 1} }},
	}
	laterValues := []struct {
		name  string
		value func() any
	}{
		{name: "empty string", value: func() any { return "" }},
		{name: "zero int", value: func() any { return 0 }},
		{name: "false", value: func() any { return false }},
		{name: "zero float64", value: func() any { return 0.0 }},
		{name: "nil", value: func() any { return nil }},
		{name: "empty slice", value: func() any { return []any{} }},
		{name: "empty map", value: func() any { return map[string]any{} }},
	}

	for _, earlier := range earlierValues {
		for _, later := range laterValues {
			t.Run(fmt.Sprintf("%s over %s", later.name, earlier.name), func(t *testing.T) {
				// Every empty or zero value in a later map overrides the earlier value.
				// The single exception is an empty map over a non-empty map: merging
				// an empty map adds nothing, so the earlier map is kept.
				expected := later.value()
				if earlier.name == "map" && later.name == "empty map" {
					expected = earlier.value()
				}

				result, err := mergeSpecMaps([]map[string]any{
					{"key": earlier.value(), "nested": map[string]any{"key": earlier.value(), "sibling": "kept"}},
					{"key": later.value(), "nested": map[string]any{"key": later.value()}},
				}, "test")
				require.NoError(t, err)

				// A nil override keeps the key present with a nil value, it does not delete it.
				require.Contains(t, result, "key")
				assert.Equal(t, map[string]any{
					"key":    expected,
					"nested": map[string]any{"key": expected, "sibling": "kept"},
				}, result)
			})
		}
	}
}

func TestMergeSpecMaps_NonEmptyValuesOverrideEarlierEmptyValues(t *testing.T) {
	result, err := mergeSpecMaps([]map[string]any{
		{
			"image":        "",
			"shmsize":      0,
			"init":         false,
			"remoteuser":   nil,
			"containerenv": map[string]any{},
			"runargs":      []any{},
		},
		{
			"image":        "alpine:latest",
			"shmsize":      64,
			"init":         true,
			"remoteuser":   "vscode",
			"containerenv": map[string]any{"A": "1"},
			"runargs":      []any{"--init"},
		},
	}, "test")
	require.NoError(t, err)
	assert.Equal(t, map[string]any{
		"image":        "alpine:latest",
		"shmsize":      64,
		"init":         true,
		"remoteuser":   "vscode",
		"containerenv": map[string]any{"A": "1"},
		"runargs":      []any{"--init"},
	}, result)
}

func TestMergeSpecMaps_EmptyListReturnsInvalidConfigError(t *testing.T) {
	tests := []struct {
		name string
		maps []map[string]any
	}{
		{name: "nil list", maps: nil},
		{name: "empty list", maps: []map[string]any{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := mergeSpecMaps(tt.maps, "test")
			require.ErrorIs(t, err, errUtils.ErrInvalidDevcontainerConfig)
			assert.Nil(t, result)
		})
	}
}

func TestMergeSpecMaps_ConsolidatesIndexedKeysAfterMerging(t *testing.T) {
	tests := []struct {
		name     string
		maps     []map[string]any
		expected map[string]any
	}{
		{
			name: "indexed keys from a later map replace the raw list of an earlier map",
			maps: []map[string]any{
				{"image": "alpine:latest", "forwardports": []any{"!random 8080 8099"}},
				{"forwardports[1]": 3000, "forwardports[0]": 8080},
			},
			expected: map[string]any{
				"image":        "alpine:latest",
				"forwardports": []any{8080, 3000},
			},
		},
		{
			name: "indexed keys are merged per index before they are consolidated",
			maps: []map[string]any{
				{"forwardports[0]": 8080, "forwardports[1]": 3000},
				{"forwardports[0]": 9090},
			},
			expected: map[string]any{"forwardports": []any{9090, 3000}},
		},
		{
			name: "a single map is consolidated too",
			maps: []map[string]any{
				{"mounts": []any{"raw"}, "mounts[1]": "second", "mounts[0]": "first"},
			},
			expected: map[string]any{"mounts": []any{"first", "second"}},
		},
		{
			name: "only top-level keys are consolidated, nested indexed keys stay as they are",
			maps: []map[string]any{
				{"build": map[string]any{"cachefrom[0]": "a"}},
				{"build": map[string]any{"cachefrom[1]": "b"}},
			},
			expected: map[string]any{
				"build": map[string]any{"cachefrom[0]": "a", "cachefrom[1]": "b"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := mergeSpecMaps(tt.maps, "test")
			require.NoError(t, err)
			assert.Equal(t, tt.expected, result)
		})
	}
}

// TestMergeSpecMaps_TopLevelIsolation verifies that the returned map is a new top-level
// map: the top-level entries of the input maps are not changed by the call, and later
// top-level changes on either side do not reach the other side.
func TestMergeSpecMaps_TopLevelIsolation(t *testing.T) {
	first := map[string]any{"image": "alpine:latest", "name": "base"}
	second := map[string]any{"image": "ubuntu:22.04", "remoteuser": "vscode"}

	result, err := mergeSpecMaps([]map[string]any{first, second}, "test")
	require.NoError(t, err)
	require.Equal(t, map[string]any{
		"image":      "ubuntu:22.04",
		"name":       "base",
		"remoteuser": "vscode",
	}, result)

	// The call itself does not change the top level of the inputs.
	assert.Equal(t, map[string]any{"image": "alpine:latest", "name": "base"}, first)
	assert.Equal(t, map[string]any{"image": "ubuntu:22.04", "remoteuser": "vscode"}, second)

	// Result to inputs: top-level changes of the result do not reach the inputs.
	result["image"] = "changed-in-result"
	result["added-in-result"] = true
	assert.Equal(t, map[string]any{"image": "alpine:latest", "name": "base"}, first)
	assert.Equal(t, map[string]any{"image": "ubuntu:22.04", "remoteuser": "vscode"}, second)

	// Inputs to result: top-level changes of the inputs do not reach the result.
	first["name"] = "changed-in-first"
	second["remoteuser"] = "changed-in-second"
	second["added-in-second"] = true
	assert.Equal(t, map[string]any{
		"image":           "changed-in-result",
		"added-in-result": true,
		"name":            "base",
		"remoteuser":      "vscode",
	}, result)

	// A single map is copied at the top level as well.
	single := map[string]any{"image": "alpine:latest"}
	singleResult, err := mergeSpecMaps([]map[string]any{single}, "test")
	require.NoError(t, err)
	singleResult["added-in-result"] = true
	assert.Equal(t, map[string]any{"image": "alpine:latest"}, single)
}

// The tests below pin the isolation of nested values. Full isolation is the defined
// contract of the native deep merge in pkg/merge, which deep-copies every value it takes
// from an input: the call does not change the inputs, changes of the result do not reach
// the inputs, and changes of the inputs do not reach the result.
// The previous mergo-based code did not have this property. It started from a shallow copy
// of the first map, so it wrote into the nested maps of the caller (the first list item,
// and a nested map first introduced by a middle item), and the result shared nested maps
// and slices with the inputs. The callers pass maps taken from the loaded configuration,
// so that code changed the loaded configuration on every load.

func TestMergeSpecMaps_MergeDoesNotModifyNestedValuesOfInputs(t *testing.T) {
	t.Run("nested maps of the first map do not receive the keys of later maps", func(t *testing.T) {
		first := map[string]any{
			"containerenv": map[string]any{
				"A":    "1",
				"deep": map[string]any{"x": 1},
			},
			"runargs": []any{"--init", "--rm"},
		}
		second := map[string]any{
			"containerenv": map[string]any{
				"A":    "2",
				"B":    "3",
				"deep": map[string]any{"y": 2},
			},
			"runargs": []any{"--network=host"},
		}

		result, err := mergeSpecMaps([]map[string]any{first, second}, "test")
		require.NoError(t, err)
		require.Equal(t, map[string]any{
			"containerenv": map[string]any{
				"A":    "2",
				"B":    "3",
				"deep": map[string]any{"x": 1, "y": 2},
			},
			"runargs": []any{"--network=host"},
		}, result)

		// Both inputs were only read, at every nested level.
		assert.Equal(t, map[string]any{
			"containerenv": map[string]any{
				"A":    "1",
				"deep": map[string]any{"x": 1},
			},
			"runargs": []any{"--init", "--rm"},
		}, first)
		assert.Equal(t, map[string]any{
			"containerenv": map[string]any{
				"A":    "2",
				"B":    "3",
				"deep": map[string]any{"y": 2},
			},
			"runargs": []any{"--network=host"},
		}, second)
	})

	t.Run("a nested map first set by a middle map does not receive the keys of the last map", func(t *testing.T) {
		first := map[string]any{"image": "alpine:latest"}
		middle := map[string]any{"containerenv": map[string]any{"A": "1"}}
		last := map[string]any{"containerenv": map[string]any{"A": "2", "B": "3"}}

		result, err := mergeSpecMaps([]map[string]any{first, middle, last}, "test")
		require.NoError(t, err)
		require.Equal(t, map[string]any{
			"image":        "alpine:latest",
			"containerenv": map[string]any{"A": "2", "B": "3"},
		}, result)

		assert.Equal(t, map[string]any{"image": "alpine:latest"}, first)
		assert.Equal(t, map[string]any{"containerenv": map[string]any{"A": "1"}}, middle)
		assert.Equal(t, map[string]any{"containerenv": map[string]any{"A": "2", "B": "3"}}, last)
	})
}

func TestMergeSpecMaps_NestedValuesAreIsolatedFromInputs(t *testing.T) {
	newInputs := func() (map[string]any, map[string]any) {
		first := map[string]any{
			"containerenv": map[string]any{"A": "1"},
			"build":        map[string]any{"context": "."},
			"runargs":      []any{"--init", "--rm"},
			"mounts":       []any{map[string]any{"type": "bind"}},
		}
		second := map[string]any{
			"containerenv": map[string]any{"B": "2"},
			"features":     map[string]any{"git": "latest"},
			"forwardports": []any{8080, 3000},
		}
		return first, second
	}
	merged := func() map[string]any {
		return map[string]any{
			"containerenv": map[string]any{"A": "1", "B": "2"},
			"build":        map[string]any{"context": "."},
			"runargs":      []any{"--init", "--rm"},
			"mounts":       []any{map[string]any{"type": "bind"}},
			"features":     map[string]any{"git": "latest"},
			"forwardports": []any{8080, 3000},
		}
	}

	t.Run("changing nested values of the result does not change the inputs", func(t *testing.T) {
		first, second := newInputs()
		result, err := mergeSpecMaps([]map[string]any{first, second}, "test")
		require.NoError(t, err)
		require.Equal(t, merged(), result)

		result["containerenv"].(map[string]any)["R"] = "result"
		result["build"].(map[string]any)["R"] = "result"
		result["features"].(map[string]any)["R"] = "result"
		result["runargs"].([]any)[0] = "result"
		result["forwardports"].([]any)[0] = "result"
		result["mounts"].([]any)[0].(map[string]any)["R"] = "result"

		expectedFirst, expectedSecond := newInputs()
		assert.Equal(t, expectedFirst, first)
		assert.Equal(t, expectedSecond, second)
	})

	t.Run("changing nested values of the inputs does not change the result", func(t *testing.T) {
		first, second := newInputs()
		result, err := mergeSpecMaps([]map[string]any{first, second}, "test")
		require.NoError(t, err)

		first["containerenv"].(map[string]any)["F"] = "first"
		first["build"].(map[string]any)["F"] = "first"
		first["runargs"].([]any)[1] = "first"
		first["mounts"].([]any)[0].(map[string]any)["F"] = "first"
		second["containerenv"].(map[string]any)["S"] = "second"
		second["features"].(map[string]any)["S"] = "second"
		second["forwardports"].([]any)[1] = "second"

		assert.Equal(t, merged(), result)
	})

	t.Run("a single map is isolated in both directions too", func(t *testing.T) {
		single := map[string]any{
			"containerenv": map[string]any{"A": "1"},
			"runargs":      []any{"--init", "--rm"},
		}
		result, err := mergeSpecMaps([]map[string]any{single}, "test")
		require.NoError(t, err)

		result["containerenv"].(map[string]any)["R"] = "result"
		result["runargs"].([]any)[0] = "result"
		assert.Equal(t, map[string]any{
			"containerenv": map[string]any{"A": "1"},
			"runargs":      []any{"--init", "--rm"},
		}, single)

		single["containerenv"].(map[string]any)["S"] = "single"
		single["runargs"].([]any)[1] = "single"
		assert.Equal(t, map[string]any{
			"containerenv": map[string]any{"A": "1", "R": "result"},
			"runargs":      []any{"result", "--rm"},
		}, result)
	})
}
