package github

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEventMetadata(t *testing.T) {
	tests := []struct {
		name    string
		event   string
		payload map[string]any
		want    string
	}{
		{
			name:    "pull_request head sha",
			event:   "pull_request",
			payload: map[string]any{"pull_request": map[string]any{"head": map[string]any{"sha": "prhead"}}},
			want:    "prhead",
		},
		{
			name:    "pull_request_target head sha",
			event:   "pull_request_target",
			payload: map[string]any{"pull_request": map[string]any{"head": map[string]any{"sha": "prthead"}}},
			want:    "prthead",
		},
		{
			name:    "merge_group head sha",
			event:   "merge_group",
			payload: map[string]any{"merge_group": map[string]any{"head_sha": "mghead"}},
			want:    "mghead",
		},
		{
			name:    "pull_request without head",
			event:   "pull_request",
			payload: map[string]any{"pull_request": map[string]any{}},
			want:    "",
		},
		{
			name:    "push has no head sha",
			event:   "push",
			payload: map[string]any{"after": "abc"},
			want:    "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("GITHUB_EVENT_NAME", tt.event)
			t.Setenv("GITHUB_EVENT_PATH", writeEventPayload(t, tt.payload))

			meta, err := NewProvider().EventMetadata()

			require.NoError(t, err)
			require.NotNil(t, meta)
			assert.Equal(t, tt.want, meta.HeadSHA)
		})
	}
}

func TestEventMetadata_MissingPayloadPath(t *testing.T) {
	t.Setenv("GITHUB_EVENT_NAME", "pull_request")
	t.Setenv("GITHUB_EVENT_PATH", "")

	meta, err := NewProvider().EventMetadata()

	require.ErrorIs(t, err, ErrEventPathNotSet)
	assert.Nil(t, meta)
}

func TestEventMetadata_NonPREventSkipsPayload(t *testing.T) {
	t.Setenv("GITHUB_EVENT_NAME", "workflow_dispatch")
	t.Setenv("GITHUB_EVENT_PATH", "")

	meta, err := NewProvider().EventMetadata()

	require.NoError(t, err)
	require.NotNil(t, meta)
	assert.Empty(t, meta.HeadSHA)
}
