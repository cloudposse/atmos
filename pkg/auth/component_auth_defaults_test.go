package auth

//go:generate go run go.uber.org/mock/mockgen@v0.6.0 -source=../merge/yaml_processor.go -destination=mock_yaml_processor_test.go -package=auth

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/merge"
	"github.com/cloudposse/atmos/pkg/schema"
)

// globalAdminDefault is an atmos.yaml auth section whose `admin` identity is the default.
func globalAdminDefault() map[string]any {
	return map[string]any{"identities": map[string]any{
		"admin": map[string]any{"kind": "aws/user", "default": true},
		"dev":   map[string]any{"kind": "aws/user"},
	}}
}

// mergeWithLegacyFunctions merges a stack layer over globalAdminDefault in an edition that evaluates function
// strings, so a string that starts with a function name is deferred.
func mergeWithLegacyFunctions(t *testing.T, layer map[string]any) (map[string]any, *merge.DeferredMergeContext) {
	t.Helper()
	merged, ctx, err := MergeComponentAuth(&schema.AtmosConfiguration{Edition: "2026-01-01"}, globalAdminDefault(), []map[string]any{layer})
	require.NoError(t, err)
	return merged, ctx
}

func TestMergeComponentAuth_InheritedMarkers(t *testing.T) {
	tests := []struct {
		name  string
		layer map[string]any
		want  map[string]bool
	}{
		{name: "no stack default", layer: map[string]any{}, want: map[string]bool{"admin": true}},
		{name: "a stack layer sets the default", layer: map[string]any{"identities": map[string]any{"admin": map[string]any{"default": false}}}, want: map[string]bool{}},
		{name: "a stack layer sets the identity with a function", layer: map[string]any{"identities": map[string]any{"admin": `!template {"default":true}`}}, want: map[string]bool{"admin": true}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, ctx := mergeWithLegacyFunctions(t, tc.layer)
			assert.Equal(t, tc.want, ctx.InheritedMarkers)
		})
	}
}

func TestWatchDefaultDeclarations_ReturnsTheProcessorWhenNothingIsWatched(t *testing.T) {
	ctrl := gomock.NewController(t)
	processor := NewMockYAMLFunctionProcessor(ctrl)
	_, noFunctions := mergeWithLegacyFunctions(t, map[string]any{"identities": map[string]any{"dev": map[string]any{"default": "!template true"}}})
	_, withFunction := mergeWithLegacyFunctions(t, map[string]any{"identities": map[string]any{"admin": `!template {"default":true}`}})

	tests := []struct {
		name      string
		processor merge.YAMLFunctionProcessor
		ctx       *merge.DeferredMergeContext
	}{
		{name: "no processor", ctx: withFunction},
		{name: "no auth context", processor: processor},
		{name: "no inherited markers", processor: processor, ctx: merge.NewDeferredMergeContext()},
		{name: "no function sets a whole identity", processor: processor, ctx: noFunctions},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, declarations := WatchDefaultDeclarations(tc.processor, tc.ctx)
			assert.Equal(t, tc.processor, got)
			assert.Nil(t, declarations)
		})
	}
}

func TestWatchDefaultDeclarations_RecordsWatchedResults(t *testing.T) {
	ctrl := gomock.NewController(t)
	processor := NewMockYAMLFunctionProcessor(ctrl)
	watchedFunction := `!template {"default":true}`
	_, ctx := mergeWithLegacyFunctions(t, map[string]any{"identities": map[string]any{"admin": watchedFunction}})

	wrapped, declarations := WatchDefaultDeclarations(processor, ctx)
	require.NotNil(t, declarations)

	processor.EXPECT().ProcessYAMLFunctionString("!template other").Return("other", nil)
	got, err := wrapped.ProcessYAMLFunctionString("!template other")
	require.NoError(t, err)
	assert.Equal(t, "other", got)
	assert.Empty(t, declarations.results, "an unwatched function is not recorded")

	processor.EXPECT().ProcessYAMLFunctionString(watchedFunction).Return(nil, errUtils.ErrInvalidAuthConfig)
	_, err = wrapped.ProcessYAMLFunctionString(watchedFunction)
	require.ErrorIs(t, err, errUtils.ErrInvalidAuthConfig)
	assert.Empty(t, declarations.results, "a failed function is not recorded")

	result := map[string]any{"default": true}
	processor.EXPECT().ProcessYAMLFunctionString(watchedFunction).Return(result, nil)
	_, err = wrapped.ProcessYAMLFunctionString(watchedFunction)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{watchedFunction: result}, declarations.results)
}

