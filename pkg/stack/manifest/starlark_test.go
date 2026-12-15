package manifest

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestDeclarationFactories(t *testing.T) {
	t.Parallel()
	const entry = `catalog = module.load("./catalog/service.star")
prod = stack.new(name="prod")
network = component.new("network", stack=prod, component="vpc")
catalog.service(prod, "api", network, replicas=4)
catalog.service(prod, "worker", network)
`
	files := map[string]string{
		filepath.FromSlash("catalog/service.star"): `load("defaults.star","defaults")
def service(stack,name,network,replicas=defaults):
    return component.new(name, stack=stack, vars={"replicas":replicas,"ids":[network.output("id"),network.output("id")]})`,
		filepath.FromSlash("catalog/defaults.star"): "defaults = 2",
	}
	read := func(path string) (string, error) {
		v, ok := files[path]
		if !ok {
			return "", os.ErrNotExist
		}
		return v, nil
	}
	docs, err := DecodeNative(t.Context(), "prod.atmos.star", entry, read)
	require.NoError(t, err)
	require.Len(t, docs, 1)
	require.Equal(t, 4, docs[0].Positions["components.terraform.api.vars.replicas"].Line)
	source := docs[0].Positions["components.terraform.api.vars.replicas"].Declaration
	require.NotNil(t, source)
	require.Equal(t, "catalog/service.star", filepath.ToSlash(source.File))
	require.Equal(t, 3, source.Line)
	for _, format := range []string{"yaml", "hcl"} {
		data, err := Export(docs[0], format)
		require.NoError(t, err)
		check := fmt.Sprintf("if prod.export(format=%q) != %q: fail('export differs')", format, data)
		_, err = DecodeNative(t.Context(), "prod.atmos.star", entry+check, read)
		require.NoError(t, err)
		if format == "hcl" {
			require.Contains(t, string(data), "atmos::terraform::state")
			data, err = Convert("prod.atmos.hcl", data, "yaml")
			require.NoError(t, err)
		}
		require.Contains(t, string(data), "!terraform.state network prod .id")
		var result map[string]any
		require.NoError(t, yaml.Unmarshal(data, &result))
		components := result["components"].(map[string]any)["terraform"].(map[string]any)
		for name, want := range map[string]int{"api": 4, "worker": 2} {
			comp := components[name].(map[string]any)
			require.Equal(t, want, comp["vars"].(map[string]any)["replicas"])
			require.Equal(t, map[string]any{"components": []any{map[string]any{"name": "network"}}}, comp["dependencies"])
		}
	}
}

func TestDeclarationFailures(t *testing.T) {
	t.Parallel()
	for src, want := range map[string]string{
		"":                         "expected stack.new",
		"exec.run('touch marker')": "undefined: exec",
		"s.deploy()":               "deploy",
		"stack.new('prod')":        "already declared",
		"component.new('x', stack=s, vars={'cb':lambda:1})":      "prod.components.terraform.x.vars.cb",
		"module.load('absent.star')":                             "absent.star",
		"module.load('cycle.star')":                              "cyclic load",
		"for i in range(999999): pass":                           "steps",
		"component.new('x',stack=s)\ncomponent.new('x',stack=s)": "already declared",
		"n=component.new('n',stack=s,kind='custom')\ncomponent.new('x',stack=s,vars={'id':n.output('id')})": "prod.components.terraform.x.vars.id",
	} {
		if src != "" {
			src = "s=stack.new('prod')\n" + src
		}
		docs, err := DecodeNative(t.Context(), "broken.atmos.star", src, func(path string) (string, error) {
			if path == "cycle.star" {
				return "module.load('cycle.star')", nil
			}
			return "", os.ErrNotExist
		})
		require.Nil(t, docs, src)
		require.ErrorContains(t, err, want, src)
		require.ErrorContains(t, err, "broken.atmos.star")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := DecodeNative(ctx, "x.atmos.star", "", nil)
	require.ErrorIs(t, err, context.Canceled)
}

func TestDeclarationValueIsolation(t *testing.T) {
	t.Parallel()
	docs, err := DecodeNative(t.Context(), "entry.atmos.star", `defaults={"tags":{"owner":"platform"}}
p=stack.new("prod")
component.new("one",stack=p,vars=defaults)
defaults["tags"]["owner"]="api"
component.new("two",stack=p,vars=defaults)
defaults.clear()
`, nil)
	require.NoError(t, err)
	group := docs[0].Config["components"].(map[string]any)["terraform"].(map[string]any)
	for key, want := range map[string]string{"one": "platform", "two": "api"} {
		require.Equal(t, map[string]any{"vars": map[string]any{"tags": map[string]any{"owner": want}}}, group[key])
	}
}

func TestDeclarationBudgetAcrossComponents(t *testing.T) {
	t.Parallel()
	docs, err := DecodeNative(t.Context(), "budget.atmos.star", `s=stack.new("prod")
values=[0]*50000
component.new("one",stack=s,vars={"items":values})
component.new("two",stack=s,vars={"items":values})
`, nil)
	require.ErrorContains(t, err, "two.vars.items")
	require.ErrorContains(t, err, "oversized declaration")
	require.Nil(t, docs)
}

func TestLibraryInitializationCannotDeclareStacks(t *testing.T) {
	t.Parallel()
	const library = `def create(name):
    return stack.new(name)
`
	const entry = `lib=module.load("lib.star")
stack.new("entry")
`
	for _, extra := range []string{"", "stack.new('hidden')", "create('hidden')", "module.load('nested.star')"} {
		read := func(path string) (string, error) {
			if path == "nested.star" {
				return "stack.new('nested')", nil
			}
			return library + extra, nil
		}
		docs, err := DecodeNative(t.Context(), "entry.atmos.star", entry, read)
		if extra != "" {
			require.ErrorContains(t, err, "initialization")
			require.Nil(t, docs)
			continue
		}
		require.NoError(t, err)
		require.Len(t, docs, 1)
		require.Equal(t, "entry", docs[0].Name)
	}
}
