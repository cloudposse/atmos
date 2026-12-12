package exec

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

// componentSectionWithTags returns a component section carrying
// metadata.tags/metadata.labels plus a default-identity auth section, so that
// resolveComponentAuthManager's own hasDefaultIdentity gate (see
// describe_stacks_component_processor.go) does not itself short-circuit before
// the auth resolver spy is reached — matching componentSectionWithAuth's shape.
func componentSectionWithTags(tags []any, labels map[string]any) map[string]any {
	metadata := map[string]any{}
	if tags != nil {
		metadata["tags"] = tags
	}
	if labels != nil {
		metadata["labels"] = labels
	}
	section := componentSectionWithAuth(authSectionWithDefault())
	section["metadata"] = metadata
	return section
}

// TestProcessComponentEntry_TagsLabelsOutOfScopeSkipsAuth verifies that a
// component excluded by --tags/--labels never triggers per-component auth
// resolution — generalizing TestProcessComponentEntry_OutOfScopeSkipsAuth (the
// -s early-skip) to the tags/labels early-skip gate. Both must run before
// resolveComponentAuthManager so a mismatched component in an unreachable
// account never authenticates. See
// docs/fixes/2026-07-25-scope-before-evaluate-labels-tags-list-dependencies.md.
func TestProcessComponentEntry_TagsLabelsOutOfScopeSkipsAuth(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		tagsFilter   []string
		labelsFilter map[string]string
		componentTag []any
		componentLbl map[string]any
	}{
		{
			name:         "tags_mismatch",
			tagsFilter:   []string{"prod"},
			componentTag: []any{"dev"},
		},
		{
			name:         "labels_mismatch",
			labelsFilter: map[string]string{"team": "platform"},
			componentLbl: map[string]any{"team": "other"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// The spy returns an error, so if the resolver were invoked the call would
			// surface as a non-nil error from processComponentEntry. An out-of-scope
			// component must skip it entirely.
			spy := &componentAuthResolverSpy{
				returnMgr: nil,
				returnErr: assert.AnError,
			}

			componentSection := componentSectionWithTags(tc.componentTag, tc.componentLbl)
			allTypeComponents := map[string]any{"test-component": componentSection}
			p := &describeStacksProcessor{
				atmosConfig:           &schema.AtmosConfiguration{},
				tagsFilter:            tc.tagsFilter,
				labelsFilter:          tc.labelsFilter,
				processTemplates:      true,
				processYamlFunctions:  false,
				componentAuthResolver: spy.resolver(),
				finalStacksMap:        make(map[string]any),
			}

			err := p.processComponentEntry(
				"test-stack",
				"",
				"helmfile",
				"test-component",
				componentSection,
				allTypeComponents,
				processComponentTypeOpts{},
			)

			require.NoError(t, err, "tags/labels-excluded component must be skipped without error")
			require.EqualValues(t, 0, spy.calls.Load(), "per-component auth must not run for a tags/labels-excluded component")
			assert.Empty(t, p.finalStacksMap, "no entry should be created for an excluded component")
		})
	}
}

// TestProcessComponentEntry_TagsLabelsInScopeResolvesAuth is the positive
// counterpart: a component matching the tags/labels filter proceeds to normal
// auth resolution (the spy IS invoked).
func TestProcessComponentEntry_TagsLabelsInScopeResolvesAuth(t *testing.T) {
	t.Parallel()

	spy := &componentAuthResolverSpy{returnErr: nil}
	componentSection := componentSectionWithTags([]any{"prod"}, nil)
	allTypeComponents := map[string]any{"test-component": componentSection}
	p := &describeStacksProcessor{
		atmosConfig:           &schema.AtmosConfiguration{},
		tagsFilter:            []string{"prod"},
		processTemplates:      true,
		processYamlFunctions:  false,
		componentAuthResolver: spy.resolver(),
		finalStacksMap:        make(map[string]any),
	}

	err := p.processComponentEntry(
		"test-stack",
		"",
		"helmfile",
		"test-component",
		componentSection,
		allTypeComponents,
		processComponentTypeOpts{},
	)

	require.NoError(t, err)
	require.EqualValues(t, 1, spy.calls.Load(), "per-component auth must run for a tags-matched component")
}

