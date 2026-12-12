package manifest

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/function/parser"
)

func TestHCLDeclarationPositions(t *testing.T) {
	docs, err := DecodeHCL("deploy.atmos.hcl", "\nstack \"dev\" {\n  vars { weight = 1.5 }\n}\n")
	require.NoError(t, err)
	require.Equal(t, 3, docs[0].Positions["vars.weight"].Line)
	require.Equal(t, 1.5, docs[0].Config["vars"].(map[string]any)["weight"])
	docs, err = DecodeHCL("catalog.atmos.hcl", "import = [\n  { path = \"base\" }\n]")
	require.NoError(t, err)
	require.Equal(t, 2, docs[0].Positions["import[0].path"].Line)
	_, err = DecodeHCL("deploy.atmos.hcl", "stack \"dev\" {}\nstack \"dev\" {}")
	require.ErrorContains(t, err, "deploy.atmos.hcl:2")
	require.ErrorContains(t, err, "first declared at deploy.atmos.hcl:1")
}

func TestHCLFunctions(t *testing.T) {
	docs, err := DecodeHCL("catalog.atmos.hcl", `vars {
  names = sort(["b", lower("A")])
  tags = merge({service = "app"}, {stage = "dev"})
  settings = {
    region = atmos::env(upper("aws_region"), "two words")
    nested = [atmos::terraform::state("network", "production", ".cidr")]
  }
  command = atmos::exec("printf 'never run while decoding'")
  root = atmos::repo-root()
  extra = atmos::append(["private"])
}`)
	require.NoError(t, err)
	// Compare the YAML nodes the ordinary stack resolver will receive, including
	// tags on nested values. Quoted strings would lose native-tag edition semantics.
	got, err := yaml.Marshal(docs[0].Config)
	require.NoError(t, err)
	var actual, expected yaml.Node
	require.NoError(t, yaml.Unmarshal(got, &actual))
	require.NoError(t, yaml.Unmarshal([]byte(`vars:
  command: !exec printf 'never run while decoding'
  extra: !append [private]
  names: [a, b]
  root: !repo-root ''
  settings:
    nested: [!terraform.state 'network production .cidr']
    region: !env AWS_REGION 'two words'
  tags: {service: app, stage: dev}
`), &expected))
	var compare func(*yaml.Node, *yaml.Node)
	compare = func(a, b *yaml.Node) {
		require.Equal(t, b.Kind, a.Kind)
		require.Equal(t, b.Tag, a.Tag)
		require.Equal(t, b.Value, a.Value)
		require.Len(t, a.Content, len(b.Content))
		for i := range a.Content {
			compare(a.Content[i], b.Content[i])
		}
	}
	compare(&actual, &expected)
}

func TestHCLFunctionErrors(t *testing.T) {
	for _, expr := range []string{`atmos::unknown()`, `file("secret")`, `upper(atmos::env("REGION"))`, `atmos::env(["REGION"])`, `atmos::append("item")`} {
		_, err := DecodeHCL("bad.atmos.hcl", "vars { x = "+expr+" }")
		require.ErrorContains(t, err, "bad.atmos.hcl:1")
		require.ErrorIs(t, err, errUtils.ErrInvalidStackManifest)
	}
}

func TestHCLEnvPositionalDefaults(t *testing.T) {
	for _, value := range []string{"first\nsecond", "a|b", "a'b\r\nc"} {
		docs, err := DecodeHCL("env.atmos.hcl", "setting = atmos::env(\"SETTING\", "+strconv.Quote(value)+")")
		require.NoError(t, err)
		args, err := parser.ParseEnv(docs[0].Config["setting"].(*yaml.Node).Value)
		require.NoError(t, err)
		require.Equal(t, value, args.Default)
	}
}
