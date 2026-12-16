package template

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/template/delimiters"
)

func TestInspectFieldAccess(t *testing.T) {
	custom := delimiters.Delimiters{Left: "[[", Right: "]]"}
	tests := []struct {
		name         string
		template     string
		delims       delimiters.Delimiters
		wantRefs     []string
		wantIndirect bool
	}{
		{name: "no template", template: "plain", delims: delimiters.Default()},
		{name: "direct field references only", template: "{{ .locals.name }}-{{ .vars.stage }}", delims: delimiters.Default(), wantRefs: []string{"locals.name", "vars.stage"}},
		{name: "repeated direct reference", template: "{{ .locals.name }}{{ .locals.name }}", delims: delimiters.Default(), wantRefs: []string{"locals.name"}},
		{name: "a function the parser does not know", template: "{{ upper .locals.name }}", delims: delimiters.Default(), wantRefs: []string{"locals.name"}},
		{name: "a namespaced function", template: `{{ (atmos.Component "vpc" .stack).outputs.id }}-{{ .locals.name }}`, delims: delimiters.Default(), wantRefs: []string{"stack", "locals.name"}},
		{name: "index over the section", template: `{{ index .locals "name" }}`, delims: delimiters.Default(), wantRefs: []string{"locals"}, wantIndirect: true},
		{name: "root variable access", template: "{{ $.locals.name }}", delims: delimiters.Default(), wantIndirect: true},
		{name: "named variable access", template: "{{ $scope := . }}{{ $scope.locals.name }}", delims: delimiters.Default(), wantIndirect: true},
		{name: "variable name with index", template: `{{ $n := "name" }}{{ index .locals $n }}`, delims: delimiters.Default(), wantRefs: []string{"locals"}, wantIndirect: true},
		{name: "quoted text that looks like an access", template: `{{ printf "x.locals.name-%s" .vars.stage }}`, delims: delimiters.Default(), wantRefs: []string{"vars.stage"}},
		{name: "a different section by variable", template: "{{ $.vars.stage }}", delims: delimiters.Default()},
		{name: "inside a conditional", template: `{{ if .vars.on }}{{ index .locals "name" }}{{ end }}`, delims: delimiters.Default(), wantRefs: []string{"vars.on", "locals"}, wantIndirect: true},
		{name: "inside a defined template", template: `{{ define "x" }}{{ .locals.name }}{{ end }}{{ template "x" . }}`, delims: delimiters.Default(), wantRefs: []string{"locals.name"}},
		{name: "index over the root map", template: `{{ index . "locals" "name" }}`, delims: delimiters.Default(), wantIndirect: true},
		{name: "index over the root variable", template: `{{ index $ "locals" "name" }}`, delims: delimiters.Default(), wantIndirect: true},
		{name: "index over the root map in a pipeline", template: `{{ index . "locals" | toJson }}`, delims: delimiters.Default(), wantIndirect: true},
		{name: "index over the root map for another section", template: `{{ index . "vars" "stage" }}`, delims: delimiters.Default()},
		{name: "index over a field is not root access", template: `{{ index .vars "locals" }}`, delims: delimiters.Default(), wantRefs: []string{"vars"}},
		{name: "index with a single argument", template: `{{ index . }}`, delims: delimiters.Default()},
		{name: "custom delimiters", template: "[[ upper .locals.name ]]-[[ $.locals.other ]]", delims: custom, wantRefs: []string{"locals.name"}, wantIndirect: true},
		{name: "custom delimiters with quoted text", template: `[[ printf "%s" ".locals.name" ]]`, delims: custom},
		{name: "default delimiters are text with custom delimiters", template: "{{ .locals.name }}", delims: custom},
		{name: "the zero value uses the default delimiters", template: "{{ .locals.name }}", wantRefs: []string{"locals.name"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := InspectFieldAccess(tc.template, tc.delims, "locals")
			require.NoError(t, err)
			refs := make([]string, 0, len(got.Refs))
			for _, ref := range got.Refs {
				refs = append(refs, ref.String())
			}
			assert.ElementsMatch(t, tc.wantRefs, refs)
			assert.Equal(t, tc.wantIndirect, got.Indirect)
		})
	}

	t.Run("a template that does not parse is an error", func(t *testing.T) {
		_, err := InspectFieldAccess("{{ .locals.name }", delimiters.Default(), "locals")
		require.ErrorIs(t, err, errUtils.ErrTemplateParse)
	})
}
