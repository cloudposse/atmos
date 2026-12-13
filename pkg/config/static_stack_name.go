package config

import (
	"bytes"
	"fmt"
	"strings"
	"text/template"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/function/literalsource"
	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/template/delimiters"
	u "github.com/cloudposse/atmos/pkg/utils"
)

// RenderStaticStackName renders merged fields with the same delimiters as
// runtime stack naming. Only pure Go built-ins are available.
func RenderStaticStackName(config *schema.AtmosConfiguration, source, file string, section map[string]any) (string, error) {
	defer perf.Track(config, "config.RenderStaticStackName")()

	tmpl, err := parseStaticStackName(config, source, file)
	if err != nil {
		return "", err
	}
	inputs, err := staticStackNameInputs(config)
	if err != nil {
		return "", err
	}
	inputs.section = section
	if inputs.unresolvedNode(tmpl.Root) {
		return "", staticStackNameError(file, errUtils.ErrTemplateEvaluation)
	}
	var output bytes.Buffer
	if err := tmpl.Execute(&output, literalsource.RestoreMap(section)); err != nil {
		return "", staticStackNameError(file, err)
	}
	if yamlsource.Contains(output.String()) {
		return "", staticStackNameError(file, errUtils.ErrTemplateEvaluation)
	}
	return output.String(), nil
}

// ValidateStaticStackNamePartialVars checks that a name template can read from
// vars even when additional top-level keys may exist. It checks both arms of
// template branches and leaves value validation to the caller.
func ValidateStaticStackNamePartialVars(config *schema.AtmosConfiguration, source, file string, vars map[string]any) error {
	tmpl, err := parseStaticStackName(config, source, file)
	if err != nil {
		return err
	}
	inputs := staticNameInputs{
		partialVars: true,
		section:     map[string]any{"vars": vars},
	}
	if inputs.unresolvedNode(tmpl.Root) {
		return staticStackNameError(file, errUtils.ErrTemplateEvaluation)
	}
	return nil
}

func parseStaticStackName(config *schema.AtmosConfiguration, source, file string) (*template.Template, error) {
	delims, err := delimiters.ForStackName(config)
	if err != nil {
		return nil, err
	}
	tmpl, err := delims.Apply(template.New("static-stack-name")).Option("missingkey=error").Parse(source)
	if err != nil {
		return nil, staticStackNameError(file, err)
	}
	return tmpl, nil
}

func staticStackNameError(file string, err error) error {
	return fmt.Errorf("%w: cannot determine stack name for %q without evaluating dynamic expressions: %w", errUtils.ErrTemplateEvaluation, file, err)
}

// StaticStackManifestName restores literal names and refuses unresolved expressions,
// whose unknown result could otherwise hide a matching stack from validation.
func StaticStackManifestName(config *schema.AtmosConfiguration, file, name string) (string, error) {
	defer perf.Track(config, "config.StaticStackManifestName")()

	if literal, ok := literalsource.Decode(name); ok {
		return literal, nil
	}
	inputs, err := staticStackNameInputs(config)
	if err != nil {
		return "", err
	}
	if inputs.unresolvedValue(name) {
		return "", fmt.Errorf("%w: cannot determine stack name for %q without evaluating dynamic expressions", errUtils.ErrTemplateEvaluation, file)
	}
	return name, nil
}

// ValidateStaticStackNamePattern checks only fields consumed by the legacy pattern.
// Literal fields remain data; unused dynamic variables do not affect the name.
func ValidateStaticStackNamePattern(config *schema.AtmosConfiguration, file string, vars map[string]any) error {
	defer perf.Track(config, "config.ValidateStaticStackNamePattern")()

	for _, part := range strings.Split(config.Stacks.NamePattern, "-") {
		switch part {
		case "{namespace}", "{tenant}", "{environment}", "{stage}":
			if value, ok := vars[strings.Trim(part, "{}")].(string); ok {
				if _, err := StaticStackManifestName(config, file, value); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func staticStackNameInputs(config *schema.AtmosConfiguration) (staticNameInputs, error) {
	delims, err := delimiters.Parse(config.Templates.Settings.Delimiters)
	if err != nil {
		return staticNameInputs{}, err
	}
	explicit, err := u.ExplicitYAMLTags(config)
	if err != nil {
		return staticNameInputs{}, err
	}
	return staticNameInputs{delims: delims, legacyFunctions: !explicit}, nil
}
