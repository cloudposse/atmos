package secret

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/secrets"
)

// The commands that reveal values batch their lookups first, so a 1Password service account
// pays one request for all of them.

func TestRunSecretPull_PrefetchesBeforeReading(t *testing.T) {
	setupIO(t)
	svc := newFakeSecretService()
	svc.declarations = []secrets.Declaration{{Name: "A"}, {Name: "B"}}
	svc.getValues["A"] = "1"
	svc.getValues["B"] = "2"
	installService(t, svc, nil)

	require.NoError(t, runSecretSubcommand(t, "pull", "--stack", "dev", "--component", "api"))

	assert.Equal(t, [][]string{{"A", "B"}}, svc.prefetchCalls)
	assert.Equal(t, []int{0}, svc.getsBeforePrefetch)
	require.Len(t, svc.getCalls, 2)
}

func TestRunSecretGet_PrefetchesBeforeReading(t *testing.T) {
	setupIO(t)
	svc := newFakeSecretService()
	svc.getValues["API_KEY"] = "s3cr3t"
	installService(t, svc, nil)

	require.NoError(t, runSecretSubcommand(t, "get", "API_KEY", "--stack", "dev", "--component", "api"))

	assert.Equal(t, [][]string{{"API_KEY"}}, svc.prefetchCalls)
	assert.Equal(t, []int{0}, svc.getsBeforePrefetch)
}

func TestResolveSecretEnv_PrefetchesBeforeReading(t *testing.T) {
	setupIO(t)
	svc := newFakeSecretService()
	svc.declarations = []secrets.Declaration{{Name: "A"}, {Name: "B"}}
	svc.getValues["A"] = "1"
	svc.getValues["B"] = "2"

	_, count, err := resolveSecretEnv(svc, &schema.AtmosConfiguration{})
	require.NoError(t, err)

	assert.Equal(t, 2, count)
	assert.Equal(t, [][]string{{"A", "B"}}, svc.prefetchCalls)
	assert.Equal(t, []int{0}, svc.getsBeforePrefetch)
}

// TestEnumeratedSecretRows_ChecksSharedSecretOnce proves `secret list --verify` checks a
// stack-scoped secret once per stack, not once per component instance that inherits it.
func TestEnumeratedSecretRows_ChecksSharedSecretOnce(t *testing.T) {
	setupIO(t)
	overrideEnumerateScopes(t, []scopeEntry{
		{Stack: "core-guests", Component: "vm-a"},
		{Stack: "core-guests", Component: "vm-b"},
		{Stack: "core-guests", Component: "vm-c"},
	}, nil)
	var services []*fakeSecretService
	orig := loadServiceForListFn
	loadServiceForListFn = func(secretScope, bool) (secretService, error) {
		svc := newFakeSecretService()
		svc.statuses = []secrets.Status{
			{Declaration: secrets.Declaration{Name: "PVE_ROOT_PASSWORD", Scope: secrets.ScopeStack}, Initialized: true},
			{Declaration: secrets.Declaration{Name: "VM_TOKEN", Scope: secrets.ScopeInstance}, Initialized: true},
		}
		services = append(services, svc)
		return svc, nil
	}
	t.Cleanup(func() { loadServiceForListFn = orig })

	rows, err := enumeratedSecretRows(secretScope{}, true)
	require.NoError(t, err)

	require.Len(t, services, 3)
	assert.Empty(t, services[0].statusSkipped, "the first instance checks the shared secret")
	assert.Equal(t, []string{"PVE_ROOT_PASSWORD"}, services[1].statusSkipped)
	assert.Equal(t, []string{"PVE_ROOT_PASSWORD"}, services[2].statusSkipped)
	require.Len(t, rows, 4, "one shared row plus one row per instance")
	assert.Equal(t, "*", rows[0]["component"])
	assert.Equal(t, "vm-c", rows[3]["component"])
}
