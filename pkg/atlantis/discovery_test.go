package atlantis_test

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/atlantis"
	"github.com/cloudposse/atmos/pkg/naming"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/tags"
)

func atlantisStack(name string, components map[string]any) map[string]any {
	return map[string]any{"name": name, "components": map[string]any{"terraform": components}}
}

func atlantisTestConfig(t *testing.T) *schema.AtmosConfiguration {
	t.Helper()
	root := t.TempDir()
	return &schema.AtmosConfiguration{
		BasePathConfigDir:        root,
		TerraformDirAbsolutePath: filepath.Join(root, "components", "terraform"),
		StacksBaseAbsolutePath:   filepath.Join(root, "stacks"),
	}
}

func TestAtlantisDiscovery(t *testing.T) {
	config := atlantisTestConfig(t)
	stacks := map[string]any{
		"a": atlantisStack("dev", map[string]any{
			"app":      map[string]any{},
			"abstract": map[string]any{"metadata": map[string]any{"type": "abstract"}},
			"off":      map[string]any{"metadata": map[string]any{"enabled": false}},
			"bad":      42,
		}),
		"b": atlantisStack("qa", map[string]any{"app": map[string]any{}}),
	}
	for _, selector := range []string{"a", "dev"} {
		out, err := atlantis.Generate(config, "", &atlantis.Options{Stacks: []string{selector}}, stacks, naming.Resolver{})
		require.NoError(t, err)
		require.Len(t, out.Projects, 1)
		assert.Equal(t, "dev-app", out.Projects[0].Name)
	}
	out, err := atlantis.Generate(config, "", &atlantis.Options{Components: []string{"absent"}}, stacks, naming.Resolver{})
	require.NoError(t, err)
	assert.Empty(t, out.Projects)
	assert.Equal(t, "disabled", out.Autodiscover.Mode)
}

func TestAtlantisConflictingDeploymentAcrossFiles(t *testing.T) {
	stacks := map[string]any{"a": atlantisStack("dev", map[string]any{"app": map[string]any{"vars": map[string]any{"value": "first"}}}), "b": atlantisStack("dev", map[string]any{"app": map[string]any{}})}
	_, err := atlantis.Generate(atlantisTestConfig(t), "", &atlantis.Options{}, stacks, naming.Resolver{})
	require.ErrorIs(t, err, errUtils.ErrAtlantisProjectConflict)
}

func TestAtlantisAffectedLogicalNameCollidesWithFilename(t *testing.T) {
	stacks := map[string]any{"qa": atlantisStack("dev", map[string]any{"app": map[string]any{}}), "orgs/b": atlantisStack("qa", map[string]any{"app": map[string]any{}})}
	opts := &atlantis.Options{AffectedProjects: map[[2]string]bool{{"qa", "app"}: true}}
	output, err := atlantis.Generate(atlantisTestConfig(t), "", opts, stacks, naming.Resolver{})
	require.NoError(t, err)
	require.Len(t, output.Projects, 1)
	assert.Equal(t, "qa-app", output.Projects[0].Name)
}

func TestAtlantisSelectorScope(t *testing.T) {
	config := atlantisTestConfig(t)

	app := func(value string) map[string]any {
		return map[string]any{"metadata": map[string]any{"labels": map[string]any{"managed": value}}, "vars": map[string]any{"managed": "yes"}}
	}
	stacks := map[string]any{
		"dev": atlantisStack("", map[string]any{"app": app("{{ .vars.managed }}"), "skip": app("no")}),
		"qa":  atlantisStack("", map[string]any{"app": app("!env managed")}),
	}
	opts := atlantis.Options{Selectors: tags.Selector{Labels: map[string]string{"managed": "yes"}}, Stacks: []string{"dev"}}
	out, err := atlantis.Generate(config, "", &opts, stacks, naming.Resolver{})
	require.NoError(t, err)
	require.Len(t, out.Projects, 1)
	assert.Equal(t, "dev-app", out.Projects[0].Name)
	opts.Stacks = nil
	_, err = atlantis.Generate(config, "", &opts, stacks, naming.Resolver{})
	require.ErrorIs(t, err, errUtils.ErrAtlantisRepositoryConfig)
}

func TestAtlantisIdenticalDeploymentAcrossFiles(t *testing.T) {
	stack := func(source string) map[string]any {
		return atlantisStack("dev", map[string]any{"app": map[string]any{"vars": map[string]any{"value": "shared"}, "sources": []string{source}}})
	}
	first, second := stack("a"), stack("b")
	first["imports"] = []string{"shared", "a"}
	second["imports"] = []string{"shared", "b"}
	stacks := map[string]any{"primary": first, "extra": second}
	out, err := atlantis.Generate(atlantisTestConfig(t), "", &atlantis.Options{}, stacks, naming.Resolver{})
	require.NoError(t, err)
	require.Len(t, out.Projects, 1)
	assert.ElementsMatch(t, []string{"components/terraform/app/**/*", "atmos.yaml", "atlantis.yaml", "atmos.d/**/*", ".atmos.d/**/*", "stacks/primary.yaml", "stacks/extra.yaml", "stacks/shared.yaml", "stacks/a.yaml", "stacks/b.yaml"}, out.Projects[0].Autoplan.WhenModified)
}

func TestAtlantisAffectedProjects(t *testing.T) {
	affected := []schema.Affected{
		{ComponentType: "terraform", Component: "app", Stack: "dev"},
		{ComponentType: "terraform", Component: "db", Stack: "prod"},
		{ComponentType: "helmfile", Component: "app", Stack: "prod"},
	}
	assert.Equal(t, map[[2]string]bool{{"dev", "app"}: true, {"prod", "db"}: true}, atlantis.AffectedProjects(affected))
}
