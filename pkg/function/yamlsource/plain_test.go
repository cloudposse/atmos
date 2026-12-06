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

func TestPlainLeavesAuthoredFunctionStringsAlone(t *testing.T) {
	// A quoted expression is ordinary text and must not change.
	assert.Equal(t, "!env AWS_REGION", Plain("!env AWS_REGION"))
	// A marker from another process cannot be decoded and stays as text.
	foreign := strings.Replace(marker("!env", "X"), processID, "other-process", 2)
	assert.Equal(t, foreign, Plain(foreign))
}

func TestPlainStopsAtPointerCycles(t *testing.T) {
	type node struct {
		Name string
		Next *node
	}
	cycle := &node{Name: marker("!env", "CYCLE")}
	cycle.Next = cycle
	got, ok := Plain(cycle).(*node)
	require.True(t, ok)
	assert.Equal(t, "!env CYCLE", got.Name)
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

	PlainTags(&document)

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

	PlainTags(nil)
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
