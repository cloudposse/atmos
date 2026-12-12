package workflow

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

var errResolveBoom = errors.New("boom")

// envResolver replaces `{{ SHA }}` with a fixed value, standing in for the step template engine.
func envResolver(value string) func(string) (string, error) {
	return func(in string) (string, error) {
		return strings.ReplaceAll(in, "{{ SHA }}", value), nil
	}
}

func TestPrepareStepFreshness_RendersImages(t *testing.T) {
	tests := []struct {
		name   string
		images []string
		want   []string
	}{
		{name: "template", images: []string{"reg/app:{{ SHA }}"}, want: []string{"reg/app:abc123"}},
		{name: "no template", images: []string{"reg/app:v1"}, want: []string{"reg/app:v1"}},
		{name: "multiple", images: []string{"reg/a:{{ SHA }}", "reg/b:static", "reg/c:{{ SHA }}"}, want: []string{"reg/a:abc123", "reg/b:static", "reg/c:abc123"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := &schema.Artifacts{Images: append([]string(nil), tt.images...), Paths: []string{"out/*"}}
			got, env, err := PrepareStepFreshness(context.Background(), src, &StepFreshnessOptions{StepName: "image", Resolve: envResolver("abc123")})
			require.NoError(t, err)
			assert.Nil(t, env)
			assert.Equal(t, tt.want, got.Images)
			assert.Equal(t, []string{"out/*"}, got.Paths)
			// Source is untouched.
			assert.Equal(t, tt.images, src.Images)

			// Result -> source isolation.
			got.Images[0] = "mutated"
			assert.Equal(t, tt.images, src.Images)
			// Source -> result isolation.
			got.Images[0] = tt.want[0]
			src.Images[0] = "changed"
			assert.Equal(t, tt.want, got.Images)
		})
	}
}

func TestPrepareStepFreshness_TemplateError(t *testing.T) {
	src := &schema.Artifacts{Images: []string{"reg/app:{{ bad"}}
	resolve := func(string) (string, error) { return "", errResolveBoom }
	got, _, err := PrepareStepFreshness(context.Background(), src, &StepFreshnessOptions{StepName: "publish", Resolve: resolve})
	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrTemplateEvaluation)
	assert.ErrorIs(t, err, errResolveBoom)
	assert.Contains(t, err.Error(), "publish")
	assert.Contains(t, err.Error(), "artifacts.images")
	assert.Same(t, src, got)
	assert.Equal(t, []string{"reg/app:{{ bad"}, src.Images)
}

// A condition that does not use the image check decides alone, so a reference that cannot
// render must not fail the preparation (and with it the whole command).
func TestPrepareStepFreshness_SkipsWhenConditionIgnoresImages(t *testing.T) {
	src := &schema.Artifacts{Images: []string{"reg/app:{{ bad"}}
	resolve := func(string) (string, error) { return "", errResolveBoom }
	loaded := false
	load := func() error { loaded = true; return nil }

	never, err := schema.NewCondition("never")
	require.NoError(t, err)

	got, env, err := PrepareStepFreshness(context.Background(), src, &StepFreshnessOptions{StepName: "publish", Resolve: resolve, When: never, LoadTemplateData: load})
	require.NoError(t, err)
	assert.Same(t, src, got)
	assert.Nil(t, env)
	assert.False(t, loaded, "component data must not load for a condition that replaces the image check")
}

// The negative path: a condition that does use the image check still prepares it, so the same
// broken reference is reported.
func TestPrepareStepFreshness_PreparesWhenConditionUsesImages(t *testing.T) {
	resolve := func(string) (string, error) { return "", errResolveBoom }

	for _, expr := range []string{"!cel checksum.changed", "!cel timestamp.changed", "!cel artifacts.size() > 0"} {
		t.Run(expr, func(t *testing.T) {
			cond, err := schema.NewCondition(expr)
			require.NoError(t, err)
			src := &schema.Artifacts{Images: []string{"reg/app:{{ bad"}}

			_, _, err = PrepareStepFreshness(context.Background(), src, &StepFreshnessOptions{StepName: "publish", Resolve: resolve, When: cond})
			require.Error(t, err)
			assert.ErrorIs(t, err, errResolveBoom)
		})
	}
}

func TestPrepareStepFreshness_NoImages(t *testing.T) {
	t.Run("nil artifacts", func(t *testing.T) {
		got, env, err := PrepareStepFreshness(context.Background(), nil, &StepFreshnessOptions{StepName: "s", Resolve: envResolver("x")})
		require.NoError(t, err)
		assert.Nil(t, got)
		assert.Nil(t, env)
	})
	t.Run("paths only is untouched", func(t *testing.T) {
		src := &schema.Artifacts{Paths: []string{"dist/{{ SHA }}"}}
		got, _, err := PrepareStepFreshness(context.Background(), src, &StepFreshnessOptions{StepName: "s", Resolve: envResolver("x")})
		require.NoError(t, err)
		assert.Same(t, src, got)
		assert.Equal(t, []string{"dist/{{ SHA }}"}, got.Paths)
	})
}

func TestSkippedImagesMessage(t *testing.T) {
	assert.Equal(t, "", SkippedImagesMessage("s", nil))
	assert.Equal(t, "", SkippedImagesMessage("s", &schema.Artifacts{Paths: []string{"a"}}))
	assert.Equal(t, `Skipped step "build": image already published (reg/a:1, reg/b:2)`,
		SkippedImagesMessage("build", &schema.Artifacts{Images: []string{"reg/a:1", "reg/b:2"}}))
}
