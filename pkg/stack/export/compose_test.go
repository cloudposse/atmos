package export

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestComposeUsesResolvedSectionsAndCanonicalOwners(t *testing.T) {
	t.Parallel()
	parent := func(owner string) map[string]any {
		return map[string]any{"components": map[string]any{"terraform": map[string]any{"web": map[string]any{
			"vars":     map[string]any{"owner": owner},
			"metadata": map[string]any{"inherits": []any{"base"}, "component": "service"},
		}}}}
	}
	resolve := func(_ string, value map[string]any) (map[string]any, error) { return value, nil }
	parents := map[string]map[string]any{"b": parent("team"), "a": parent("team")}
	doc, err := Compose("prod", parents, resolve)
	require.NoError(t, err)
	members := doc.Config["components"].(map[string]any)["terraform"].(map[string]any)
	require.Equal(t, map[string]any{"vars": map[string]any{"owner": "team"}, "metadata": map[string]any{"component": "service"}}, members["web"])
	parents["b"] = parent("other")
	_, err = Compose("prod", parents, resolve)
	require.ErrorContains(t, err, "conflicting terraform/web in a and b")
	parents["b"]["env"] = map[string]any{"key": "value"}
	_, err = Compose("prod", parents, resolve)
	require.ErrorContains(t, err, "unsupported shared stack field env")
}

func TestComposeRejectsMissingAndUnsupportedFields(t *testing.T) {
	t.Parallel()
	_, err := materialize("terraform", map[string]any{"hooks": map[string]any{}}, nil)
	require.ErrorContains(t, err, "unsupported shared component field hooks")
	state := composition{}
	require.ErrorContains(t, state.addInstance("entry", "terraform", "web", nil, nil), "unable to export terraform/web")
}

func TestComposeCustomKindKeepsPhysicalMetadata(t *testing.T) {
	t.Parallel()
	authored := map[string]any{"metadata": map[string]any{"component": "physical"}}
	parent := map[string]any{"components": map[string]any{"custom": map[string]any{"app": authored}}}
	resolve := func(_ string, input map[string]any) (map[string]any, error) {
		app := input["components"].(map[string]any)["custom"].(map[string]any)["app"].(map[string]any)
		app["component"] = "app"
		app["component_type"] = "custom"
		return input, nil
	}
	doc, err := Compose("prod", map[string]map[string]any{"parent": parent}, resolve)
	require.NoError(t, err)
	require.NotContains(t, authored, "component_type")
	require.Equal(t, parent["components"], doc.Config["components"])
}

func TestComposePreservesResolverErrorsAndAuthoredFields(t *testing.T) {
	t.Parallel()
	web := map[string]any{"component": "service"}
	parent := map[string]any{"components": map[string]any{"terraform": map[string]any{"web": web}}}
	parents := map[string]map[string]any{"parent.yaml": parent}
	_, err := Compose("prod", parents, func(_ string, input map[string]any) (map[string]any, error) {
		return nil, context.Canceled
	})
	require.ErrorIs(t, err, context.Canceled)

	resolve := func(_ string, input map[string]any) (map[string]any, error) { return input, nil }
	doc, err := Compose("prod", parents, resolve)
	require.NoError(t, err)
	group := doc.Config["components"].(map[string]any)["terraform"].(map[string]any)
	require.Equal(t, map[string]any{"metadata": map[string]any{"component": "service"}}, group["web"])
	require.Equal(t, map[string]any{"component": "service"}, web)

	web["hooks"] = map[string]any{}
	_, err = Compose("prod", parents, resolve)
	require.ErrorContains(t, err, "parent.yaml: terraform/web:")
	require.ErrorContains(t, err, "unsupported shared component field hooks")
}

func TestMaterializeSourcePrecedence(t *testing.T) {
	t.Parallel()
	authored := map[string]any{"source": "git::file:///module?ref=old", "provision": map[string]any{"workdir": map[string]any{"enabled": true}}}
	got, err := materialize("ansible", authored, map[string]any{"source": map[string]any{}, "provision": nil})
	require.NoError(t, err)
	require.Equal(t, authored, got)

	resolved := map[string]any{"source": map[string]any{"uri": "git::file:///module", "version": "new"}, "provision": map[string]any{"workdir": map[string]any{"enabled": false}}}
	got, err = materialize("terraform", authored, resolved)
	require.NoError(t, err)
	require.Equal(t, resolved, got)
	_, err = materialize("terraform", map[string]any{"chart": "."}, resolved)
	require.ErrorContains(t, err, "unsupported shared component field chart")
}
