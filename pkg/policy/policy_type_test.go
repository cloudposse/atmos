package policy

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	log "github.com/cloudposse/atmos/pkg/logger"
)

const unrelatedManifest = `apiVersion: example.org/v1
kind: Widget
spec: [arbitrary, data]
extension: true
`

func TestSharedPolicyDiscovery(t *testing.T) {
	isolateDiscovery(t)
	previous := log.Default()
	t.Cleanup(func() { log.SetDefault(previous) })
	var warnings bytes.Buffer
	logger := log.New()
	logger.SetOutput(&warnings)
	log.SetDefault(logger)
	root := t.TempDir()
	t.Chdir(root)
	dir := filepath.Join(root, "policy.d")
	require.NoError(t, os.Mkdir(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "widget.yaml"), []byte(unrelatedManifest), 0o600))
	bundle, err := LoadFromEnvironment()
	require.NoError(t, err)
	require.Nil(t, bundle)
	require.Contains(t, warnings.String(), "widget.yaml")
	require.Contains(t, warnings.String(), "atmos/v1 Policy")
	checkExplicit := func() {
		t.Helper()
		_, err := LoadDirectory(dir)
		require.ErrorIs(t, err, errUtils.ErrPolicyInvalid)
		_, err = LoadPlanDirectory(dir)
		require.ErrorIs(t, err, errUtils.ErrPolicyInvalid)
		t.Setenv("ATMOS_POLICY_DIR", dir)
		_, err = LoadFromEnvironment()
		require.ErrorIs(t, err, errUtils.ErrPolicyInvalid)
		t.Setenv("ATMOS_POLICY_DIR", "")
	}
	checkExplicit()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "core.yml"), []byte(testPlanManifest), 0o600))
	bundle, err = LoadFromEnvironment()
	require.NoError(t, err)
	require.Len(t, bundle.Rules, 1)
	require.Equal(t, "platform/no-deletes", bundle.Rules[0].ID)
	require.True(t, bundle.Rules[0].Effects.Deny)
	checkExplicit()

	// A closer directory of unrelated documents cannot hide a parent Core bundle.
	writeFixtureFile(t, root, "atmos.yaml")
	child := filepath.Join(root, "child")
	require.NoError(t, os.MkdirAll(filepath.Join(child, "policy.d"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(child, "policy.d", "widget.yaml"), []byte(unrelatedManifest), 0o600))
	t.Chdir(child)
	bundle, err = LoadFromEnvironment()
	require.NoError(t, err)
	require.NotNil(t, bundle)
	require.Len(t, bundle.Rules, 1)
}

func TestSharedPolicyDiscoveryRejectsInvalidDocuments(t *testing.T) {
	isolateDiscovery(t)
	t.Chdir(t.TempDir())
	require.NoError(t, os.Mkdir("policy.d", 0o700))
	require.NoError(t, os.WriteFile("policy.d/core.yaml", []byte(testPlanManifest), 0o600))
	for name, data := range map[string]string{
		"unknown field":      strings.Replace(testPlanManifest, "platform", "other", 1) + "unknown: true\n",
		"bad supported spec": "apiVersion: atmos/v1\nkind: Policy\nspec: []",
		"incomplete version": "apiVersion: example.org/\nkind: Widget",
		"missing version":    "kind: Widget",
		"blank version":      "apiVersion: '  '\nkind: Widget",
		"numeric alias":      "value: &v 2\napiVersion: *v\nkind: Widget",
		"mapping alias":      "value: &k {name: Policy}\napiVersion: atmos/v1\nkind: *k",
		"numeric version":    "apiVersion: 2\nkind: Widget",
		"missing kind":       "apiVersion: example.org/v1",
		"invalid kind":       "apiVersion: atmos/v1\nkind: [Policy]",
		"duplicate":          unrelatedManifest + "kind: Policy\n",
		"extra document":     unrelatedManifest + "---\n" + testPlanManifest,
		"malformed":          unrelatedManifest + "[",
	} {
		t.Run(name, func(t *testing.T) {
			require.NoError(t, os.WriteFile("policy.d/other.yaml", []byte(data), 0o600))
			bundle, err := LoadFromEnvironment()
			require.ErrorIs(t, err, errUtils.ErrPolicyInvalid)
			require.Nil(t, bundle)
		})
	}
}

func TestDiscoverySelectsSupportedPolicyType(t *testing.T) {
	isolateDiscovery(t)
	t.Chdir(t.TempDir())
	require.NoError(t, os.Mkdir("policy.d", 0o700))
	for name, data := range map[string]string{
		"version case":   strings.Replace(testPlanManifest, "atmos/v1", "Atmos/v1", 1),
		"kind case":      strings.Replace(testPlanManifest, "kind: Policy", "kind: policy", 1),
		"future version": strings.Replace(testPlanManifest, "atmos/v1", "atmos/v2", 1),
		"unknown kind":   strings.Replace(testPlanManifest, "kind: Policy", "kind: Widget", 1),
		"other group":    "apiVersion: example.org/v1\nkind: Policy\nspec: false",
		"escaped JSON":   `{"apiVersion":"example.org\u002fv1","kind":"Widget","spec":42}`,
		"opaque spec":    "apiVersion: v1\nkind: Widget\nspec: !!binary invalid-base64",
	} {
		t.Run(name, func(t *testing.T) {
			require.NoError(t, os.WriteFile("policy.d/other.yaml", []byte(data), 0o600))
			bundle, err := LoadFromEnvironment()
			require.NoError(t, err)
			require.Nil(t, bundle)
			_, err = LoadDirectory("policy.d")
			require.ErrorIs(t, err, errUtils.ErrPolicyInvalid)
		})
	}
}

func TestDiscoveryResolvesPolicyTypeAliases(t *testing.T) {
	isolateDiscovery(t)
	t.Chdir(t.TempDir())
	require.NoError(t, os.Mkdir("policy.d", 0o700))
	for field, value := range map[string]string{"apiVersion": "atmos/v1", "kind": "Policy"} {
		t.Run(field, func(t *testing.T) {
			manifest := strings.Replace(testPlanManifest, field+": "+value+"\n", "", 1)
			manifest = strings.Replace(manifest, "spec:\n", "  description: &type "+value+"\n"+field+": *type\nspec:\n", 1)
			require.NoError(t, os.WriteFile("policy.d/core.yaml", []byte(manifest), 0o600))
			explicit, err := LoadDirectory("policy.d")
			require.NoError(t, err)
			discovered, err := LoadFromEnvironment()
			require.NoError(t, err)
			require.NotNil(t, discovered)
			require.Len(t, discovered.Rules, 1)
			require.Equal(t, explicit.Rules[0].ID, discovered.Rules[0].ID)
			require.True(t, discovered.Rules[0].Effects.Deny)
		})
	}
}
