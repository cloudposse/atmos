package kubernetes

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/component/output"
	"github.com/cloudposse/atmos/pkg/schema"
)

func outputConfigMap(name string) *unstructured.Unstructured {
	obj := &unstructured.Unstructured{Object: map[string]any{}}
	obj.SetAPIVersion("v1")
	obj.SetKind("ConfigMap")
	obj.SetName(name)
	return obj
}

func k8sRequest() *output.Request {
	return &output.Request{Ref: output.ComponentRef{Component: "app", Stack: "prod"}}
}

func staticLoader(objects []*unstructured.Unstructured, err error) objectLoader {
	return func(*output.Request) ([]*unstructured.Unstructured, error) { return objects, err }
}

func TestOutputReader_Read(t *testing.T) {
	tests := []struct {
		name    string
		load    objectLoader
		probe   clusterProbe
		wantErr error
		wantMsg string
		check   func(*testing.T, output.Set)
	}{
		{
			name: "all objects exist",
			load: staticLoader([]*unstructured.Unstructured{outputConfigMap("one"), outputConfigMap("two")}, nil),
			probe: func(context.Context, []*unstructured.Unstructured) (string, []string, error) {
				return "web", nil, nil
			},
			check: func(t *testing.T, set output.Set) {
				namespace, err := set.Get(OutputKeyNamespace)
				require.NoError(t, err)
				assert.Equal(t, "web", namespace)
				resources, err := set.Get(OutputKeyResources)
				require.NoError(t, err)
				assert.Equal(t, []string{"ConfigMap/one", "ConfigMap/two"}, resources)
			},
		},
		{
			name: "an object is missing from the cluster",
			load: staticLoader([]*unstructured.Unstructured{outputConfigMap("one")}, nil),
			probe: func(context.Context, []*unstructured.Unstructured) (string, []string, error) {
				return "web", []string{"ConfigMap/one"}, nil
			},
			wantErr: errUtils.ErrOutputNotFound,
			wantMsg: "ConfigMap/one",
		},
		{
			name:    "no objects declared",
			load:    staticLoader(nil, nil),
			probe:   nil,
			wantErr: errUtils.ErrOutputNotFound,
			wantMsg: "no Kubernetes objects",
		},
		{
			name: "unreachable cluster is not reported as no output",
			load: staticLoader([]*unstructured.Unstructured{outputConfigMap("one")}, nil),
			probe: func(context.Context, []*unstructured.Unstructured) (string, []string, error) {
				return "", nil, errors.New("connection refused")
			},
			wantMsg: "connection refused",
		},
		{
			name:    "manifests that cannot be loaded",
			load:    staticLoader(nil, errors.New("bad manifest")),
			wantMsg: "bad manifest",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			set, err := NewOutputReader(tt.load, tt.probe).Read(context.Background(), k8sRequest())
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
	contract := NewOutputReader(nil, nil).Contract()
	assert.Equal(t, "kubernetes", contract.Type)
	assert.Equal(t, []string{"namespace", "resources"}, contract.Identifying)
	assert.Empty(t, contract.Metadata)

	reader, err := output.Default().ReaderFor("kubernetes")
	require.NoError(t, err)
	assert.Equal(t, "kubernetes", reader.Contract().Type)
}

func TestLoadDeclaredObjects_InlineManifests(t *testing.T) {
	req := k8sRequest()
	req.AtmosConfig = &schema.AtmosConfiguration{}
	req.Section = map[string]any{
		"manifests": []any{map[string]any{
			"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "inline"},
		}},
	}
	objects, err := loadDeclaredObjects(req)
	require.NoError(t, err)
	require.Len(t, objects, 1)
	assert.Equal(t, "ConfigMap/inline", resourceName(objects[0]))
}