// identitiesWithDefaults returns a resolved auth section in which every named identity is the default.
func identitiesWithDefaults(names ...string) map[string]any {
	identities := map[string]any{}
	for _, name := range names {
		identities[name] = map[string]any{"default": true}
	}
	return map[string]any{"identities": identities}
}

func TestClearInheritedDefaults(t *testing.T) {
	identityFunction := `!template {"default":true}`
	identitiesFunction := `!template {"ADMIN":{"default":true}}`
	_, identityCtx := mergeWithLegacyFunctions(t, map[string]any{"identities": map[string]any{
		"admin": identityFunction, "dev": map[string]any{"default": "!template true"},
	}})
	_, identitiesCtx := mergeWithLegacyFunctions(t, map[string]any{"identities": identitiesFunction})

	tests := []struct {
		name         string
		ctx          *merge.DeferredMergeContext
		results      map[string]any
		wantAdmin    any
		noDeclarator bool
	}{
		{name: "a whole-identity function declares the default", ctx: identityCtx, results: map[string]any{identityFunction: map[string]any{"default": true}}, wantAdmin: true},
		{name: "a whole-identity function declares no default", ctx: identityCtx, results: map[string]any{identityFunction: map[string]any{"kind": "aws/user"}}, wantAdmin: false},
		{name: "a whole-identity function returns no map", ctx: identityCtx, results: map[string]any{identityFunction: "text"}, wantAdmin: false},
		{name: "an identities function declares the default in another spelling", ctx: identitiesCtx, results: map[string]any{identitiesFunction: map[string]any{"ADMIN": map[string]any{"default": true}}}, wantAdmin: true},
		{name: "an identities function declares another identity", ctx: identitiesCtx, results: map[string]any{identitiesFunction: map[string]any{"dev": map[string]any{"default": true}, "ADMIN": "x"}}, wantAdmin: false},
		{name: "no recorded results", ctx: identityCtx, noDeclarator: true, wantAdmin: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var declarations *DefaultDeclarations
			if !tc.noDeclarator {
				declarations = &DefaultDeclarations{results: tc.results}
			}
			section := identitiesWithDefaults("admin", "dev")
			ClearInheritedDefaults(tc.ctx, section, declarations)
			identities := section["identities"].(map[string]any)
			assert.Equal(t, true, identities["dev"].(map[string]any)["default"])
			assert.Equal(t, tc.wantAdmin, identities["admin"].(map[string]any)["default"])
		})
	}

	t.Run("no auth contribution is a no-op", func(t *testing.T) {
		section := identitiesWithDefaults("admin", "dev")
		ClearInheritedDefaults(nil, section, nil)
		ClearInheritedDefaults(merge.NewDeferredMergeContext(), section, nil)
		identities := section["identities"].(map[string]any)
		assert.Equal(t, true, identities["admin"].(map[string]any)["default"])
	})

	t.Run("an inherited default alone is kept", func(t *testing.T) {
		section := identitiesWithDefaults("admin")
		ClearInheritedDefaults(identityCtx, section, nil)
		assert.Equal(t, true, section["identities"].(map[string]any)["admin"].(map[string]any)["default"])
	})
}

func TestMergeComponentAuth_InvalidListMergeStrategy(t *testing.T) {
	config := &schema.AtmosConfiguration{Settings: schema.AtmosSettings{ListMergeStrategy: "bogus"}}
	layer := map[string]any{"identities": map[string]any{"admin": map[string]any{"tags": []any{"x"}}}}
	_, _, err := MergeComponentAuth(config, globalAdminDefault(), []map[string]any{layer})
	assert.ErrorIs(t, err, errUtils.ErrInvalidAuthConfig)
}
