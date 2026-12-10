package kubernetes

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/component/output"
	"github.com/cloudposse/atmos/pkg/component/output/sourceauth"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/schema"
)

// A read reaches the cluster with the identity of the source component, never the reader's (FR-007d).
func identityRequest(withAuth bool) *output.Request {
	section := map[string]any{}
	if withAuth {
		section[cfg.AuthSectionName] = map[string]any{"identities": map[string]any{"deploy": map[string]any{"kind": "aws/permission-set", "default": true}}}
	}
	return &output.Request{
		Ref:         output.ComponentRef{Component: "app", Stack: "prod"},
		Section:     section,
		AtmosConfig: &schema.AtmosConfiguration{},
	}
}

func fakeIdentity(t *testing.T, err error) *int {
	t.Helper()
	calls := 0
	old := sourceauth.Prepare
	sourceauth.Prepare = func(context.Context, *schema.AtmosConfiguration, string) ([]string, error) {
		calls++
		return append(os.Environ(), "ATMOS_TEST_SOURCE_TOKEN=from-source"), err
	}
	t.Cleanup(func() { sourceauth.Prepare = old })
	return &calls
}

func TestOutputReader_UsesTheSourceIdentity(t *testing.T) {
	require.NoError(t, os.Unsetenv("ATMOS_TEST_SOURCE_TOKEN"))
	calls := fakeIdentity(t, nil)
	var seen string
	load := func(*output.Request) ([]*unstructured.Unstructured, error) {
		return []*unstructured.Unstructured{{Object: map[string]any{"kind": "ConfigMap", "metadata": map[string]any{"name": "a"}}}}, nil
	}
	probe := func(context.Context, []*unstructured.Unstructured) (string, []string, error) {
		seen = os.Getenv("ATMOS_TEST_SOURCE_TOKEN")
		return "default", nil, nil
	}

	set, err := NewOutputReader(load, probe).Read(context.Background(), identityRequest(true))

	require.NoError(t, err)
	assert.NotEmpty(t, set.Keys())
	assert.Equal(t, "from-source", seen, "the lookup runs with the environment of the source identity")
	assert.Equal(t, 1, *calls)
	_, left := os.LookupEnv("ATMOS_TEST_SOURCE_TOKEN")
	assert.False(t, left, "the environment is restored after the read")
}

func TestOutputReader_NoAuthSectionUsesTheAmbientDefault(t *testing.T) {
	require.NoError(t, os.Unsetenv("ATMOS_TEST_SOURCE_TOKEN"))
	calls := fakeIdentity(t, nil)
	var seen string
	load := func(*output.Request) ([]*unstructured.Unstructured, error) {
		return []*unstructured.Unstructured{{Object: map[string]any{"kind": "ConfigMap", "metadata": map[string]any{"name": "a"}}}}, nil
	}
	probe := func(context.Context, []*unstructured.Unstructured) (string, []string, error) {
		seen = os.Getenv("ATMOS_TEST_SOURCE_TOKEN")
		return "default", nil, nil
	}

	_, err := NewOutputReader(load, probe).Read(context.Background(), identityRequest(false))

	require.NoError(t, err)
	assert.Empty(t, seen)
	assert.Zero(t, *calls, "a source with no auth section authenticates nothing")
}

func TestOutputReader_AuthenticationFailureStopsTheRead(t *testing.T) {
	fakeIdentity(t, errors.New("sso expired"))
	var seen string
	load := func(*output.Request) ([]*unstructured.Unstructured, error) {
		return []*unstructured.Unstructured{{Object: map[string]any{"kind": "ConfigMap", "metadata": map[string]any{"name": "a"}}}}, nil
	}
	probe := func(context.Context, []*unstructured.Unstructured) (string, []string, error) {
		seen = os.Getenv("ATMOS_TEST_SOURCE_TOKEN")
		return "default", nil, nil
	}

	_, err := NewOutputReader(load, probe).Read(context.Background(), identityRequest(true))

	require.ErrorIs(t, err, errUtils.ErrFailedToInitializeAuthManager)
	assert.Empty(t, seen, "no cluster call after a failed authentication")
}
