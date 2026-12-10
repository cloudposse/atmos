package helm

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/component/output"
)

func helmRequest(component string, section map[string]any) *output.Request {
	return &output.Request{Ref: output.ComponentRef{Component: component, Stack: "prod"}, Section: section}
}

func TestOutputReader_Read(t *testing.T) {
	tests := []struct {
		name      string
		component string
		section   map[string]any
		lookup    releaseLookup
		wantErr   error
		wantMsg   string
		check     func(*testing.T, output.Set)
	}{
		{
			name:      "declared name and namespace",
			component: "infra/ingress",
			section:   map[string]any{"name": "nginx", "namespace": "edge"},
			lookup: func(name, namespace string) (int, bool, error) {
				assert.Equal(t, "nginx", name)
				assert.Equal(t, "edge", namespace)
				return 7, true, nil
			},
			check: func(t *testing.T, set output.Set) {
				release, err := set.Get(OutputKeyRelease)
				require.NoError(t, err)
				assert.Equal(t, "nginx", release)
				revision, err := set.Get(OutputKeyRevision)
				require.NoError(t, err)
				assert.Equal(t, 7, revision)
				assert.Equal(t, []string{"namespace", "release", "revision"}, set.Keys())
			},
		},
		{
			name:      "release name defaults to the last path segment, namespace to default",
			component: "infra/ingress",
			section:   map[string]any{},
			lookup: func(name, namespace string) (int, bool, error) {
				assert.Equal(t, "ingress", name)
				assert.Equal(t, defaultNamespace, namespace)
				return 1, true, nil
			},
			check: func(t *testing.T, set output.Set) {
				namespace, err := set.Get(OutputKeyNamespace)
				require.NoError(t, err)
				assert.Equal(t, defaultNamespace, namespace)
			},
		},
		{
			name:      "release not deployed",
			component: "ingress",
			section:   map[string]any{},
			lookup:    func(string, string) (int, bool, error) { return 0, false, nil },
			wantErr:   errUtils.ErrOutputNotFound,
			wantMsg:   "not deployed",
		},
		{
			name:      "unreachable cluster is not reported as no output",
			component: "ingress",
			section:   map[string]any{},
			lookup:    func(string, string) (int, bool, error) { return 0, false, errors.New("connection refused") },
			wantMsg:   "connection refused",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			set, err := NewOutputReader(tt.lookup).Read(context.Background(), helmRequest(tt.component, tt.section))
			if tt.wantErr != nil || tt.wantMsg != "" {
				require.Error(t, err)
				if tt.wantErr != nil {
					require.ErrorIs(t, err, tt.wantErr)
				} else {
					assert.NotErrorIs(t, err, errUtils.ErrOutputNotFound)
				}
				assert.Contains(t, err.Error(), tt.wantMsg)
				return
			}
			require.NoError(t, err)
			tt.check(t, set)
		})
	}
}

func TestOutputReader_ContractAndRegistration(t *testing.T) {
	contract := NewOutputReader(nil).Contract()
	assert.Equal(t, "helm", contract.Type)
	assert.Equal(t, []string{"release", "namespace", "revision"}, contract.Identifying)
	assert.Empty(t, contract.Metadata)

	reader, err := output.Default().ReaderFor("helm")
	require.NoError(t, err)
	assert.Equal(t, "helm", reader.Contract().Type)
}
