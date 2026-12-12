package yamlsource

import (
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// fn is the Unevaluated value Public returns for an unevaluated function.
func fn(tag, argument string) Unevaluated {
	return Unevaluated{Tag: tag, Arg: argument}
}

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

func TestPublicConvertsNestedContainers(t *testing.T) {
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

	got := PublicMap(input)

	vars := got["vars"].(map[string]any)
	assert.Equal(t, fn("!terraform.output", "vpc vpc_id"), vars["vpc_id"])
	assert.Equal(t, fn("!env", "AWS_REGION"), vars["region"])
	assert.Equal(t, fn("!repo-root", ""), vars["root"], "a tag without an argument has an empty argument")
	assert.Equal(t, "dev", vars["stage"])
	assert.Equal(t, 3, vars["count"])
	assert.Equal(t, []any{fn("!env", "A"), "plain"}, vars["list"])
	// A typed string cannot hold an Unevaluated value: it holds the readable text.
	assert.Equal(t, map[string]string{"k": "!env B"}, vars["typed"], "typed containers keep their type")
	assert.Equal(t, []string{"!env C"}, vars["strings"])
	assert.Equal(t, "prefix-!env D-suffix", vars["embedded"], "a source inside text stays text")
	requireNoTransport(t, got)

	// The input is not modified.
	assert.True(t, strings.HasPrefix(input["vars"].(map[string]any)["region"].(string), "!atmos-yaml-source:"))
	// Changing the result does not reach the input.
	vars["stage"] = "changed"
	assert.Equal(t, "dev", input["vars"].(map[string]any)["stage"])
}

func TestPublicConvertsStructsAndPointers(t *testing.T) {
	record := &provenanceRecord{
		Name:    marker("!env", "NAME"),
		Values:  []string{"a", marker("!env", "VALUE")},
		Nested:  &provenanceRecord{Name: marker("!store", "ssm key")},
		Meta:    map[string]any{"source": marker("!include", "file.yaml")},
		private: marker("!env", "HIDDEN"),
	}

	got, ok := PublicMap(map[string]any{"sources": record, "label": label(marker("!env", "L"))})["sources"].(*provenanceRecord)
	require.True(t, ok, "the pointer type is preserved")

	assert.Equal(t, "!env NAME", got.Name)
	assert.Equal(t, []string{"a", "!env VALUE"}, got.Values)
	assert.Equal(t, "!store ssm key", got.Nested.Name)
	assert.Equal(t, fn("!include", "file.yaml"), got.Meta["source"], "a value of type any holds an Unevaluated value")
	assert.Equal(t, record.private, got.private, "unexported fields are copied unchanged")
	assert.NotSame(t, record, got, "a changed struct is copied")
	assert.True(t, strings.HasPrefix(record.Name, "!atmos-yaml-source:"), "the input struct is not modified")

	named := Public(label(marker("!env", "L")))
	assert.Equal(t, label("!env L"), named, "named string types keep their type")
}

func TestPublicReturnsUnchangedValuesAsIs(t *testing.T) {
	input := map[string]any{"a": "plain", "b": []any{1, "two"}, "c": []byte("bytes")}
	got := Public(input)
	assert.Equal(t, reflect.ValueOf(input).Pointer(), reflect.ValueOf(got).Pointer(), "no copy without a change")

	assert.Nil(t, Public(nil))
	assert.Nil(t, PublicMap(nil))
	assert.Equal(t, 42, Public(42))
	var nilMap map[string]any
	assert.Nil(t, PublicMap(map[string]any{"m": nilMap})["m"])
	assert.Equal(t, [2]string{"!env X", "y"}, Public([2]string{marker("!env", "X"), "y"}))
}

func TestPublicKeepsUnchangedNeighborsOfChangedValues(t *testing.T) {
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
	got := PublicMap(input)
	assert.Equal(t, fn("!env", "X"), got["source"])
	assert.Nil(t, got["nil"])
	assert.Equal(t, [2]string{"a", "b"}, got["array"])
	assert.Equal(t, record{Name: "plain"}, got["record"])
	assert.Equal(t, []string{}, got["empty"])
	assert.Equal(t, []byte("raw"), got["bytes"])
	assert.Equal(t, reflect.ValueOf(nested).Pointer(), reflect.ValueOf(got["nested"]).Pointer(), "an unchanged map is shared, not copied")
}

func TestPublicLeavesAuthoredFunctionStringsAlone(t *testing.T) {
	// A quoted expression is ordinary text and must not change: it stays a string, while the
	// unevaluated function with the same spelling becomes an Unevaluated value.
	assert.Equal(t, "!env AWS_REGION", Public("!env AWS_REGION"))
	assert.Equal(t, fn("!env", "AWS_REGION"), Public(marker("!env", "AWS_REGION")))
	got := PublicMap(map[string]any{"authored": "!env AWS_REGION", "function": marker("!env", "AWS_REGION")})
	assert.IsType(t, "", got["authored"])
	assert.IsType(t, Unevaluated{}, got["function"])
	// A marker from another process cannot be decoded and stays as text.
	foreign := strings.Replace(marker("!env", "X"), processID, "other-process", 2)
	assert.Equal(t, foreign, Public(foreign))
}

func TestPublicKeepsPointerCycles(t *testing.T) {
	type node struct {
		Name string
		Next *node
	}
	cycle := &node{Name: marker("!env", "CYCLE")}
	cycle.Next = cycle
	got, ok := Public(cycle).(*node)
	require.True(t, ok)
	assert.Equal(t, "!env CYCLE", got.Name)
	assert.Same(t, got, got.Next, "the copy has the same cycle")
	assert.NotSame(t, cycle, got)
	assert.Same(t, cycle, cycle.Next, "the input is unchanged")
}

func TestPublicConvertsBranchingPointerGraphsOnce(t *testing.T) {
	// Each node points back to itself through two fields: without identity tracking the
	// walk would branch at every level and never finish.
	type node struct {
		Name        string
		Left, Right *node
	}
	root := &node{Name: marker("!env", "ROOT")}
	root.Left, root.Right = root, root
	got, ok := Public(root).(*node)
	require.True(t, ok)
	assert.Equal(t, "!env ROOT", got.Name)
	assert.Same(t, got, got.Left)
	assert.Same(t, got, got.Right)

	shared := &node{Name: marker("!env", "SHARED")}
	pair := struct{ A, B *node }{A: shared, B: shared}
	converted := Public(pair).(struct{ A, B *node })
	assert.Same(t, converted.A, converted.B, "a value shared by two paths stays shared")
	assert.Equal(t, "!env SHARED", converted.A.Name)

	unchanged := &node{Name: "plain"}
	unchanged.Left = unchanged
	assert.Same(t, unchanged, Public(unchanged), "a cycle without sources is returned as is")
}

func TestPublicConvertsSourcesReachableOnlyThroughACycle(t *testing.T) {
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
			got, ok := Public(start).(*node)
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

func TestPublicConvertsDeepTrees(t *testing.T) {
	const depth = 1000
	leaf := map[string]any{"value": marker("!env", "DEEP")}
	tree := leaf
	for range depth {
		tree = map[string]any{"child": tree}
	}
	got := PublicMap(tree)
	for range depth {
		got = got["child"].(map[string]any)
	}
	assert.Equal(t, fn("!env", "DEEP"), got["value"])
}

func TestPublicKeepsMapCyclesAndSliceSharing(t *testing.T) {
	cyclic := map[string]any{"value": marker("!env", "M")}
	cyclic["self"] = cyclic
	got := PublicMap(cyclic)
	assert.Equal(t, fn("!env", "M"), got["value"])
	self, ok := got["self"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, reflect.ValueOf(got).Pointer(), reflect.ValueOf(self).Pointer(), "the copy has the same cycle")

	list := []any{marker("!env", "S")}
	pair := PublicMap(map[string]any{"a": list, "b": list})
	assert.Equal(t, []any{fn("!env", "S")}, pair["a"])
	assert.Equal(t, reflect.ValueOf(pair["a"]).Pointer(), reflect.ValueOf(pair["b"]).Pointer(), "a shared slice stays shared")
}

type stringPointer *string

func TestPublicPreservesDefinedPointerTypes(t *testing.T) {
	text := marker("!env", "P")
	var value stringPointer = &text
	got, ok := Public(value).(stringPointer)
	require.True(t, ok, "the defined pointer type is preserved")
	assert.Equal(t, "!env P", *got)
	assert.True(t, strings.HasPrefix(text, "!atmos-yaml-source:"), "the input is unchanged")
}

func TestPublicConvertsMapKeys(t *testing.T) {
	// A key is always text, and a value of type any holds an Unevaluated value.
	got := PublicMap(map[string]any{marker("!env", "KEY"): "value", "plain": marker("!env", "V")})
	assert.Equal(t, map[string]any{"!env KEY": "value", "plain": fn("!env", "V")}, got)

	typed := Public(map[any]any{marker("!env", "KEY"): marker("!env", "V")}).(map[any]any)
	assert.Equal(t, map[any]any{"!env KEY": fn("!env", "V")}, typed, "keys of type any are text too")

	withNilKey := Public(map[any]any{nil: marker("!env", "V")}).(map[any]any)
	assert.Equal(t, map[any]any{nil: fn("!env", "V")}, withNilKey, "a nil key is kept")
}

func TestPublicMapKeyCollisionsAreDeterministic(t *testing.T) {
	// An authored key that already reads "!env KEY" keeps its value.
	authored := PublicMap(map[string]any{"!env KEY": "authored", marker("!env", "KEY"): "transported"})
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
		assert.Equal(t, want, PublicMap(map[string]any{first: "first", second: "second"}))
	}
}

func TestPublicTagsKeepsFunctionTags(t *testing.T) {
	// yaml.Marshal indents by four spaces.
	const document = `vars:
    region: !env "AWS_REGION"
    vpc_id: !terraform.output "vpc vpc_id"
    labels: !ci.labels [a, b]
    count: !!int "3"
    name: dev
`
	var node yaml.Node
	require.NoError(t, yaml.Unmarshal([]byte(document), &node))

	assert.False(t, PublicTags(&node), "a document without the transport is unchanged")
	out, err := yaml.Marshal(&node)
	require.NoError(t, err)
	assert.Equal(t, document, string(out))

	assert.False(t, PublicTags(nil))
}

func TestPublicTagsConvertsEmbeddedSources(t *testing.T) {
	var document yaml.Node
	embedded := "prefix-" + marker("!env", "X") + "-suffix"
	require.NoError(t, document.Encode(map[string]any{"name": embedded, "plain": "text"}))

	assert.True(t, PublicTags(&document))
	var decoded map[string]any
	require.NoError(t, document.Decode(&decoded))
	assert.Equal(t, map[string]any{"name": "prefix-!env X-suffix", "plain": "text"}, decoded)

	var unchanged yaml.Node
	require.NoError(t, unchanged.Encode(map[string]any{"plain": "text"}))
	assert.False(t, PublicTags(&unchanged), "a document without sources reports no change")
}

func TestPublicTagsRestoresWholeSources(t *testing.T) {
	// A scalar that is exactly one source becomes its tagged node, as RestoreTags writes it.
	var document yaml.Node
	require.NoError(t, document.Encode(map[string]any{
		"region": marker("!env", "AWS_REGION"),
		"labels": (Source{Tag: "!ci.labels", Argument: "[a, b]", Sequence: true}).Encode(),
	}))
	assert.True(t, PublicTags(&document))
	out, err := yaml.Marshal(&document)
	require.NoError(t, err)
	assert.Equal(t, "labels: !ci.labels [a, b]\nregion: !env \"AWS_REGION\"\n", string(out))
}

func TestPublicMarshalsLikeRestoreTags(t *testing.T) {
	// The CLI restores sources as real tags; the Unevaluated values Public returns must marshal
	// to exactly the same YAML.
	values := map[string]any{
		"region":  marker("!env", "AWS_REGION"),
		"root":    marker("!repo-root", ""),
		"labels":  (Source{Tag: "!ci.labels", Argument: "[a, b]", Sequence: true}).Encode(),
		"list":    []any{marker("!store", "ssm /path key"), "plain"},
		"quoted":  "!env QUOTED",
		"wrapped": "prefix-" + marker("!env", "X"),
	}
	var restored yaml.Node
	require.NoError(t, restored.Encode(values))
	RestoreTags(&restored)
	PublicTags(&restored)
	want, err := yaml.Marshal(&restored)
	require.NoError(t, err)

	got, err := yaml.Marshal(Public(values))
	require.NoError(t, err)
	assert.Equal(t, string(want), string(got))
	assert.Contains(t, string(got), "region: !env \"AWS_REGION\"")
	assert.Contains(t, string(got), "quoted: '!env QUOTED'", "an authored string stays a quoted string")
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

func TestPublicConvertsFieldsPromotedThroughUnexportedEmbeds(t *testing.T) {
	record := Record{hidden: hidden{Name: marker("!env", "NAME"), inner: marker("!env", "PRIVATE")}, Label: "plain"}
	got, ok := Public(record).(Record)
	require.True(t, ok)
	assert.Equal(t, "!env NAME", got.Name, "the promoted field is converted")
	assert.Equal(t, record.inner, got.inner, "unexported fields are copied unchanged")
	assert.Equal(t, "plain", got.Label)
	assert.True(t, strings.HasPrefix(record.Name, "!atmos-yaml-source:"), "the input is unchanged")

	// A source reachable only through the promoted field is found by the index too.
	pointer, ok := Public(&record).(*Record)
	require.True(t, ok)
	assert.Equal(t, "!env NAME", pointer.Name)
}

func TestPublicConvertsSourcesNestedInArguments(t *testing.T) {
	// An unevaluated !template whose argument interpolated an !env value.
	nested := (Source{Tag: "!template", Argument: "prefix-" + marker("!env", "AWS_REGION")}).Encode()
	assert.Equal(t, fn("!template", "prefix-!env AWS_REGION"), Public(nested))
	assert.Equal(t, map[string]any{"v": fn("!template", "prefix-!env AWS_REGION")}, PublicMap(map[string]any{"v": nested}))
	// Expression keeps the nested source for explicit evaluators.
	assert.Contains(t, Expression(nested), "atmos-yaml-source")
	assert.Equal(t, "!env QUOTED", Public("!env QUOTED"), "an authored expression is unchanged")
}

func TestPublicTagsCleansSourcesInsideTaggedArguments(t *testing.T) {
	scalar := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!template", Value: "prefix-" + marker("!env", "X")}
	assert.True(t, PublicTags(scalar))
	assert.Equal(t, "!template", scalar.Tag, "the function tag is kept")
	assert.Equal(t, "prefix-!env X", scalar.Value)

	sequence := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!ci.labels", Style: yaml.FlowStyle, Content: []*yaml.Node{
		{Kind: yaml.ScalarNode, Tag: "!!str", Value: "team-" + marker("!env", "TEAM")},
		{Kind: yaml.ScalarNode, Tag: "!!str", Value: "it's"},
	}}
	assert.True(t, PublicTags(sequence))
	assert.Equal(t, "!ci.labels", sequence.Tag)
	out, err := yaml.Marshal(sequence)
	require.NoError(t, err)
	assert.Equal(t, "!ci.labels [team-!env TEAM, it's]\n", string(out))
}

