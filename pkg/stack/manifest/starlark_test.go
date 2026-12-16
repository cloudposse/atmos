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

func TestDeclarationArgumentErrors(t *testing.T) {
	t.Parallel()
	const prelude = "s = stack.new('prod')\nn = component.new('network', stack=s)\n"
	for _, tc := range []struct{ call, want string }{
		{"stack.new()", "name"},
		{"stack.new('bad/name')", "invalid stack name"},
		{"stack.new('dev', vars={1: 'invalid'})", "dev.vars requires string keys"},
		{"component.new('api')", "stack"},
		{"component.new('api', stack=s, kind='bad/kind')", "invalid component"},
		{"n.output()", "name"},
		{"n.output('id.path')", "invalid output"},
		{"s.export()", "format"},
		{"s.export(format='json')", "expected format yaml or hcl"},
		{"stack.new('dev', vars={'id': n.output('id')})", "dev.vars.id"},
		{"component.new('api', stack=s, settings={'count': 1 << 80})", "api.settings.count: unsupported int"},
		{"component.new('api', stack=s, source=42)", "api.source requires a URI"},
		{"component.new('api', stack=s, source={'uri': ' '})", "api.source requires a URI"},
		{"component.new('api', stack=s, source={'uri': 'git::file:///demo', 'version': 1})", "api.source.version"},
		{"component.new('api', stack=s, source={1: 'bad'})", "api.source requires string keys"},
		{"component.new('api', stack=s, provision=True)", "provision"},
		{"component.new('api', stack=s, env={})", `unexpected keyword argument "env"`},
		{"component.new('api', stack=s, backend={})", `unexpected keyword argument "backend"`},
		{"component.new('api', stack=s, dependencies={})", `unexpected keyword argument "dependencies"`},
		{"module.load()", "path"},
		{"module.load('other.atmos.star')", "expected relative .star library"},
		{"module.load('catalog.star')", "no source reader for catalog.star"},
	} {
		t.Run(tc.call, func(t *testing.T) {
			t.Parallel()
			docs, err := DecodeNative(t.Context(), "entry.atmos.star", prelude+tc.call, nil)
			require.ErrorContains(t, err, tc.want)
			require.ErrorContains(t, err, "entry.atmos.star")
			require.Empty(t, docs, "an invalid declaration must discard the earlier stack")
		})
	}
}

func TestDeclarationSettingsSnapshot(t *testing.T) {
	t.Parallel()
	docs, err := DecodeNative(t.Context(), "prod.atmos.star", `values = [True, None, 0.25]
defaults = {"options": values}
s = stack.new("prod", vars=defaults)
values[0] = False
net = component.new("network", stack=s)
component.new("app", stack=s, kind="helmfile", settings=defaults, vars={"id": net.output("id")})
values.clear()`, nil)
	require.NoError(t, err)
	require.Len(t, docs, 1)
	require.Equal(t, map[string]any{"options": []any{true, nil, 0.25}}, docs[0].Config["vars"])
	app := docs[0].Config["components"].(map[string]any)["helmfile"].(map[string]any)["app"].(map[string]any)
	require.Equal(t, map[string]any{"options": []any{false, nil, 0.25}}, app["settings"])
	require.Equal(t, map[string]any{"components": []any{map[string]any{"kind": "terraform", "name": "network"}}}, app["dependencies"])
	ref := app["vars"].(map[string]any)["id"].(*yaml.Node)
	require.Equal(t, "!terraform.state", ref.Tag)
	require.Equal(t, "network prod .id", ref.Value)
}

func TestDeclarationModuleCacheAndLimit(t *testing.T) {
	t.Parallel()
	reads := 0
	read := func(path string) (string, error) {
		reads++
		return "name = 'prod'", nil
	}
	docs, err := DecodeNative(t.Context(), "entry.atmos.star", `a = module.load("catalog.star")
b = module.load("./catalog.star")
stack.new(a.name, vars={"source": b.name})`, read)
	require.NoError(t, err)
	require.Equal(t, 1, reads)
	require.Len(t, docs, 1)
	require.Equal(t, map[string]any{"source": "prod"}, docs[0].Config["vars"])

	reads = 0
	entry := fmt.Sprintf("for i in range(%d): module.load(str(i) + '.star')", maxModules+1)
	docs, err = DecodeNative(t.Context(), "entry.atmos.star", entry, read)
	require.ErrorContains(t, err, fmt.Sprintf("too many Starlark modules at %d.star", maxModules))
	require.Equal(t, maxModules, reads)
	require.Empty(t, docs)
}

