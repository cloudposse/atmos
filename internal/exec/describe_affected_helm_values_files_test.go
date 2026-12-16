package exec

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cfg "github.com/cloudposse/atmos/pkg/config"
)

// TestProcessHelmComponentsIndexed_ValuesFilesResolvedLikeRuntime verifies that describe
// affected resolves a relative values file the same way native Helm loads it: against the
// component directory when the file exists there, otherwise against the current directory.
func TestProcessHelmComponentsIndexed_ValuesFilesResolvedLikeRuntime(t *testing.T) {
	tempDir := t.TempDir()
	t.Chdir(tempDir)

	atmosConfig := helmAtmosConfig()
	atmosConfig.BasePath = tempDir

	componentFolder := "shared-chart"
	componentPath := filepath.Join(tempDir, "components", "helm", componentFolder)
	require.NoError(t, os.MkdirAll(componentPath, 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(componentPath, "values"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(componentPath, "values", "local.yaml"), []byte("a: 1\n"), 0o600))

	projectValuesRef := filepath.Join("config", "helm", "app-values.yaml")
	componentValuesRef := filepath.Join("values", "local.yaml")

	tests := []struct {
		name         string
		valuesRef    string
		changedFile  string
		wantAffected bool
	}{
		{
			name:         "ref missing from the component directory resolves against the current directory",
			valuesRef:    projectValuesRef,
			changedFile:  filepath.Join(tempDir, projectValuesRef),
			wantAffected: true,
		},
		{
			name:        "ref missing from the component directory does not match a component-relative path",
			valuesRef:   projectValuesRef,
			changedFile: filepath.Join(componentPath, projectValuesRef),
		},
		{
			name:         "ref present in the component directory resolves against it",
			valuesRef:    componentValuesRef,
			changedFile:  filepath.Join(componentPath, componentValuesRef),
			wantAffected: true,
		},
		{
			name:        "ref present in the component directory does not match the current directory",
			valuesRef:   componentValuesRef,
			changedFile: filepath.Join(tempDir, componentValuesRef),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			identical := map[string]any{
				cfg.ComponentSectionName: componentFolder,
				sectionNameChart:         ".",
				sectionNameValuesF:       []any{tt.valuesRef},
			}
			helmSection := map[string]any{helmTestComponent: identical}
			remoteStacks := helmRemoteStacksWith(identical)
			filesIndex := newChangedFilesIndex(atmosConfig, []string{tt.changedFile}, tempDir)

			affected, err := processHelmComponentsIndexed(
				helmTestStack, helmSection, &remoteStacks, &remoteStacks,
				atmosConfig, filesIndex, newComponentPathPatternCache(),
				false, false, AffectedFilter{ExcludeLocked: false},
			)
			require.NoError(t, err)

			if !tt.wantAffected {
				// The component may still be affected for another reason (for example a
				// changed file inside its folder), but never because of the values file.
				for _, a := range affected {
					assert.NotContains(t, a.AffectedAll, affectedReasonStackValuesFile)
				}
				return
			}
			require.Len(t, affected, 1)
			assert.Equal(t, helmTestComponent, affected[0].Component)
			assert.Contains(t, affected[0].AffectedAll, affectedReasonStackValuesFile)
		})
	}
}

// TestHelmValuesFileChanged_AbsoluteHelmBasePath verifies that an absolute
// components.helm.base_path is not prefixed with the project base path again, so a
// values file in the component directory is resolved there, as native Helm reads it,
// and a same-named file at the project root does not mark the component affected.
func TestHelmValuesFileChanged_AbsoluteHelmBasePath(t *testing.T) {
	tempDir := t.TempDir()
	t.Chdir(tempDir)
	t.Setenv("ATMOS_COMPONENTS_HELM_BASE_PATH", "")

	helmBasePath := filepath.Join(tempDir, "charts")
	componentPath := filepath.Join(helmBasePath, "app")
	require.NoError(t, os.MkdirAll(componentPath, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(componentPath, "values.yaml"), []byte("a: 1\n"), 0o600))

	atmosConfig := helmAtmosConfig()
	atmosConfig.BasePath = tempDir
	atmosConfig.Components.Helm.BasePath = helmBasePath
	section := map[string]any{sectionNameValuesF: []any{"values.yaml"}}

	t.Run("component values file change is detected", func(t *testing.T) {
		filesIndex := newChangedFilesIndex(atmosConfig, []string{filepath.Join(componentPath, "values.yaml")}, tempDir)
		assert.True(t, helmValuesFileChanged("app", section, atmosConfig, filesIndex))
	})

	t.Run("unrelated project-root values file change is ignored", func(t *testing.T) {
		filesIndex := newChangedFilesIndex(atmosConfig, []string{filepath.Join(tempDir, "values.yaml")}, tempDir)
		assert.False(t, helmValuesFileChanged("app", section, atmosConfig, filesIndex))
	})
}
