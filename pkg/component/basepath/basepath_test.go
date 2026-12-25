package basepath

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

// Compile-time guards for the configuration fields this package reads.
var _ = schema.AtmosConfiguration{BasePathAbsolute: "", TerraformDirAbsolutePath: ""}

func TestSplit(t *testing.T) {
	vpc := map[string]any{"vars": map[string]any{}}

	t.Run("no setting returns the components unchanged", func(t *testing.T) {
		components := map[string]any{"vpc": vpc}
		value, rest, err := Split(components)
		require.NoError(t, err)
		assert.Empty(t, value)
		assert.Equal(t, components, rest)
	})

	t.Run("string setting is removed from a copy", func(t *testing.T) {
		components := map[string]any{"vpc": vpc, SectionName: "components/terraform/prod"}
		value, rest, err := Split(components)
		require.NoError(t, err)
		assert.Equal(t, "components/terraform/prod", value)
		assert.Equal(t, map[string]any{"vpc": vpc}, rest)
		// The input is not modified.
		assert.Equal(t, "components/terraform/prod", components[SectionName])
	})

	t.Run("map value is a component named base_path", func(t *testing.T) {
		component := map[string]any{"vars": map[string]any{"a": 1}}
		components := map[string]any{"vpc": vpc, SectionName: component}
		value, rest, err := Split(components)
		require.NoError(t, err)
		assert.Empty(t, value)
		assert.Equal(t, component, rest[SectionName])
		assert.Equal(t, vpc, rest["vpc"])
	})

	t.Run("empty string is an error", func(t *testing.T) {
		_, _, err := Split(map[string]any{SectionName: "  "})
		assert.ErrorIs(t, err, errUtils.ErrInvalidComponentsBasePath)
	})

	t.Run("other types are an error", func(t *testing.T) {
		_, _, err := Split(map[string]any{SectionName: 42})
		assert.ErrorIs(t, err, errUtils.ErrInvalidComponentsBasePath)
	})
}

func TestTrack(t *testing.T) {
	project := t.TempDir()
	terraform := filepath.Join(project, "components", "terraform")

	tests := []struct {
		name    string
		value   string
		want    string
		wantErr bool
	}{
		{name: "track folder", value: "components/terraform/prod", want: "prod"},
		{name: "nested track folder", value: "components/terraform/tracks/beta", want: "tracks/beta"},
		{name: "terraform base itself", value: "components/terraform", want: ""},
		{name: "trailing slash", value: "components/terraform/prod/", want: "prod"},
		{name: "absolute path inside", value: filepath.Join(terraform, "prod"), want: "prod"},
		{name: "outside the terraform base", value: "components/helmfile", wantErr: true},
		{name: "parent escape", value: "components/terraform/../../outside", wantErr: true},
		{name: "absolute path outside", value: filepath.Join(project, "other"), wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Track(project, terraform, tc.value)
			if tc.wantErr {
				assert.ErrorIs(t, err, errUtils.ErrInvalidComponentsBasePath)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestFromSectionAndFolder(t *testing.T) {
	project := t.TempDir()
	atmosConfig := &schema.AtmosConfiguration{
		BasePathAbsolute:         project,
		TerraformDirAbsolutePath: filepath.Join(project, "components", "terraform"),
	}

	t.Run("section with a track", func(t *testing.T) {
		section := map[string]any{SectionName: "components/terraform/prod"}
		track, err := FromSection(atmosConfig, section)
		require.NoError(t, err)
		assert.Equal(t, "prod", track)

		folder, err := Folder(atmosConfig, section, filepath.Join("network", "vpc"))
		require.NoError(t, err)
		assert.Equal(t, filepath.Join("prod", "network", "vpc"), folder)
	})

	t.Run("section without a track", func(t *testing.T) {
		track, err := FromSection(atmosConfig, map[string]any{})
		require.NoError(t, err)
		assert.Empty(t, track)

		folder, err := Folder(atmosConfig, map[string]any{}, "vpc")
		require.NoError(t, err)
		assert.Equal(t, "vpc", folder)
	})

	t.Run("nil configuration", func(t *testing.T) {
		track, err := FromSection(nil, map[string]any{SectionName: "components/terraform/prod"})
		require.NoError(t, err)
		assert.Empty(t, track)
	})

	t.Run("section with an invalid track", func(t *testing.T) {
		section := map[string]any{SectionName: "elsewhere"}
		_, err := FromSection(atmosConfig, section)
		require.ErrorIs(t, err, errUtils.ErrInvalidComponentsBasePath)

		_, err = Folder(atmosConfig, section, "vpc")
		assert.ErrorIs(t, err, errUtils.ErrInvalidComponentsBasePath)
	})
}

func TestJoin(t *testing.T) {
	assert.Equal(t, "infra/vpc", Join("", "infra/vpc"))
	assert.Equal(t, "prod", Join("prod", ""))
	assert.Equal(t, "prod/infra/vpc", Join("prod", "infra/vpc"))
	assert.Empty(t, Join("", ""))
}

func TestAnnotate(t *testing.T) {
	vpc := map[string]any{"vars": map[string]any{}}
	eks := map[string]any{}
	components := map[string]any{"vpc": vpc, "eks": eks, "broken": "not a map"}

	Annotate(components, "components/terraform/prod")
	assert.Equal(t, "components/terraform/prod", vpc[SectionName])
	assert.Equal(t, "components/terraform/prod", eks[SectionName])
	assert.Equal(t, "not a map", components["broken"])

	untouched := map[string]any{}
	Annotate(map[string]any{"vpc": untouched}, "")
	assert.NotContains(t, untouched, SectionName)
}
