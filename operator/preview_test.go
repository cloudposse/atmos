package operator

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/cloudposse/atmos/operator/internal/api"
)

func TestDisabledBranchPlanFinishesWithoutReceipt(t *testing.T) {
	t.Setenv("GITHUB_STEP_SUMMARY", "")
	var creates int
	c := fake.NewClientBuilder().WithInterceptorFuncs(interceptor.Funcs{
		Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			creates++
			require.Equal(t, api.Component, obj.GetObjectKind().GroupVersionKind().Kind)
			preview := obj.(*unstructured.Unstructured)
			preview.SetGeneration(1)
			preview.Object["status"] = map[string]any{"finishedRun": "runner", "finishedGeneration": int64(1), "runReason": api.ReasonSkipped}
			return c.Create(ctx, obj, opts...)
		},
	}).Build()
	cluster := Cluster{Client: c, Namespace: "tenant"}
	var output bytes.Buffer
	require.NoError(t, cluster.PreviewComponent(t.Context(), &output, []string{"repo", "revision", "prod", "app"}, PreviewOptions{Kind: "helm"}))
	require.Equal(t, 1, creates)
	require.Equal(t, "Skipped disabled component app in stack prod.\n", output.String())
}
