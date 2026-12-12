package tags

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestInScopeByTagsAndLabels covers the pure matching semantics of the
// tags/labels early-skip gate: tags any-match, labels all-match, combined
// filters, an empty selector (always in scope), and templated metadata
// (undecidable). These mirror pkg/scheduler/adapters/terraform.go's
// matchesTerraformTagsAndLabels post-filter exactly (both consume
// pkg/tags.MatchesTags/MatchesLabels), so the early gate here and that later
// authoritative filter can never disagree.
func TestInScopeByTagsAndLabels(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		metadata      map[string]any
		filterTags    []string
		filterLabels  map[string]string
		wantInScope   bool
		wantDecidable bool
	}{
		{
			name:          "tag_mismatch_excludes_unresolved_label",
			metadata:      map[string]any{"tags": []any{"dev"}, "labels": map[string]any{"managed": "!env managed"}},
			filterTags:    []string{"prod"},
			filterLabels:  map[string]string{"managed": "yes"},
			wantDecidable: true,
		},
		{
			name:          "label_mismatch_excludes_unresolved_tags",
			metadata:      map[string]any{"tags": []any{"!env stage"}, "labels": map[string]any{"managed": "no"}},
			filterTags:    []string{"prod"},
			filterLabels:  map[string]string{"managed": "yes"},
			wantDecidable: true,
		},
		{
			name:          "empty_selector_always_in_scope",
			metadata:      map[string]any{},
			wantInScope:   true,
			wantDecidable: true,
		},
		{
			name: "tags_any_match_hit",
			metadata: map[string]any{
				"tags": []any{"team-a", "prod"},
			},
			filterTags:    []string{"prod", "staging"},
			wantInScope:   true,
			wantDecidable: true,
		},
		{
			name: "tags_any_match_miss",
			metadata: map[string]any{
				"tags": []any{"team-a", "dev"},
			},
			filterTags:    []string{"prod", "staging"},
			wantInScope:   false,
			wantDecidable: true,
		},
		{
			name: "labels_all_match_hit",
			metadata: map[string]any{
				"labels": map[string]any{"team": "platform", "env": "prod"},
			},
			filterLabels:  map[string]string{"team": "platform"},
			wantInScope:   true,
			wantDecidable: true,
		},
		{
			name: "labels_all_match_miss_partial",
			metadata: map[string]any{
				"labels": map[string]any{"team": "platform"},
			},
			filterLabels:  map[string]string{"team": "platform", "env": "prod"},
			wantInScope:   false,
			wantDecidable: true,
		},
		{
			name: "combined_tags_and_labels_both_must_match",
			metadata: map[string]any{
				"tags":   []any{"prod"},
				"labels": map[string]any{"team": "platform"},
			},
			filterTags:    []string{"prod"},
			filterLabels:  map[string]string{"team": "platform"},
			wantInScope:   true,
			wantDecidable: true,
		},
		{
			name: "combined_tags_match_but_labels_miss",
			metadata: map[string]any{
				"tags":   []any{"prod"},
				"labels": map[string]any{"team": "other"},
			},
			filterTags:    []string{"prod"},
			filterLabels:  map[string]string{"team": "platform"},
			wantInScope:   false,
			wantDecidable: true,
		},
		{
			name: "templated_tags_undecidable",
			metadata: map[string]any{
				"tags": []any{"{{ .vars.stage }}"},
			},
			filterTags:    []string{"prod"},
			wantInScope:   true, // caller must fall through to full evaluation, never drop.
			wantDecidable: false,
		},
		{
			name: "templated_labels_undecidable",
			metadata: map[string]any{
				"labels": map[string]any{"env": "{{ .vars.stage }}"},
			},
			filterLabels:  map[string]string{"env": "prod"},
			wantInScope:   true,
			wantDecidable: false,
		},
		{
			name: "templated_metadata_ignored_when_selector_empty",
			metadata: map[string]any{
				"tags": []any{"{{ .vars.stage }}"},
			},
			wantInScope:   true,
			wantDecidable: true,
		},
		{
			name: "yaml_function_tags_undecidable",
			// Unprocessed Atmos YAML functions are stored as plain strings like
			// "!env DEPLOY_TIER" (see getValueWithTag in pkg/utils); the gate must
			// treat them as unresolved, not as a static non-match.
			metadata: map[string]any{
				"tags": []any{"!env DEPLOY_TIER"},
			},
			filterTags:    []string{"prod"},
			wantInScope:   true,
			wantDecidable: false,
		},
		{
			name: "yaml_function_labels_undecidable",
			metadata: map[string]any{
				"labels": map[string]any{"env": "!store ssm env"},
			},
			filterLabels:  map[string]string{"env": "prod"},
			wantInScope:   true,
			wantDecidable: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			inScope, decidable := (Selector{Tags: tc.filterTags, Labels: tc.filterLabels}).MatchComponent(tc.metadata, nil, "{{", "}}")
			assert.Equal(t, tc.wantInScope, inScope, "inScope")
			assert.Equal(t, tc.wantDecidable, decidable, "decidable")
		})
	}
}

