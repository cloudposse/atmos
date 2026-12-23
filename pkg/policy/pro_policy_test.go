package policy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
)

const proManifest = `apiVersion: pro.atmos.tools/v1
kind: Policy
metadata: {name: cloud}
spec: {proOnly: true}
`

func TestSharedPolicyDiscovery(t *testing.T) {
	isolateDiscovery(t)
	root := t.TempDir()
	t.Chdir(root)
	dir := filepath.Join(root, "policy.d")
	require.NoError(t, os.Mkdir(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "cloud.yaml"), []byte(proManifest), 0o600))
	bundle, err := LoadFromEnvironment()
	require.NoError(t, err)
	require.Nil(t, bundle)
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

	// A closer Pro-only directory cannot hide a parent Core bundle.
	writeFixtureFile(t, root, "atmos.yaml")
	child := filepath.Join(root, "child")
	require.NoError(t, os.MkdirAll(filepath.Join(child, "policy.d"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(child, "policy.d", "cloud.yaml"), []byte(proManifest), 0o600))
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
		"future Core":        strings.Replace(testPlanManifest, "atmos/v1", "atmos/v2", 1),
		"unknown Core field": strings.Replace(testPlanManifest, "platform", "other", 1) + "unknown: true\n",
		"unknown group":      strings.Replace(proManifest, "pro.atmos.tools", "other.atmos.tools", 1),
		"bad version":        strings.Replace(proManifest, "/v1", "/", 1),
		"wrong kind":         strings.Replace(proManifest, "Policy", "Other", 1),
		"missing name":       strings.Replace(proManifest, "cloud", "null", 1),
		"invalid spec":       strings.Replace(proManifest, "{proOnly: true}", "[]", 1),
		"extra field":        proManifest + "unknown: true\n",
		"duplicate":          proManifest + "kind: Policy\n",
		"extra document":     proManifest + "---\n" + testPlanManifest,
		"malformed":          proManifest + "[",
	} {
		t.Run(name, func(t *testing.T) {
			require.NoError(t, os.WriteFile("policy.d/other.yaml", []byte(data), 0o600))
			bundle, err := LoadFromEnvironment()
			require.ErrorIs(t, err, errUtils.ErrPolicyInvalid)
			require.Nil(t, bundle)
		})
	}
}
