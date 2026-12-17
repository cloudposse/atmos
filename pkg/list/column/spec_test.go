package column

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestParseSpec(t *testing.T) {
	tests := []struct {
		name     string
		spec     string
		expected Config
	}{
		{name: "empty", spec: "", expected: Config{}},
		{name: "whitespace only", spec: "   ", expected: Config{}},
		{name: "simple field", spec: "component", expected: Config{Name: "Component", Value: "{{ .component }}"}},
		{name: "simple field trimmed", spec: "  stack  ", expected: Config{Name: "Stack", Value: "{{ .stack }}"}},
		{name: "named template", spec: "Comp={{ .component }}", expected: Config{Name: "Comp", Value: "{{ .component }}"}},
		{name: "named bare field", spec: "Where=stack", expected: Config{Name: "Where", Value: "{{ .stack }}"}},
		{name: "named with whitespace", spec: " Name = {{ .field }} ", expected: Config{Name: "Name", Value: "{{ .field }}"}},
		{name: "equals inside template", spec: "Check={{ if eq .a .b }}y{{ end }}", expected: Config{Name: "Check", Value: "{{ if eq .a .b }}y{{ end }}"}},
		{name: "empty name", spec: "={{ .component }}", expected: Config{}},
		{name: "empty name with spaces", spec: "  = stack", expected: Config{}},
		{name: "literal text is not wrapped", spec: "Reason=manual-review", expected: Config{Name: "Reason", Value: "manual-review"}},
		{name: "dotted field path is wrapped", spec: "Dep=settings.depends_on", expected: Config{Name: "Dep", Value: "{{ .settings.depends_on }}"}},
		{name: "unicode field path is wrapped", spec: "Team=vars.équipe", expected: Config{Name: "Team", Value: "{{ .vars.équipe }}"}},
		{name: "empty value renders whole row", spec: "Name=", expected: Config{Name: "Name", Value: "{{ . }}"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.expected, ParseSpec(tc.spec))
		})
	}
}

func TestParseSpecs(t *testing.T) {
	t.Run("nil input returns nil", func(t *testing.T) {
		assert.Nil(t, ParseSpecs(nil))
	})

	t.Run("only invalid specs return nil", func(t *testing.T) {
		assert.Nil(t, ParseSpecs([]string{"", "  ", "=value"}))
	})

	t.Run("invalid specs are dropped and order is kept", func(t *testing.T) {
		result := ParseSpecs([]string{"component", "", "Where=stack", "=value", "Type={{ .component_type }}"})
		assert.Equal(t, []Config{
			{Name: "Component", Value: "{{ .component }}"},
			{Name: "Where", Value: "{{ .stack }}"},
			{Name: "Type", Value: "{{ .component_type }}"},
		}, result)
	})
}

func TestParseSpecsForFields(t *testing.T) {
	fields := []string{"component", "stack", "settings"}

	result := ParseSpecsForFields([]string{
		"component",
		"Where=stack",
		"Dep=settings.depends_on",
		"Reason=manual",
		"Dotted=unknown.path",
		"Tpl={{ .manual }}",
		"=x",
	}, fields)

	assert.Equal(t, []Config{
		{Name: "Component", Value: "{{ .component }}"},
		{Name: "Where", Value: "{{ .stack }}"},
		{Name: "Dep", Value: "{{ .settings.depends_on }}"},
		{Name: "Reason", Value: "manual"},
		{Name: "Dotted", Value: "unknown.path"},
		{Name: "Tpl", Value: "{{ .manual }}"},
	}, result)

	assert.Nil(t, ParseSpecsForFields([]string{"=x"}, fields))
}
