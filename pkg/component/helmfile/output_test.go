package helmfile

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/component/output"
)

func helmfileRequest(component string, section map[string]any) *output.Request {
	return &output.Request{Ref: output.ComponentRef{Component: component, Stack: "prod"}, Section: section}
}

func TestOutputReader_Read(t *testing.T) {
	tests := []struct {
		name          string
		component     string
		section       map[string]any
		wantRelease   string
		wantNamespace string
	}{
		{
			name:          "declared release and namespace",
			component:     "infra/nginx",
			section:       map[string]any{"output": map[string]any{"release": "ingress", "namespace": "edge"}},
			wantRelease:   "ingress",
			wantNamespace: "edge",
		},
		{
			name:          "namespace from vars",
			component:     "infra/nginx",
			section:       map[string]any{"vars": map[string]any{"namespace": "web"}},
			wantRelease:   "nginx",
			wantNamespace: "web",
		},
		{
			name:          "defaults",
			component:     "nginx",
			section:       map[string]any{},
			wantRelease:   "nginx",
			wantNamespace: "default",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lookup := func(name, namespace string) (int, bool, error) {
				assert.Equal(t, tt.wantRelease, name)
				assert.Equal(t, tt.wantNamespace, namespace)
				return 4, true, nil
			}
			set, err := NewOutputReader(lookup).Read(context.Background(), helmfileRequest(tt.component, tt.section))
			require.NoError(t, err)

			release, err := set.Get(OutputKeyRelease)
			require.NoError(t, err)
			assert.Equal(t, tt.wantRelease, release)
			revision, err := set.Get(OutputKeyRevision)
			require.NoError(t, err)
			assert.Equal(t, 4, revision)
			assert.Equal(t, []string{"namespace", "release", "revision"}, set.Keys())
		})
	}
}

func TestOutputReader_Failures(t *testing.T) {
	t.Run("release not deployed", func(t *testing.T) {
		lookup := func(string, string) (int, bool, error) { return 0, false, nil }
		_, err := NewOutputReader(lookup).Read(context.Background(), helmfileRequest("nginx", map[string]any{}))
		require.ErrorIs(t, err, errUtils.ErrOutputNotFound)
		assert.Contains(t, err.Error(), "output.release", "the hint names the declaration")
	})
	t.Run("unreachable cluster is not reported as no output", func(t *testing.T) {
		lookup := func(string, string) (int, bool, error) { return 0, false, errors.New("connection refused") }
		_, err := NewOutputReader(lookup).Read(context.Background(), helmfileRequest("nginx", map[string]any{}))
		require.Error(t, err)
		assert.NotErrorIs(t, err, errUtils.ErrOutputNotFound)
		assert.Contains(t, err.Error(), "connection refused")
	})
}

func TestOutputReader_ContractAndRegistration(t *testing.T) {
	contract := NewOutputReader(nil).Contract()
	assert.Equal(t, "helmfile", contract.Type)
	assert.Equal(t, []string{"release", "namespace", "revision"}, contract.Identifying)

	reader, err := output.Default().ReaderFor("helmfile")
	require.NoError(t, err)
	assert.Equal(t, "helmfile", reader.Contract().Type)
}
