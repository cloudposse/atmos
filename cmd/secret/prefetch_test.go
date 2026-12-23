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
