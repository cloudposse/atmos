package config

import (
	"path/filepath"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

// TestLoadConfigComponentBasePathDefaults verifies that Helmfile, native Helm, and
// Kubernetes components resolve under components/<type> when atmos.yaml omits their
// base_path, that earlier edition pins keep resolving them at the project root, and
// that an explicit base_path always wins.
func TestLoadConfigComponentBasePathDefaults(t *testing.T) {
	// Compile-time sentinels: these tests reference specific schema fields.
	_ = schema.Helmfile{BasePath: ""}
	_ = schema.Helm{BasePath: ""}
	_ = schema.Kubernetes{BasePath: ""}

	tests := []struct {
		name           string
		yaml           string
		wantHelmfile   []string
		wantHelm       []string
		wantKubernetes []string
	}{
		{
			name:           "no pin defaults to components/<type>",
			yaml:           "base_path: ./\n",
			wantHelmfile:   []string{"components", "helmfile"},
			wantHelm:       []string{"components", "helm"},
			wantKubernetes: []string{"components", "kubernetes"},
		},
		{
			name:           "pin on the change date gets the new defaults",
			yaml:           "base_path: ./\nedition: \"2026-12-14\"\n",
			wantHelmfile:   []string{"components", "helmfile"},
			wantHelm:       []string{"components", "helm"},
			wantKubernetes: []string{"components", "kubernetes"},
		},
		{
			name:           "earlier pin keeps the project root",
			yaml:           "base_path: ./\nedition: \"2026-12-13\"\n",
			wantHelmfile:   nil,
			wantHelm:       nil,
			wantKubernetes: nil,
		},
		{
			name: "explicit base_path beats the default and the pin",
			yaml: "base_path: ./\nedition: \"2026-12-13\"\ncomponents:\n" +
				"  helmfile:\n    base_path: charts/helmfile\n" +
				"  helm:\n    base_path: charts/helm\n" +
				"  kubernetes:\n    base_path: manifests\n",
			wantHelmfile:   []string{"charts", "helmfile"},
			wantHelm:       []string{"charts", "helm"},
			wantKubernetes: []string{"manifests"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			writeEditionTestConfig(t, tt.yaml)

			atmosConfig, err := LoadConfig(&schema.ConfigAndStacksInfo{})
			require.NoError(t, err)
			require.NoError(t, AtmosConfigAbsolutePaths(&atmosConfig))

			root, err := filepath.Abs(atmosConfig.BasePath)
			require.NoError(t, err)
			expected := func(parts []string) string {
				return filepath.Join(append([]string{root}, parts...)...)
			}
			assert.Equal(t, expected(tt.wantHelmfile), atmosConfig.HelmfileDirAbsolutePath)
			assert.Equal(t, expected(tt.wantHelm), atmosConfig.HelmDirAbsolutePath)
			assert.Equal(t, expected(tt.wantKubernetes), atmosConfig.KubernetesDirAbsolutePath)
		})
	}
}

// TestLoadConfigKubernetesProvider verifies that components.kubernetes.provider is
// checked when atmos.yaml is loaded: supported values load, anything else fails
// with ErrInvalidKubernetesProvider.
func TestLoadConfigKubernetesProvider(t *testing.T) {
	// Compile-time sentinel: this test references a specific schema field.
	_ = schema.Kubernetes{Provider: ""}

	tests := []struct {
		name     string
		yaml     string
		wantErr  bool
		provider string
	}{
		{name: "omitted stays empty (runtime treats it as kubectl)", yaml: "base_path: ./\n", provider: ""},
		{name: "kubectl", yaml: "base_path: ./\ncomponents:\n  kubernetes:\n    provider: kubectl\n", provider: "kubectl"},
		{name: "kustomize", yaml: "base_path: ./\ncomponents:\n  kubernetes:\n    provider: kustomize\n", provider: "kustomize"},
		{name: "unsupported value", yaml: "base_path: ./\ncomponents:\n  kubernetes:\n    provider: helm\n", wantErr: true},
		{name: "wrong case", yaml: "base_path: ./\ncomponents:\n  kubernetes:\n    provider: Kustomize\n", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			writeEditionTestConfig(t, tt.yaml)

			atmosConfig, err := LoadConfig(&schema.ConfigAndStacksInfo{})
			if tt.wantErr {
				require.ErrorIs(t, err, errUtils.ErrInvalidKubernetesProvider)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.provider, atmosConfig.Components.Kubernetes.Provider)
		})
	}
}

// TestMergeDefaultConfigKeepsEditionGatedBasePathsUnset verifies that merging the built-in
// defaults (used when no atmos.yaml exists) does not put an empty base_path into the config
// layer for the edition-gated component types, so the default from setDefaultConfiguration
// (and an edition pin's rollback of it) stays effective.
func TestMergeDefaultConfigKeepsEditionGatedBasePathsUnset(t *testing.T) {
	v := viper.New()
	v.SetConfigType("yaml")
	setDefaultConfiguration(v)
	require.NoError(t, mergeDefaultConfig(v))

	for _, componentType := range []string{"helmfile", "helm", "kubernetes"} {
		key := "components." + componentType + ".base_path"
		assert.Equal(t, "components/"+componentType, v.GetString(key), key)
	}
	assert.Equal(t, "components/packer", v.GetString("components.packer.base_path"),
		"base paths that are not edition-gated still come from the built-in defaults")
}

// TestLoadConfigPinnedWithoutAtmosYamlRunsHelmfile verifies that an earlier edition pin with
// no atmos.yaml still resolves a Helmfile base_path that the Helmfile config check accepts,
// while Helm and Kubernetes keep resolving at the project root.
func TestLoadConfigPinnedWithoutAtmosYamlRunsHelmfile(t *testing.T) {
	// Isolate home, XDG, git-root and env-var config discovery (and the Windows system directory),
	// so no ambient atmos.yaml can set components.helmfile.base_path and mask the built-in default.
	dir := isolateCandidateEnv(t)
	t.Setenv(WindowsAppDataEnvVar, filepath.Join(dir, "appdata"))
	t.Chdir(dir)
	t.Setenv("ATMOS_EDITION", "2026-12-13")
	t.Setenv("ATMOS_CLI_CONFIG_PATH", filepath.Join(dir, "missing"))
	t.Setenv("ATMOS_BASE_PATH", dir)

	atmosConfig, err := LoadConfig(&schema.ConfigAndStacksInfo{})
	require.NoError(t, err)

	assert.Equal(t, "components/helmfile", atmosConfig.Components.Helmfile.BasePath)
	assert.Empty(t, atmosConfig.Components.Helm.BasePath)
	assert.Empty(t, atmosConfig.Components.Kubernetes.BasePath)
}