func TestPublicTagsAppliesTheMapKeyCollisionRule(t *testing.T) {
	// Keys that become text follow Public's map rule: an authored key keeps its entry, and a
	// converted key never duplicates another key.
	embedded := "k-" + marker("!env", "KEY")
	other := "k-" + marker("!env", "OTHER")
	var document yaml.Node
	require.NoError(t, document.Encode(map[string]any{embedded: "converted", "k-!env KEY": "authored", other: "kept"}))
	assert.True(t, PublicTags(&document))
	out, err := yaml.Marshal(&document)
	require.NoError(t, err)
	var decoded map[string]any
	require.NoError(t, yaml.Unmarshal(out, &decoded), "the document has no duplicate keys:\n%s", out)
	assert.Equal(t, map[string]any{"k-!env KEY": "authored", "k-!env OTHER": "kept"}, decoded)

	// Public applies the same rule to the equivalent Go map.
	assert.Equal(t, decoded, PublicMap(map[string]any{embedded: "converted", "k-!env KEY": "authored", other: "kept"}))

	// A tagged key keeps its tag and never collides with an authored string key.
	var tagged yaml.Node
	require.NoError(t, yaml.Unmarshal([]byte("? !env KEY\n: from_tag\n'!env KEY': authored\n"), &tagged))
	assert.False(t, PublicTags(&tagged))
	assert.Len(t, tagged.Content[0].Content, 4, "both entries are kept")

	// Two sources for the same tagged key (kept apart by their positions while merging) restore
	// to the same tagged key: the first in document order is kept, so the document stays valid.
	var repeated yaml.Node
	require.NoError(t, yaml.Unmarshal([]byte("? !env KEY\n: first\n? !env KEY\n: second\nplain: kept\n"), &repeated))
	assert.True(t, PublicTags(&repeated))
	out, err = yaml.Marshal(&repeated)
	require.NoError(t, err)
	assert.Equal(t, "!env KEY: first\nplain: kept\n", string(out))
}

