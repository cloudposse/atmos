package yamlsource

import (
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func marker(tag, argument string) string {
	return (Source{Tag: tag, Argument: argument, File: "/abs/path/stacks/dev.yaml", Line: 8, Column: 17}).Encode()
}

// requireNoTransport fails when any string reachable from value still holds a transported source.
func requireNoTransport(t *testing.T, value any) {
	t.Helper()
	out, err := yaml.Marshal(value)
	require.NoError(t, err)
	require.NotContains(t, string(out), "atmos-yaml-source")
	require.NotContains(t, string(out), "/abs/path/stacks", "the manifest path must not leak")
}

type provenanceRecord struct {
	Name    string
	Values  []string
	Nested  *provenanceRecord
	Meta    map[string]any
	private string
}

type label string

func TestPlainConvertsNestedContainers(t *testing.T) {
	input := map[string]any{
		"vars": map[string]any{
			"vpc_id":   marker("!terraform.output", "vpc vpc_id"),
			"region":   marker("!env", "AWS_REGION"),
			"root":     marker("!repo-root", ""),
			"stage":    "dev",
			"count":    3,
			"list":     []any{marker("!env", "A"), "plain"},
			"typed":    map[string]string{"k": marker("!env", "B")},
			"strings":  []string{marker("!env", "C")},
			"embedded": "prefix-" + marker("!env", "D") + "-suffix",
		},
	}

	got := PlainMap(input)

	vars := got["vars"].(map[string]any)
	assert.Equal(t, "!terraform.output vpc vpc_id", vars["vpc_id"])
	assert.Equal(t, "!env AWS_REGION", vars["region"])
	assert.Equal(t, "!repo-root", vars["root"], "a tag without an argument keeps only the tag")
	assert.Equal(t, "dev", vars["stage"])
	assert.Equal(t, 3, vars["count"])
	assert.Equal(t, []any{"!env A", "plain"}, vars["list"])
	assert.Equal(t, map[string]string{"k": "!env B"}, vars["typed"], "typed containers keep their type")
	assert.Equal(t, []string{"!env C"}, vars["strings"])
	assert.Equal(t, "prefix-!env D-suffix", vars["embedded"])
	requireNoTransport(t, got)

	// The input is not modified.
	assert.True(t, strings.HasPrefix(input["vars"].(map[string]any)["region"].(string), "!atmos-yaml-source:"))
	// Changing the result does not reach the input.
	vars["stage"] = "changed"
	assert.Equal(t, "dev", input["vars"].(map[string]any)["stage"])
}

func TestPlainConvertsStructsAndPointers(t *testing.T) {
	record := &provenanceRecord{
		Name:    marker("!env", "NAME"),
		Values:  []string{"a", marker("!env", "VALUE")},
		Nested:  &provenanceRecord{Name: marker("!store", "ssm key")},
		Meta:    map[string]any{"source": marker("!include", "file.yaml")},
		private: marker("!env", "HIDDEN"),
	}

	got, ok := PlainMap(map[string]any{"sources": record, "label": label(marker("!env", "L"))})["sources"].(*provenanceRecord)
	require.True(t, ok, "the pointer type is preserved")

	assert.Equal(t, "!env NAME", got.Name)
	assert.Equal(t, []string{"a", "!env VALUE"}, got.Values)
	assert.Equal(t, "!store ssm key", got.Nested.Name)
	assert.Equal(t, "!include file.yaml", got.Meta["source"])
	assert.Equal(t, record.private, got.private, "unexported fields are copied unchanged")
	assert.NotSame(t, record, got, "a changed struct is copied")
	assert.True(t, strings.HasPrefix(record.Name, "!atmos-yaml-source:"), "the input struct is not modified")

	named := Plain(label(marker("!env", "L")))
	assert.Equal(t, label("!env L"), named, "named string types keep their type")
}

func TestPlainReturnsUnchangedValuesAsIs(t *testing.T) {
	input := map[string]any{"a": "plain", "b": []any{1, "two"}, "c": []byte("bytes")}
	got := Plain(input)
	assert.Equal(t, reflect.ValueOf(input).Pointer(), reflect.ValueOf(got).Pointer(), "no copy without a change")

	assert.Nil(t, Plain(nil))
	assert.Nil(t, PlainMap(nil))
	assert.Equal(t, 42, Plain(42))
	var nilMap map[string]any
	assert.Nil(t, PlainMap(map[string]any{"m": nilMap})["m"])
	assert.Equal(t, [2]string{"!env X", "y"}, Plain([2]string{marker("!env", "X"), "y"}))
}

func TestPlainKeepsUnchangedNeighborsOfChangedValues(t *testing.T) {
	type record struct{ Name string }
	nested := map[string]any{"x": 1}
	input := map[string]any{
		"source": marker("!env", "X"),
		"nil":    nil,
		"array":  [2]string{"a", "b"},
		"record": record{Name: "plain"},
		"empty":  []string{},
		"bytes":  []byte("raw"),
		"nested": nested,
	}
	got := PlainMap(input)
	assert.Equal(t, "!env X", got["source"])
	assert.Nil(t, got["nil"])
	assert.Equal(t, [2]string{"a", "b"}, got["array"])
	assert.Equal(t, record{Name: "plain"}, got["record"])
	assert.Equal(t, []string{}, got["empty"])
	assert.Equal(t, []byte("raw"), got["bytes"])
	assert.Equal(t, reflect.ValueOf(nested).Pointer(), reflect.ValueOf(got["nested"]).Pointer(), "an unchanged map is shared, not copied")
}

func TestPlainLeavesAuthoredFunctionStringsAlone(t *testing.T) {
	// A quoted expression is ordinary text and must not change.
	assert.Equal(t, "!env AWS_REGION", Plain("!env AWS_REGION"))
	// A marker from another process cannot be decoded and stays as text.
	foreign := strings.Replace(marker("!env", "X"), processID, "other-process", 2)
	assert.Equal(t, foreign, Plain(foreign))
}

func TestPlainKeepsPointerCycles(t *testing.T) {
	type node struct {
		Name string
		Next *node
	}
	cycle := &node{Name: marker("!env", "CYCLE")}
	cycle.Next = cycle
	got, ok := Plain(cycle).(*node)
	require.True(t, ok)
	assert.Equal(t, "!env CYCLE", got.Name)
	assert.Same(t, got, got.Next, "the copy has the same cycle")
	assert.NotSame(t, cycle, got)
	assert.Same(t, cycle, cycle.Next, "the input is unchanged")
}

func TestPlainConvertsBranchingPointerGraphsOnce(t *testing.T) {
	// Each node points back to itself through two fields: without identity tracking the
	// walk would branch at every level and never finish.
	type node struct {
		Name        string
		Left, Right *node
	}
	root := &node{Name: marker("!env", "ROOT")}
	root.Left, root.Right = root, root
	got, ok := Plain(root).(*node)
	require.True(t, ok)
	assert.Equal(t, "!env ROOT", got.Name)
	assert.Same(t, got, got.Left)
	assert.Same(t, got, got.Right)

	shared := &node{Name: marker("!env", "SHARED")}
	pair := struct{ A, B *node }{A: shared, B: shared}
	converted := Plain(pair).(struct{ A, B *node })
	assert.Same(t, converted.A, converted.B, "a value shared by two paths stays shared")
	assert.Equal(t, "!env SHARED", converted.A.Name)

	unchanged := &node{Name: "plain"}
	unchanged.Left = unchanged
	assert.Same(t, unchanged, Plain(unchanged), "a cycle without sources is returned as is")
}

func TestPlainConvertsSourcesReachableOnlyThroughACycle(t *testing.T) {
	type node struct {
		Name string
		Next *node
	}
	// From either start, the marker is reached only through the cycle; the copy must not keep
	// a reference to an original node, which would still lead to the marker.
	a := &node{Name: marker("!env", "A")}
	b := &node{Name: "plain", Next: a}
	a.Next = b
	for name, start := range map[string]*node{"from a": a, "from b": b} {
		t.Run(name, func(t *testing.T) {
			got, ok := Plain(start).(*node)
			require.True(t, ok)
			assert.NotSame(t, start, got)
			assert.NotSame(t, start.Next, got.Next)
			assert.Same(t, got, got.Next.Next, "the copy keeps the two-node cycle")
			names := got.Name + " " + got.Next.Name
			assert.Contains(t, names, "!env A")
			assert.NotContains(t, names, "atmos-yaml-source")
		})
	}
}

func TestPlainConvertsDeepTrees(t *testing.T) {
	const depth = 1000
	leaf := map[string]any{"value": marker("!env", "DEEP")}
	tree := leaf
	for range depth {
		tree = map[string]any{"child": tree}
	}
	got := PlainMap(tree)
	for range depth {
		got = got["child"].(map[string]any)
	}
	assert.Equal(t, "!env DEEP", got["value"])
}

func TestPlainKeepsMapCyclesAndSliceSharing(t *testing.T) {
	cyclic := map[string]any{"value": marker("!env", "M")}
	cyclic["self"] = cyclic
	got := PlainMap(cyclic)
	assert.Equal(t, "!env M", got["value"])
	self, ok := got["self"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, reflect.ValueOf(got).Pointer(), reflect.ValueOf(self).Pointer(), "the copy has the same cycle")

	list := []any{marker("!env", "S")}
	pair := PlainMap(map[string]any{"a": list, "b": list})
	assert.Equal(t, []any{"!env S"}, pair["a"])
	assert.Equal(t, reflect.ValueOf(pair["a"]).Pointer(), reflect.ValueOf(pair["b"]).Pointer(), "a shared slice stays shared")
}

type stringPointer *string

func TestPlainPreservesDefinedPointerTypes(t *testing.T) {
	text := marker("!env", "P")
	var value stringPointer = &text
	got, ok := Plain(value).(stringPointer)
	require.True(t, ok, "the defined pointer type is preserved")
	assert.Equal(t, "!env P", *got)
	assert.True(t, strings.HasPrefix(text, "!atmos-yaml-source:"), "the input is unchanged")
}

func TestPlainConvertsMapKeys(t *testing.T) {
	got := PlainMap(map[string]any{marker("!env", "KEY"): "value", "plain": marker("!env", "V")})
	assert.Equal(t, map[string]any{"!env KEY": "value", "plain": "!env V"}, got)

	typed := Plain(map[any]any{marker("!env", "KEY"): 1}).(map[any]any)
	assert.Equal(t, map[any]any{"!env KEY": 1}, typed)
}

func TestPlainMapKeyCollisionsAreDeterministic(t *testing.T) {
	// An authored key that already reads "!env KEY" keeps its value.
	authored := PlainMap(map[string]any{"!env KEY": "authored", marker("!env", "KEY"): "transported"})
	assert.Equal(t, map[string]any{"!env KEY": "authored"}, authored)

	// Among transported keys that collide, the one whose original spelling sorts first wins,
	// whatever the map iteration order.
	first := (Source{Tag: "!env", Argument: "KEY", File: "/a.yaml", Line: 1}).Encode()
	second := (Source{Tag: "!env", Argument: "KEY", File: "/b.yaml", Line: 1}).Encode()
	want := map[string]any{"!env KEY": "first"}
	if second < first {
		want = map[string]any{"!env KEY": "second"}
	}
	for range 20 {
		assert.Equal(t, want, PlainMap(map[string]any{first: "first", second: "second"}))
	}
}

func TestPlainTags(t *testing.T) {
	var document yaml.Node
	require.NoError(t, yaml.Unmarshal([]byte(`vars:
  region: !env "AWS_REGION"
  vpc_id: !terraform.output "vpc vpc_id"
  root: !repo-root
  labels: !ci.labels [a, b]
  count: !!int "3"
  name: dev
`), &document))

	assert.True(t, PlainTags(&document))

	out, err := yaml.Marshal(&document)
	require.NoError(t, err)
	var decoded map[string]map[string]any
	require.NoError(t, yaml.Unmarshal(out, &decoded), "the result decodes without custom tags:\n%s", out)
	assert.Equal(t, map[string]any{
		"region": "!env AWS_REGION",
		"vpc_id": "!terraform.output vpc vpc_id",
		"root":   "!repo-root",
		"labels": "!ci.labels [a, b]",
		"count":  3,
		"name":   "dev",
	}, decoded["vars"])

	assert.False(t, PlainTags(nil))
}

func TestPlainTagsConvertsEmbeddedSources(t *testing.T) {
	var document yaml.Node
	embedded := "prefix-" + marker("!env", "X") + "-suffix"
	require.NoError(t, document.Encode(map[string]any{"name": embedded, "plain": "text"}))

	assert.True(t, PlainTags(&document))
	var decoded map[string]any
	require.NoError(t, document.Decode(&decoded))
	assert.Equal(t, map[string]any{"name": "prefix-!env X-suffix", "plain": "text"}, decoded)

	var unchanged yaml.Node
	require.NoError(t, unchanged.Encode(map[string]any{"plain": "text"}))
	assert.False(t, PlainTags(&unchanged), "a document without sources reports no change")
}

func TestPlainTagsMatchesRestoreTagsRoundTrip(t *testing.T) {
	// The CLI restores markers as real tags; PlainTags must turn that output into the same
	// strings Plain produces from the markers themselves.
	values := map[string]any{"region": marker("!env", "AWS_REGION"), "root": marker("!repo-root", "")}
	var node yaml.Node
	require.NoError(t, node.Encode(values))
	RestoreTags(&node)
	PlainTags(&node)
	var decoded map[string]any
	require.NoError(t, node.Decode(&decoded))
	assert.Equal(t, Plain(values), decoded)
}

type hidden struct {
	Name  string
	inner string
}

// Record embeds an unexported struct whose exported field callers read as record.Name.
type Record struct {
	hidden
	Label string
}

func TestPlainConvertsFieldsPromotedThroughUnexportedEmbeds(t *testing.T) {
	record := Record{hidden: hidden{Name: marker("!env", "NAME"), inner: marker("!env", "PRIVATE")}, Label: "plain"}
	got, ok := Plain(record).(Record)
	require.True(t, ok)
	assert.Equal(t, "!env NAME", got.Name, "the promoted field is converted")
	assert.Equal(t, record.inner, got.inner, "unexported fields are copied unchanged")
	assert.Equal(t, "plain", got.Label)
	assert.True(t, strings.HasPrefix(record.Name, "!atmos-yaml-source:"), "the input is unchanged")

	// A source reachable only through the promoted field is found by the index too.
	pointer, ok := Plain(&record).(*Record)
	require.True(t, ok)
	assert.Equal(t, "!env NAME", pointer.Name)
}

func TestPlainConvertsSourcesNestedInArguments(t *testing.T) {
	// An unevaluated !template whose argument interpolated an !env value.
	nested := (Source{Tag: "!template", Argument: "prefix-" + marker("!env", "AWS_REGION")}).Encode()
	assert.Equal(t, "!template prefix-!env AWS_REGION", Plain(nested))
	assert.Equal(t, map[string]any{"v": "!template prefix-!env AWS_REGION"}, PlainMap(map[string]any{"v": nested}))
	// Expression keeps the nested source for explicit evaluators.
	assert.Contains(t, Expression(nested), "atmos-yaml-source")
	assert.Equal(t, "!env QUOTED", Plain("!env QUOTED"), "an authored expression is unchanged")
}

func TestPlainTagsCleansSourcesInsideTaggedArguments(t *testing.T) {
	scalar := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!template", Value: "prefix-" + marker("!env", "X")}
	assert.True(t, PlainTags(scalar))
	assert.Equal(t, "!template prefix-!env X", scalar.Value)

	sequence := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!ci.labels", Content: []*yaml.Node{
		{Kind: yaml.ScalarNode, Tag: "!!str", Value: "team-" + marker("!env", "TEAM")},
		{Kind: yaml.ScalarNode, Tag: "!!str", Value: "it's"},
	}}
	assert.True(t, PlainTags(sequence))
	assert.NotContains(t, sequence.Value, "atmos-yaml-source")
	assert.Equal(t, "!ci.labels [team-!env TEAM, it's]", sequence.Value)
	var labels []string
	require.NoError(t, yaml.Unmarshal([]byte(strings.TrimPrefix(sequence.Value, "!ci.labels ")), &labels))
	assert.Equal(t, []string{"team-!env TEAM", "it's"}, labels)
}

func TestPlainTagsAppliesTheMapKeyCollisionRule(t *testing.T) {
	var document yaml.Node
	require.NoError(t, yaml.Unmarshal([]byte("? !env KEY\n: from_tag\n'!env KEY': authored\n? !env OTHER\n: kept\n"), &document))
	assert.True(t, PlainTags(&document))
	out, err := yaml.Marshal(&document)
	require.NoError(t, err)
	var decoded map[string]any
	require.NoError(t, yaml.Unmarshal(out, &decoded), "the document has no duplicate keys:\n%s", out)
	assert.Equal(t, map[string]any{"!env KEY": "authored", "!env OTHER": "kept"}, decoded)

	// Plain applies the same rule to the equivalent Go map.
	values := map[string]any{"!env KEY": "authored", marker("!env", "KEY"): "from_tag", marker("!env", "OTHER"): "kept"}
	assert.Equal(t, decoded, PlainMap(values))
}