// TestProcessComponentEntry_TagsLabelsTemplatedMetadataFallsThroughToAuth
// verifies the decidable=false safety net: when metadata.tags/metadata.labels
// contain an unresolved template marker, the early gate must NOT skip the
// component — it falls through to full evaluation (auth resolver runs) so a
// possible false-exclusion never silently drops a real dependency. Correctness
// is preserved at the cost of the perf optimization for that one component;
// pkg/scheduler/adapters/terraform.go's post-filter remains authoritative.
func TestProcessComponentEntry_TagsLabelsTemplatedMetadataFallsThroughToAuth(t *testing.T) {
	t.Parallel()

	spy := &componentAuthResolverSpy{returnErr: nil}
	componentSection := componentSectionWithTags([]any{"{{ .vars.missing_stage }}"}, nil)
	allTypeComponents := map[string]any{"test-component": componentSection}
	p := &describeStacksProcessor{
		atmosConfig:           &schema.AtmosConfiguration{},
		tagsFilter:            []string{"prod"},
		processTemplates:      true,
		processYamlFunctions:  false,
		componentAuthResolver: spy.resolver(),
		finalStacksMap:        make(map[string]any),
	}

	err := p.processComponentEntry(
		"test-stack",
		"",
		"helmfile",
		"test-component",
		componentSection,
		allTypeComponents,
		processComponentTypeOpts{},
	)

	require.NoError(t, err)
	require.EqualValues(t, 1, spy.calls.Load(), "templated selector metadata must fall through to full evaluation, not be skipped")
}

func TestProcessComponentEntry_TagsLabelsResolvableTemplateSkipsAuth(t *testing.T) {
	t.Parallel()

	spy := &componentAuthResolverSpy{
		returnMgr: nil,
		returnErr: assert.AnError,
	}
	componentSection := componentSectionWithTags(nil, map[string]any{
		"tier": "service-{{ .vars.deployment_requirements.stage }}",
	})
	componentSection["vars"] = map[string]any{
		"deployment_requirements": map[string]any{"stage": "production"},
	}
	allTypeComponents := map[string]any{"test-component": componentSection}
	p := &describeStacksProcessor{
		atmosConfig:           &schema.AtmosConfiguration{},
		labelsFilter:          map[string]string{"tier": "service-development"},
		processTemplates:      true,
		processYamlFunctions:  false,
		componentAuthResolver: spy.resolver(),
		finalStacksMap:        make(map[string]any),
	}

	err := p.processComponentEntry(
		"test-stack",
		"",
		"helmfile",
		"test-component",
		componentSection,
		allTypeComponents,
		processComponentTypeOpts{},
	)

	require.NoError(t, err, "a templated label resolving outside the selection must be skipped without error")
	require.EqualValues(t, 0, spy.calls.Load(), "the resolved out-of-scope label must not initialize auth")
	assert.Empty(t, p.finalStacksMap, "no entry should be created for a resolved out-of-scope label")
}

// TestProcessComponentEntry_TemplatedScalarLabelsFallsThroughToAuth is the
// regression test for the wrongful-exclusion edge: metadata.labels that is a
// templated SCALAR (whole-manifest rendering may re-parse it into a map — the
// gate cannot reproduce that) must be undecidable and fall through to full
// evaluation, not collapse to an empty narrowed map and a decidable non-match.
func TestProcessComponentEntry_TemplatedScalarLabelsFallsThroughToAuth(t *testing.T) {
	t.Parallel()

	spy := &componentAuthResolverSpy{returnErr: nil}
	componentSection := componentSectionWithTags(nil, nil)
	metadata := componentSection["metadata"].(map[string]any)
	metadata["labels"] = "{{ toJson .vars.labels }}"
	allTypeComponents := map[string]any{"test-component": componentSection}
	p := &describeStacksProcessor{
		atmosConfig:           &schema.AtmosConfiguration{},
		labelsFilter:          map[string]string{"env": "prod"},
		processTemplates:      true,
		processYamlFunctions:  false,
		componentAuthResolver: spy.resolver(),
		finalStacksMap:        make(map[string]any),
	}

	err := p.processComponentEntry(
		"test-stack",
		"",
		"helmfile",
		"test-component",
		componentSection,
		allTypeComponents,
		processComponentTypeOpts{},
	)

	require.NoError(t, err)
	require.EqualValues(t, 1, spy.calls.Load(),
		"a templated scalar labels value must fall through to full evaluation, not be wrongly excluded")
}

