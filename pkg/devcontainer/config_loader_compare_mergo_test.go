//go:build compare_mergo
// +build compare_mergo

// Package devcontainer provides cross-validation tests that compare mergeSpecMaps, which
// uses the native deep merge from pkg/merge, against the dario.cat/mergo based merge it
// used before. These tests are opt-in (behind the "compare_mergo" build tag) and are NOT
// run in CI.
//
// To run locally (requires dario.cat/mergo v1.0.2):
//
//	go test -tags compare_mergo ./pkg/devcontainer/ -run CompareMergo -count=1 -v
//
// The purpose of these tests is to document where the spec list merge MATCHES the previous
// mergo-based result and where it intentionally DIVERGES (defined contract).
// If they fail, it means either:
//   - A regression in the native implementation (unintentional divergence), or
//   - An expected divergence that should be explicitly annotated as "defined contract".
//
// mergo version used for cross-validation: dario.cat/mergo v1.0.2 (go.mod).
package devcontainer

import (
	"testing"
	"time"

	dmergo "dario.cat/mergo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	u "github.com/cloudposse/atmos/pkg/utils"
)

// mergeSpecMapsWithMergo is the reference for the cross-validation. It does what
// mergeSpecMaps did before it moved to the native deep merge: a shallow copy of the first
// map, mergo.Merge with override for the remaining maps, then consolidateIndexedKeys.
func mergeSpecMapsWithMergo(t *testing.T, maps []map[string]any) map[string]any {
	t.Helper()
	require.NotEmpty(t, maps, "the reference needs at least one map")

	result := make(map[string]any)
	for k, v := range maps[0] {
		result[k] = v
	}
	for i := 1; i < len(maps); i++ {
		require.NoError(t, dmergo.Merge(&result, maps[i], dmergo.WithOverride),
			"mergo.Merge failed (baseline construction must succeed)")
	}

	return consolidateIndexedKeys(result)
}