// A missing template key must leave the decision open for full evaluation.
func TestInScopeByTagsAndLabelsWithContext(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		metadata      map[string]any
		data          map[string]any
		filterTags    []string
		filterLabels  map[string]string
		wantInScope   bool
		wantDecidable bool
	}{
		{
			name: "templated_tag_resolves_and_matches",
			metadata: map[string]any{
				"tags": []any{"{{ .vars.stage }}"},
			},
			data:          map[string]any{"vars": map[string]any{"stage": "prod"}},
			filterTags:    []string{"prod"},
			wantInScope:   true,
			wantDecidable: true,
		},
		{
			name: "templated_tag_resolves_and_misses",
			metadata: map[string]any{
				"tags": []any{"{{ .vars.stage }}"},
			},
			data:          map[string]any{"vars": map[string]any{"stage": "dev"}},
			filterTags:    []string{"prod"},
			wantInScope:   false,
			wantDecidable: true,
		},
		{
			name: "templated_tag_fails_to_resolve_stays_undecidable",
			metadata: map[string]any{
				"tags": []any{"{{ .vars.missing }}"},
			},
			data:          map[string]any{"vars": map[string]any{"stage": "prod"}},
			filterTags:    []string{"prod"},
			wantInScope:   true,
			wantDecidable: false,
		},
		{
			name: "templated_label_resolves_and_matches",
			metadata: map[string]any{
				"labels": map[string]any{"tier": "{{ .vars.stage }}"},
			},
			data:          map[string]any{"vars": map[string]any{"stage": "prod"}},
			filterLabels:  map[string]string{"tier": "prod"},
			wantInScope:   true,
			wantDecidable: true,
		},
		{
			name: "templated_label_fails_to_resolve_stays_undecidable",
			metadata: map[string]any{
				"labels": map[string]any{"tier": "{{ .vars.missing }}"},
			},
			data:          map[string]any{"vars": map[string]any{"stage": "prod"}},
			filterLabels:  map[string]string{"tier": "prod"},
			wantInScope:   true,
			wantDecidable: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			inScope, decidable := (Selector{Tags: tc.filterTags, Labels: tc.filterLabels}).MatchComponent(tc.metadata, tc.data, "{{", "}}")
			assert.Equal(t, tc.wantInScope, inScope, "inScope")
			assert.Equal(t, tc.wantDecidable, decidable, "decidable")
		})
	}
}

func TestMatchComponentIgnoresUnrequestedLabel(t *testing.T) {
	t.Parallel()
	for _, delims := range [][2]string{{"{{", "}}"}, {"[[", "]]"}} {
		metadata := map[string]any{"labels": map[string]any{"team": delims[0] + " .vars.team " + delims[1], "other": "!env unknown"}}
		data := map[string]any{"vars": map[string]any{"team": "platform"}}
		selector := Selector{Labels: map[string]string{"team": "platform"}}
		matches, decidable := selector.MatchComponent(metadata, data, delims[0], delims[1])
		assert.True(t, matches)
		assert.True(t, decidable)
	}
}