// TestProcessComponentEntry_TemplatedLabelKeyFallsThroughToAuth: a templated
// label KEY may render to the requested key, so the gate must treat the map as
// undecidable instead of missing it in a literal-key lookup.
func TestProcessComponentEntry_TemplatedLabelKeyFallsThroughToAuth(t *testing.T) {
	t.Parallel()

	spy := &componentAuthResolverSpy{returnErr: nil}
	componentSection := componentSectionWithTags(nil, map[string]any{
		"{{ .vars.env_key }}": "prod",
	})
	allTypeComponents := map[string]any{"test-component": componentSection}
	p := &describeStacksProcessor{
		atmosConfig:           &schema.AtmosConfiguration{},
		labelsFilter:          map[string]string{"env": "prod"},
		processTemplates:      true,
		processYamlFunctions:  false,
		componentAuthResolver: spy.resolver(),
		finalStacksMap:        make(map[string]any),
	}

	err := p.processComponentEntry(
		"test-stack",
		"",
		"helmfile",
		"test-component",
		componentSection,
		allTypeComponents,
		processComponentTypeOpts{},
	)

	require.NoError(t, err)
	require.EqualValues(t, 1, spy.calls.Load(),
		"a templated label key must fall through to full evaluation, not be wrongly excluded")
}

func TestProcessComponentEntry_RequestedTemplatedLabelSkipsAuthDespiteUnrelatedUnresolvedLabel(t *testing.T) {
	t.Parallel()

	spy := &componentAuthResolverSpy{
		returnMgr: nil,
		returnErr: assert.AnError,
	}
	componentSection := componentSectionWithTags(nil, map[string]any{
		"tier":  "service-{{ .vars.stage }}",
		"group": "{{ .vars.nested_template }}",
	})
	componentSection["vars"] = map[string]any{
		"stage":           "production",
		"nested_template": "{{ .vars.unavailable }}",
	}
	allTypeComponents := map[string]any{"test-component": componentSection}
	p := &describeStacksProcessor{
		atmosConfig:           &schema.AtmosConfiguration{},
		labelsFilter:          map[string]string{"tier": "service-development"},
		processTemplates:      true,
		processYamlFunctions:  false,
		componentAuthResolver: spy.resolver(),
		finalStacksMap:        make(map[string]any),
	}

	err := p.processComponentEntry(
		"test-stack",
		"",
		"helmfile",
		"test-component",
		componentSection,
		allTypeComponents,
		processComponentTypeOpts{},
	)

	require.NoError(t, err, "an unrelated unresolved label must not force full evaluation")
	require.EqualValues(t, 0, spy.calls.Load(), "the requested label resolves outside the selection before auth")
	assert.Empty(t, p.finalStacksMap, "no entry should be created for an out-of-scope component")
}

// TestProcessComponentEntry_TagsLabelsEagerEvaluationOverride verifies the
// describe.settings.eager_evaluation rollback: with it set, a
// tag-mismatched component is still fully evaluated (auth resolver runs)
// instead of being skipped by the early gate — an instant escape hatch if a
// repo's templated metadata isn't safely detectable by tags.SelectorUnresolved.
func TestProcessComponentEntry_TagsLabelsEagerEvaluationOverride(t *testing.T) {
	t.Parallel()

	eager := true
	spy := &componentAuthResolverSpy{returnErr: nil}
	componentSection := componentSectionWithTags([]any{"dev"}, nil) // mismatches "prod" below.
	allTypeComponents := map[string]any{"test-component": componentSection}
	p := &describeStacksProcessor{
		atmosConfig: &schema.AtmosConfiguration{
			Describe: schema.Describe{
				Settings: schema.DescribeSettings{EagerEvaluation: &eager},
			},
		},
		tagsFilter:            []string{"prod"},
		processTemplates:      true,
		processYamlFunctions:  false,
		componentAuthResolver: spy.resolver(),
		finalStacksMap:        make(map[string]any),
	}

	err := p.processComponentEntry(
		"test-stack",
		"",
		"helmfile",
		"test-component",
		componentSection,
		allTypeComponents,
		processComponentTypeOpts{},
	)

	require.NoError(t, err)
	require.EqualValues(t, 1, spy.calls.Load(), "eager_evaluation=true must force full evaluation even for a mismatched component")
}