// countingKey is a map key whose String method records each call.
type countingKey struct {
	Label any
	calls *int
}

func (k countingKey) String() string {
	*k.calls++
	return "counted"
}

func TestPublicDoesNotCallMethodsOfMapKeys(t *testing.T) {
	calls := 0
	unchanged := countingKey{Label: "plain", calls: &calls}
	converted := countingKey{Label: marker("!env", "KEY"), calls: &calls}
	input := map[countingKey]any{unchanged: marker("!env", "VALUE"), converted: "value"}

	out := Public(input).(map[countingKey]any)

	assert.Zero(t, calls, "converting a map must not run methods of its keys")
	assert.Equal(t, fn("!env", "VALUE"), out[unchanged], "the unchanged key's value is converted")
	key := countingKey{Label: fn("!env", "KEY"), calls: &calls}
	assert.Equal(t, "value", out[key], "the converted key holds the public value")
	assert.Len(t, input, 2)
	assert.Equal(t, marker("!env", "VALUE"), input[unchanged], "the input is not modified")
}

func TestKeyOrderSpellsKeysWithoutMethods(t *testing.T) {
	calls := 0
	value := 7
	tests := map[string]struct {
		key  any
		want string
	}{
		"string":        {key: "b", want: "b"},
		"bool":          {key: true, want: "true"},
		"int":           {key: -3, want: "-3"},
		"uint":          {key: uint8(4), want: "4"},
		"float":         {key: 1.5, want: "1.5"},
		"complex":       {key: complex(1, 2), want: "(1+2i)"},
		"array":         {key: [2]int{1, 2}, want: "{1 2}"},
		"struct":        {key: countingKey{Label: "x", calls: &calls}, want: "{x 0x"},
		"nil interface": {key: [1]any{}, want: "{nil}"},
		"pointer":       {key: &value, want: "0x"},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			got := keyOrder(reflect.ValueOf(test.key))
			assert.True(t, strings.HasPrefix(got, test.want), "keyOrder = %q, want prefix %q", got, test.want)
		})
	}
	assert.Zero(t, calls)
}