func TestDeclarationSourceOptions(t *testing.T) {
	t.Parallel()
	const entry = `s = stack.new("dev")
spec = {"uri": "../library", "included_paths": ["*.tf"], "excluded_paths": ["test.tf"], "ttl": "2h", "retry": {"max_attempts": 3}}
opts = {"workdir": {"enabled": True}}
component.new("one", stack=s, source=spec, provision=opts)
spec["included_paths"].clear()
opts["workdir"]["enabled"] = False
component.new("two", stack=s, source="../other", provision=opts, settings={"working_directory": "staging"})`
	docs, err := DecodeNative(t.Context(), "entry.atmos.star", entry, nil)
	require.NoError(t, err)
	require.Len(t, docs, 1)
	group := docs[0].Config["components"].(map[string]any)["terraform"].(map[string]any)
	require.Equal(t, map[string]any{
		"source": map[string]any{
			"uri": "../library", "included_paths": []any{"*.tf"}, "excluded_paths": []any{"test.tf"},
			"ttl": "2h", "retry": map[string]any{"max_attempts": int64(3)},
		},
		"provision": map[string]any{"workdir": map[string]any{"enabled": true}},
	}, group["one"])
	require.Equal(t, map[string]any{
		"source":    "../other",
		"provision": map[string]any{"workdir": map[string]any{"enabled": false}},
		"settings":  map[string]any{"working_directory": "staging"},
	}, group["two"])
	require.Equal(t, 4, docs[0].Positions["components.terraform.one.source.uri"].Line)
}

func TestNativeComponentKeywords(t *testing.T) {
	t.Parallel()
	const src = `s = stack.new("dev")
values = {"labels": ["one"]}
component.new("ui", stack=s, kind="helm", chart=".", values=values)
values["labels"].append("two")
component.new("policy", stack=s, kind="kubernetes", paths=["files"], manifests=[{"kind":"Namespace"}, "kind: Service"])
component.new("app", stack=s, kind="container", image="app:local", build={"context":"."})
component.new("cluster", stack=s, kind="emulator", driver="k3s")
component.new("infra", stack=s, kind="aws/cloudformation", path="template.yaml", stack_name="dev-infra")`
	docs, err := DecodeNative(t.Context(), "dev.atmos.star", src, nil)
	require.NoError(t, err)
	require.Equal(t, map[string]any{
		"helm":               map[string]any{"ui": map[string]any{"chart": ".", "values": map[string]any{"labels": []any{"one"}}}},
		"kubernetes":         map[string]any{"policy": map[string]any{"paths": []any{"files"}, "manifests": []any{map[string]any{"kind": "Namespace"}, "kind: Service"}}},
		"container":          map[string]any{"app": map[string]any{"image": "app:local", "build": map[string]any{"context": "."}}},
		"emulator":           map[string]any{"cluster": map[string]any{"driver": "k3s"}},
		"aws/cloudformation": map[string]any{"infra": map[string]any{"path": "template.yaml", "stack_name": "dev-infra"}},
	}, docs[0].Config["components"])
}

func TestNativeComponentKeywordErrors(t *testing.T) {
	t.Parallel()
	for args, message := range map[string]string{
		`kind="helm", values={"invalid": len}`:       "unsupported",
		`kind="container", image=0`:                  "demo.image must be",
		`kind="aws/other"`:                           "invalid component",
		`kind="../aws/cloudformation"`:               "invalid component",
		`kind="aws/cloudformation/"`:                 "invalid component",
		`kind="terraform", chart="."`:                "demo.chart requires kind",
		`kind="helm", chart=""`:                      "demo.chart must be",
		`kind="helm", values=[]`:                     "demo.values must be",
		`kind="container", build=False`:              "demo.build must be",
		`kind="kubernetes", paths="files"`:           "demo.paths must be",
		`kind="kubernetes", paths=[1]`:               "demo.paths must be",
		`kind="kubernetes", manifests=[True]`:        "demo.manifests must be",
		`kind="emulator", driver=1`:                  "demo.driver must be",
		`kind="aws/cloudformation", stack_name=None`: "demo.stack_name must be",
		`kind="aws/cloudformation", path=[]`:         "demo.path must be",
	} {
		t.Run(args, func(t *testing.T) {
			t.Parallel()
			_, err := DecodeNative(t.Context(), "dev.atmos.star", `component.new("demo", stack=stack.new("dev"), `+args+")", nil)
			require.ErrorContains(t, err, message)
		})
	}
}
