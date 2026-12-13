package config

import (
	"testing"

	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/function/literalsource"
	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestValidateStaticStackNamePartialVarsDelimiters(t *testing.T) {
	config := &schema.AtmosConfiguration{}
	config.Templates.Settings.Delimiters = []string{"[[", "]]"}
	vars := map[string]any{"stage": "dev"}
	require.NoError(t, ValidateStaticStackNamePartialVars(config, `{{ .vars.unknown }}-[[ "stage" | index .vars ]]`, "manifest.yaml", vars))
	require.ErrorIs(t, ValidateStaticStackNamePartialVars(config, `[[ "unknown" | index .vars ]]`, "manifest.yaml", vars), errUtils.ErrTemplateEvaluation)
	require.ErrorIs(t, ValidateStaticStackNamePartialVars(config, "[[ len .vars ]]", "manifest.yaml", vars), errUtils.ErrTemplateEvaluation)
	config.Edition = "2026-12-12"
	require.NoError(t, ValidateStaticStackNamePartialVars(config, "[[ .vars.unknown ]]-{{ .vars.stage }}", "manifest.yaml", vars))
	require.ErrorIs(t, ValidateStaticStackNamePartialVars(config, "{{ .vars.unknown }}", "manifest.yaml", vars), errUtils.ErrTemplateEvaluation)
}

func TestValidateStaticStackNamePartialVars(t *testing.T) {
	vars := map[string]any{
		"stage": literalsource.Encode("{{ literal }}"),
		"nil":   nil,
		"other": (yamlsource.Source{Tag: "!env", Argument: "UNUSED"}).Encode(),
	}
	for _, source := range []string{
		"constant",
		"{{ .vars.stage }}",
		"{{ .vars.nil }}",
		"{{ index .vars \"stage\" }}",
		"{{ \"stage\" | index .vars }}",
		"{{ \"stage\" | index . \"vars\" }}",
		"{{ index . \"vars\" \"stage\" }}",
		"{{ (index . \"vars\").stage }}",
		"{{ (.vars).stage }}",
		"{{ $stage := .vars.stage }}{{ with .metadata }}{{ $stage }}{{ else }}{{ $.vars.stage }}{{ end }}",
		"{{ with .metadata }}{{ .vars.missing }}{{ end }}",
		"{{ .settings.dynamic }}{{ len .metadata }}",
		"{{ define \"name\" }}{{ . }}{{ end }}{{ template \"name\" .vars.stage }}",
	} {
		t.Run(source, func(t *testing.T) {
			require.NoError(t, ValidateStaticStackNamePartialVars(nil, source, "manifest.yaml", vars))
		})
	}
}

func TestValidateStaticStackNamePartialVarsRejectsUnknownReads(t *testing.T) {
	vars := map[string]any{"stage": "dev"}
	for _, source := range []string{
		"{{ .vars.missing }}",
		"{{ index .vars \"missing\" }}",
		"{{ \"missing\" | index .vars }}",
		"{{ .metadata.key | index .vars }}",
		"{{ index .vars .metadata.key }}",
		"{{ len .vars }}",
		"{{ .vars | len }}",
		"{{ if .vars }}yes{{ end }}",
		"{{ with .vars }}{{ .stage }}{{ end }}",
		"{{ range .vars }}{{ . }}{{ end }}",
		"{{ printf \"%v\" . }}",
		"{{ len $ }}",
		"{{ $vars := .vars }}{{ len $vars }}",
		"{{ $root := . }}{{ with .metadata }}{{ $root.vars.missing }}{{ end }}",
		"{{ with .metadata }}{{ $.vars.missing }}{{ end }}",
		"{{ with .metadata }}{{ .vars.missing }}{{ else }}{{ .vars.missing }}{{ end }}",
		"{{ define \"name\" }}{{ len . }}{{ end }}{{ template \"name\" .vars }}",
		"{{ .vars. }}",
	} {
		t.Run(source, func(t *testing.T) {
			err := ValidateStaticStackNamePartialVars(nil, source, "manifest.yaml", vars)
			require.ErrorIs(t, err, errUtils.ErrTemplateEvaluation)
			require.ErrorContains(t, err, "manifest.yaml")
		})
	}
}
