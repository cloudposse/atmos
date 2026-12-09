package operator

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

func TestDeleteQualifiedComponentWaitsForResolvedObject(t *testing.T) {
	obj := object(Component)
	obj.SetName("platform-app")
	obj.SetNamespace("tenant")
	obj.SetUID("original")
	obj.Object[specField] = map[string]any{"stack": "prod", "component": "app"}
	var observed []client.ObjectKey
	c := fake.NewClientBuilder().WithObjects(obj).WithInterceptorFuncs(interceptor.Funcs{
		Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
			observed = append(observed, key)
			return c.Get(ctx, key, obj, opts...)
		},
	}).Build()
	cluster := Cluster{Client: c, Namespace: "tenant"}
	require.NoError(t, cluster.Delete(t.Context(), "prod/app"))
	require.Equal(t, []client.ObjectKey{client.ObjectKeyFromObject(obj)}, observed)
}
