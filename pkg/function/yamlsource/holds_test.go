package yamlsource

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// hiddenHolder keeps a string in an unexported field, which Public does not convert.
type hiddenHolder struct {
	value string
}

func TestHoldsTransport(t *testing.T) {
	t.Parallel()
	source := marker("!env", "X")
	cyclic := map[string]any{"plain": "text"}
	cyclic["self"] = cyclic
	shared := []any{"a", "b"}
	tests := map[string]struct {
		value any
		want  bool
	}{
		"nil":                       {value: nil, want: false},
		"plain map":                 {value: map[string]any{"a": []any{"b", 1}}, want: false},
		"source in a map value":     {value: map[string]any{"a": source}, want: true},
		"source in a map key":       {value: map[any]any{source: 1}, want: true},
		"source embedded in text":   {value: []any{"prefix-" + source}, want: true},
		"source in an unexported":   {value: &hiddenHolder{value: source}, want: true},
		"plain unexported":          {value: hiddenHolder{value: "text"}, want: false},
		"source in an array":        {value: [2]any{"a", source}, want: true},
		"cycle without a source":    {value: cyclic, want: false},
		"shared slices":             {value: map[string]any{"x": shared, "y": shared}, want: false},
		"unevaluated value":         {value: Unevaluated{Tag: "!env", Arg: "X"}, want: false},
		"pointer to pointer source": {value: func() any { s := source; p := &s; return &p }(), want: true},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, test.want, HoldsTransport(test.value))
		})
	}
}
