package sourceauth

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/component/output"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/schema"
)

// A compile-time guard: a rename of these fields fails the build here.
var _ = schema.AtmosConfiguration{Auth: schema.AuthConfig{}}

func request(section map[string]any) *output.Request {
	return &output.Request{
		Ref:         output.ComponentRef{Component: "source", Stack: "prod"},
		Section:     section,
		AtmosConfig: &schema.AtmosConfiguration{},
	}
}

func withIdentity() map[string]any {
	return map[string]any{cfg.AuthSectionName: map[string]any{"identities": map[string]any{"deploy": map[string]any{"kind": "aws/permission-set", "default": true}}}}
}

// stubPrepare replaces the authentication step and records the identity it was asked for.
func stubPrepare(t *testing.T, env []string, err error) *[]string {
	t.Helper()
	var asked []string
	old := Prepare
	Prepare = func(_ context.Context, _ *schema.AtmosConfiguration, identity string) ([]string, error) {
		asked = append(asked, identity)
		return append(os.Environ(), env...), err
	}
	t.Cleanup(func() { Prepare = old })
	return &asked
}

func TestEnvironment_NoAuthSectionUsesTheAmbientDefault(t *testing.T) {
	asked := stubPrepare(t, []string{"SOURCEAUTH_TOKEN=secret"}, nil)

	env, err := Environment(context.Background(), request(map[string]any{}))

	require.NoError(t, err)
	assert.Empty(t, env)
	assert.Empty(t, *asked, "a source with no auth section authenticates nothing")
}

func TestEnvironment_SourceIdentityEnvironment(t *testing.T) {
	asked := stubPrepare(t, []string{"SOURCEAUTH_TOKEN=secret"}, nil)

	env, err := Environment(context.Background(), request(withIdentity()))

	require.NoError(t, err)
	assert.Equal(t, []string{"SOURCEAUTH_TOKEN=secret"}, env, "only the variables the identity adds")
	assert.Equal(t, []string{"deploy"}, *asked, "the identity of the source component is used")
}

func TestEnvironment_AuthenticationFailureNamesTheSource(t *testing.T) {
	stubPrepare(t, nil, errors.New("sso expired"))

	_, err := Environment(context.Background(), request(withIdentity()))

	require.ErrorIs(t, err, errUtils.ErrFailedToInitializeAuthManager)
	assert.Contains(t, err.Error(), `"source"`)
	assert.Contains(t, err.Error(), `"prod"`)
	assert.Contains(t, err.Error(), "sso expired")
}

func TestRun_SetsAndRestoresTheEnvironment(t *testing.T) {
	stubPrepare(t, []string{"SOURCEAUTH_TOKEN=secret"}, nil)
	require.NoError(t, os.Unsetenv("SOURCEAUTH_TOKEN"))

	var inside string
	err := Run(context.Background(), request(withIdentity()), func() error {
		inside = os.Getenv("SOURCEAUTH_TOKEN")
		return nil
	})

	require.NoError(t, err)
	assert.Equal(t, "secret", inside)
	_, still := os.LookupEnv("SOURCEAUTH_TOKEN")
	assert.False(t, still, "the variable is removed after the read")
}

func TestRun_RestoresAnExistingValue(t *testing.T) {
	stubPrepare(t, []string{"SOURCEAUTH_TOKEN=new"}, nil)
	t.Setenv("SOURCEAUTH_TOKEN", "old")

	require.NoError(t, Run(context.Background(), request(withIdentity()), func() error { return nil }))

	assert.Equal(t, "old", os.Getenv("SOURCEAUTH_TOKEN"))
}

func TestRun_FailureDoesNotRunTheRead(t *testing.T) {
	stubPrepare(t, nil, errors.New("denied"))
	ran := false

	err := Run(context.Background(), request(withIdentity()), func() error { ran = true; return nil })

	require.Error(t, err)
	assert.False(t, ran)
}

func TestRun_ReadErrorIsReturnedAndEnvironmentRestored(t *testing.T) {
	stubPrepare(t, []string{"SOURCEAUTH_TOKEN=secret"}, nil)
	boom := errors.New("cluster down")

	err := Run(context.Background(), request(withIdentity()), func() error { return boom })

	require.ErrorIs(t, err, boom)
	_, still := os.LookupEnv("SOURCEAUTH_TOKEN")
	assert.False(t, still)
}

func TestRun_ReadsWithAnIdentityRunOneAtATime(t *testing.T) {
	stubPrepare(t, []string{"SOURCEAUTH_TOKEN=secret"}, nil)
	var mu sync.Mutex
	active, peak := 0, 0
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = Run(context.Background(), request(withIdentity()), func() error {
				mu.Lock()
				active++
				peak = max(peak, active)
				mu.Unlock()
				mu.Lock()
				active--
				mu.Unlock()
				return nil
			})
		}()
	}
	wg.Wait()
	assert.Equal(t, 1, peak, "the process environment is shared, so reads that change it are serialized")
}