// TestProcessComponentEntry_ForbiddenSelectorErrorsByDesign verifies the
// selector purity contract: metadata.tags/metadata.labels containing a
// construct that requires authentication or process execution error
// immediately — always, even when no --tags/--labels filter is active — and
// never reach per-component auth resolution. This is by design, not a
// limitation: selectors drive scoping decisions before evaluation.
func TestProcessComponentEntry_ForbiddenSelectorErrorsByDesign(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		componentTag []any
		componentLbl map[string]any
		tagsFilter   []string
	}{
		{
			name:         "forbidden_tag_no_filter_active",
			componentTag: []any{"!terraform.state vpc dev id"},
		},
		{
			name:         "forbidden_label_no_filter_active",
			componentLbl: map[string]any{"env": "!store ssm env"},
		},
		{
			name:         "forbidden_tag_with_filter_active",
			componentTag: []any{"!exec ./tier.sh"},
			tagsFilter:   []string{"prod"},
		},
		{
			name:         "forbidden_template_call",
			componentTag: []any{`{{ (atmos.Component "vpc" .stack).outputs.tier }}`},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			spy := &componentAuthResolverSpy{returnErr: nil}
			componentSection := componentSectionWithTags(tc.componentTag, tc.componentLbl)
			allTypeComponents := map[string]any{"test-component": componentSection}
			p := &describeStacksProcessor{
				atmosConfig:           &schema.AtmosConfiguration{},
				tagsFilter:            tc.tagsFilter,
				processTemplates:      true,
				processYamlFunctions:  false,
				componentAuthResolver: spy.resolver(),
				finalStacksMap:        make(map[string]any),
			}

			err := p.processComponentEntry(
				"test-stack",
				"",
				"helmfile",
				"test-component",
				componentSection,
				allTypeComponents,
				processComponentTypeOpts{},
			)

			require.Error(t, err)
			require.ErrorIs(t, err, errUtils.ErrForbiddenSelectorFunction)
			require.EqualValues(t, 0, spy.calls.Load(), "forbidden selectors must error before per-component auth")

			// The error must identify the offending component and manifest so
			// users of large repos can locate the violation without a search.
			require.Contains(t, err.Error(), `component "test-component"`)
			require.Contains(t, err.Error(), `stack manifest "test-stack"`)
		})
	}
}

// TestProcessComponentEntry_EagerEvaluationBypassesSelectorPurity verifies the
// escape hatch: with describe.settings.eager_evaluation enabled there is no
// pre-evaluation scoping, selectors are evaluated like any other value, and a
// previously-working manifest with an impure selector must not be rejected.
func TestProcessComponentEntry_EagerEvaluationBypassesSelectorPurity(t *testing.T) {
	t.Parallel()

	eager := true
	spy := &componentAuthResolverSpy{returnErr: nil}
	componentSection := componentSectionWithTags([]any{"!terraform.state vpc dev id"}, nil)
	allTypeComponents := map[string]any{"test-component": componentSection}
	p := &describeStacksProcessor{
		atmosConfig: &schema.AtmosConfiguration{
			Describe: schema.Describe{Settings: schema.DescribeSettings{EagerEvaluation: &eager}},
		},
		processTemplates:      true,
		processYamlFunctions:  false,
		componentAuthResolver: spy.resolver(),
		finalStacksMap:        make(map[string]any),
	}

	err := p.processComponentEntry(
		"test-stack",
		"",
		"helmfile",
		"test-component",
		componentSection,
		allTypeComponents,
		processComponentTypeOpts{},
	)

	require.NoError(t, err, "eager_evaluation must bypass the selector purity contract")
	require.EqualValues(t, 1, spy.calls.Load(), "processing must proceed to per-component auth")
}

// TestProcessComponentEntry_AllowedSelectorFunctionsPass is the positive
// counterpart: cheap local YAML functions and simple templates in
// metadata.tags/metadata.labels are allowed by the purity contract and
// processing proceeds normally.
func TestProcessComponentEntry_AllowedSelectorFunctionsPass(t *testing.T) {
	t.Parallel()

	spy := &componentAuthResolverSpy{returnErr: nil}
	componentSection := componentSectionWithTags(
		[]any{"!env DEPLOY_TIER", "!git.branch", "{{ .vars.stage }}"},
		map[string]any{"team": "platform"},
	)
	allTypeComponents := map[string]any{"test-component": componentSection}
	p := &describeStacksProcessor{
		atmosConfig:           &schema.AtmosConfiguration{},
		processTemplates:      true,
		processYamlFunctions:  false,
		componentAuthResolver: spy.resolver(),
		finalStacksMap:        make(map[string]any),
	}

	err := p.processComponentEntry(
		"test-stack",
		"",
		"helmfile",
		"test-component",
		componentSection,
		allTypeComponents,
		processComponentTypeOpts{},
	)

	require.NoError(t, err)
	require.EqualValues(t, 1, spy.calls.Load(), "allowed selector values must not block processing")
}