// TestCompareMergo_SpecListsMatch validates that mergeSpecMaps returns the same result as
// the previous mergo-based merge for spec lists as they are decoded from YAML.
func TestCompareMergo_SpecListsMatch(t *testing.T) {
	// Each case builds fresh inputs per side, because the mergo reference writes into
	// the nested maps of its inputs.
	for _, tc := range []struct {
		name   string
		inputs func() []map[string]any
	}{
		{
			name: "single map",
			inputs: func() []map[string]any {
				return []map[string]any{
					{"image": "alpine:latest", "containerenv": map[string]any{"A": "1"}, "runargs": []any{"--init"}},
				}
			},
		},
		{
			name: "nested maps merge per key at every level",
			inputs: func() []map[string]any {
				return []map[string]any{
					{
						"customizations": map[string]any{
							"vscode": map[string]any{
								"settings":   map[string]any{"editor.tabsize": 4, "terminal.shell": "/bin/sh"},
								"extensions": []any{"golang.go"},
							},
						},
					},
					{
						"customizations": map[string]any{
							"vscode": map[string]any{
								"settings": map[string]any{"terminal.shell": "/bin/bash", "editor.zoom": 1.5},
							},
						},
					},
				}
			},
		},
		{
			name: "three maps are applied left to right",
			inputs: func() []map[string]any {
				return []map[string]any{
					{"name": "base", "containerenv": map[string]any{"STAGE": "dev"}},
					{"init": true, "containerenv": map[string]any{"STAGE": "staging", "REGION": "us-east-1"}},
					{"init": false, "containerenv": map[string]any{"REGION": "us-west-2", "DEBUG": "1"}},
				}
			},
		},
		{
			name: "slices are replaced as a whole, also slices of maps and nested slices",
			inputs: func() []map[string]any {
				return []map[string]any{
					{
						"forwardports": []any{8080, 3000, 5432},
						"mounts":       []any{map[string]any{"type": "bind", "source": "/host"}},
						"build":        map[string]any{"context": ".", "cachefrom": []any{"a", "b"}},
					},
					{
						"forwardports": []any{9090},
						"mounts":       []any{map[string]any{"target": "/data"}},
						"build":        map[string]any{"cachefrom": []any{"c"}},
					},
				}
			},
		},
		{
			name: "type mismatch, the later value replaces the earlier one",
			inputs: func() []map[string]any {
				return []map[string]any{
					{
						"a": "scalar", "b": map[string]any{"k": 1}, "c": map[string]any{"k": 1},
						"d": []any{1}, "e": "8080", "f": 1,
						"nested": map[string]any{"a": "scalar", "b": map[string]any{"k": 1}, "d": []any{1}},
					},
					{
						"a": map[string]any{"k": 2}, "b": "scalar", "c": []any{2},
						"d": map[string]any{"k": 2}, "e": 8080, "f": true,
						"nested": map[string]any{"a": []any{2}, "b": 2.5, "d": "scalar"},
					},
				}
			},
		},
		{
			name: "empty and zero values override earlier values",
			inputs: func() []map[string]any {
				return []map[string]any{
					{
						"s": "value", "i": 7, "b": true, "f": 1.5, "n": "value",
						"l": []any{1, 2}, "m": map[string]any{"a": 1}, "ms": "value",
						"nested": map[string]any{"s": "value", "l": []any{1}, "m": map[string]any{"a": 1}, "n": 1},
					},
					{
						"s": "", "i": 0, "b": false, "f": 0.0, "n": nil,
						"l": []any{}, "m": map[string]any{}, "ms": map[string]any{},
						"nested": map[string]any{"s": "", "l": []any{}, "m": map[string]any{}, "n": nil},
					},
				}
			},
		},
		{
			name: "non-empty values override earlier empty values",
			inputs: func() []map[string]any {
				return []map[string]any{
					{"image": "", "shmsize": 0, "init": false, "remoteuser": nil, "containerenv": map[string]any{}, "runargs": []any{}},
					{"image": "alpine:latest", "shmsize": 64, "init": true, "remoteuser": "vscode", "containerenv": map[string]any{"A": "1"}, "runargs": []any{"--init"}},
				}
			},
		},
		{
			name: "nil and empty list items contribute nothing",
			inputs: func() []map[string]any {
				return []map[string]any{nil, {"image": "alpine:latest"}, {}, nil, {"init": true}}
			},
		},
		{
			name: "only nil and empty list items",
			inputs: func() []map[string]any {
				return []map[string]any{nil, {}}
			},
		},
		{
			name: "indexed keys are merged per index and then consolidated",
			inputs: func() []map[string]any {
				return []map[string]any{
					{"image": "alpine:latest", "forwardports": []any{"raw"}, "forwardports[0]": 8080, "forwardports[1]": 3000},
					{"forwardports[0]": 9090, "build": map[string]any{"cachefrom[0]": "a"}},
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mergoResult := mergeSpecMapsWithMergo(t, tc.inputs())

			nativeResult, err := mergeSpecMaps(tc.inputs(), "test")
			require.NoError(t, err)

			assert.Equal(t, mergoResult, nativeResult,
				"native result must match mergo for case %q", tc.name)
		})
	}
}

// TestCompareMergo_SpecListDivergences documents the cases where mergeSpecMaps intentionally
// differs from the previous mergo-based merge. Each case is the defined contract of the
// native deep merge, it is not a result that has to match mergo.
func TestCompareMergo_SpecListDivergences(t *testing.T) {
	t.Run("defined contract: the inputs are not modified (mergo wrote into the first map)", func(t *testing.T) {
		newInputs := func() []map[string]any {
			return []map[string]any{
				{"containerenv": map[string]any{"A": "1"}},
				{"containerenv": map[string]any{"A": "2", "B": "3"}},
			}
		}

		mergoInputs := newInputs()
		mergoResult := mergeSpecMapsWithMergo(t, mergoInputs)
		nativeInputs := newInputs()
		nativeResult, err := mergeSpecMaps(nativeInputs, "test")
		require.NoError(t, err)

		// The merged result is the same on both sides.
		assert.Equal(t, mergoResult, nativeResult)
		// mergo merged the later map into the nested map of the first input.
		assert.Equal(t, map[string]any{"containerenv": map[string]any{"A": "2", "B": "3"}}, mergoInputs[0])
		// The native merge leaves the inputs as they were.
		assert.Equal(t, newInputs(), nativeInputs)
	})

	t.Run("defined contract: the result does not share nested values with the inputs (mergo shared them)", func(t *testing.T) {
		newInputs := func() []map[string]any {
			return []map[string]any{
				{"build": map[string]any{"context": "."}},
				{"runargs": []any{"--init"}},
			}
		}

		mergoInputs := newInputs()
		mergoResult := mergeSpecMapsWithMergo(t, mergoInputs)
		mergoResult["build"].(map[string]any)["changed"] = true
		mergoResult["runargs"].([]any)[0] = "changed"
		assert.Equal(t, []map[string]any{
			{"build": map[string]any{"context": ".", "changed": true}},
			{"runargs": []any{"changed"}},
		}, mergoInputs)

		nativeInputs := newInputs()
		nativeResult, err := mergeSpecMaps(nativeInputs, "test")
		require.NoError(t, err)
		nativeResult["build"].(map[string]any)["changed"] = true
		nativeResult["runargs"].([]any)[0] = "changed"
		assert.Equal(t, newInputs(), nativeInputs)
	})

	t.Run("defined contract: a list tagged with !append is appended (mergo kept the tag wrapper as a map)", func(t *testing.T) {
		newInputs := func() []map[string]any {
			return []map[string]any{
				{"runargs": []any{"--init"}},
				{"runargs": u.WrapWithAppendTag([]any{"--rm"})},
			}
		}

		// With mergo the wrapper map replaced the list, so the key was no longer a list.
		assert.Equal(t, map[string]any{
			"runargs": map[string]any{u.AppendTagMetadataKey: []any{"--rm"}},
		}, mergeSpecMapsWithMergo(t, newInputs()))

		// The native merge resolves the wrapper the same way as for stack manifests.
		nativeResult, err := mergeSpecMaps(newInputs(), "test")
		require.NoError(t, err)
		assert.Equal(t, map[string]any{"runargs": []any{"--init", "--rm"}}, nativeResult)
	})

	t.Run("defined contract: a struct value is normalized to a map (mergo kept the struct)", func(t *testing.T) {
		// YAML decodes an unquoted timestamp into time.Time. The devcontainer spec has no
		// field that reads such a value, so this does not change a loaded configuration.
		timestamp := time.Date(2024, time.January, 2, 3, 4, 5, 0, time.UTC)
		newInputs := func() []map[string]any {
			return []map[string]any{
				{"image": "alpine:latest"},
				{"created": timestamp},
			}
		}

		assert.Equal(t, map[string]any{"image": "alpine:latest", "created": timestamp},
			mergeSpecMapsWithMergo(t, newInputs()))

		// time.Time has no exported fields, so the normalized map is empty.
		nativeResult, err := mergeSpecMaps(newInputs(), "test")
		require.NoError(t, err)
		assert.Equal(t, map[string]any{"image": "alpine:latest", "created": map[string]any{}}, nativeResult)
	})
}
