package operator

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

const teardownRepository = "https://example.com/infra.git"

func newTeardownRun(t *testing.T, spec *componentSpec) *componentReconciliation {
	t.Helper()
	o := object(Component)
	o.SetNamespace("tenant")
	o.SetName("component")
	o.SetUID("component-uid")
	o.SetGeneration(1)
	o.SetFinalizers([]string{finalizer})
	c := fake.NewClientBuilder().WithObjects(o).WithStatusSubresource(o).WithInterceptorFuncs(interceptor.Funcs{
		Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			// Assign the Pod UID normally supplied by the API server.
			obj.SetUID(types.UID(obj.GetName() + "-uid"))
			return c.Create(ctx, obj, opts...)
		},
	}).Build()
	r := &componentReconciliation{reconciler: &reconciler{Client: c}, object: o, spec: *spec}
	refreshTeardownRun(t, r)
	return r
}

func refreshTeardownRun(t *testing.T, r *componentReconciliation) {
	t.Helper()
	o := object(Component)
	require.NoError(t, r.Get(t.Context(), client.ObjectKeyFromObject(r.object), o))
	r.object = o
	s, err := field[status](o, "status")
	require.NoError(t, err)
	r.status = s
}

func teardownPod(t *testing.T, r *componentReconciliation) *core.Pod {
	t.Helper()
	var list core.PodList
	require.NoError(t, r.List(t.Context(), &list, client.InNamespace(r.object.GetNamespace())))
	require.Len(t, list.Items, 1)
	return &list.Items[0]
}

func TestLostRunnerUsesDurableTeardownCheckout(t *testing.T) {
	ctx := t.Context()
	spec := componentSpec{Kind: "terraform", Stack: "prod", Component: "app", Revision: strings.Repeat("a", 40), ApprovePlan: "reviewed", Destroy: true}
	r := newTeardownRun(t, &spec)
	require.NoError(t, r.schedule(ctx, teardownRepository))
	p := teardownPod(t, r)
	require.Contains(t, p.Spec.SchedulingGates, core.PodSchedulingGate{Name: deployIdentityGate})
	refreshTeardownRun(t, r)
	original := r.Client
	r.Client = interceptor.NewClient(original.(client.WithWatch), interceptor.Funcs{
		SubResourceUpdate: func(context.Context, client.Client, string, client.Object, ...client.SubResourceUpdateOption) error {
			return context.DeadlineExceeded
		},
	})
	require.ErrorIs(t, r.observePod(ctx, p), context.DeadlineExceeded)
	r.Client = original
	require.NotEmpty(t, teardownPod(t, r).Spec.SchedulingGates)
	refreshTeardownRun(t, r)
	require.Nil(t, r.status.PendingDeploy)
	require.NoError(t, r.observePod(ctx, p))
	refreshTeardownRun(t, r)
	require.Equal(t, p.UID, r.status.PendingDeploy.PodUID)
	require.Equal(t, spec, r.status.PendingDeploy.Spec)
	require.Equal(t, teardownRepository, r.status.PendingDeploy.Repository)
	p = teardownPod(t, r)
	require.NotEmpty(t, p.Spec.SchedulingGates)
	require.NoError(t, r.observePod(ctx, p))
	p = teardownPod(t, r)
	require.Empty(t, p.Spec.SchedulingGates)
	require.NoError(t, r.Delete(ctx, p))
	require.NoError(t, r.Delete(ctx, r.object))
	refreshTeardownRun(t, r)
	// Reconcile a restarted controller after both the Pod and source changed.
	r.spec.Revision = strings.Repeat("b", 40)
	require.NoError(t, r.component(ctx))
	destroyPod := teardownPod(t, r)
	checkout, destroy, err := podCheckout(destroyPod)
	require.NoError(t, err)
	require.True(t, destroy)
	require.Equal(t, spec, checkout.Spec)
	require.Equal(t, teardownRepository, checkout.Repository)
	require.Empty(t, destroyPod.Spec.SchedulingGates)
	refreshTeardownRun(t, r)
	require.Contains(t, r.object.GetFinalizers(), finalizer)
}

func TestUnstartedPodCancelledOnDeletion(t *testing.T) {
	ctx := t.Context()
	r := newTeardownRun(t, &componentSpec{Revision: strings.Repeat("a", 40), ApprovePlan: "auto", Destroy: true})
	require.NoError(t, r.schedule(ctx, teardownRepository))
	refreshTeardownRun(t, r)
	require.NoError(t, r.observePod(ctx, teardownPod(t, r)))
	refreshTeardownRun(t, r)
	require.NotNil(t, r.status.PendingDeploy)
	require.NoError(t, r.Delete(ctx, r.object))
	refreshTeardownRun(t, r)
	require.NoError(t, r.component(ctx))
	refreshTeardownRun(t, r)
	require.Nil(t, r.status.PendingDeploy)
	require.Nil(t, r.status.AppliedSpec)
	require.NoError(t, r.component(ctx))
	require.True(t, apierrors.IsNotFound(r.Get(ctx, client.ObjectKeyFromObject(r.object), object(Component))))
}

func TestIneligibleRunsDoNotReserveTeardown(t *testing.T) {
	for _, spec := range []componentSpec{{Destroy: true}, {Destroy: true, PlanOnly: true, ApprovePlan: "auto"}} {
		r := newTeardownRun(t, &spec)
		require.NoError(t, r.schedule(t.Context(), teardownRepository))
		require.Empty(t, teardownPod(t, r).Spec.SchedulingGates)
		refreshTeardownRun(t, r)
		require.Nil(t, r.status.PendingDeploy)
	}
}

func TestReplacementMismatchRetainsLostRun(t *testing.T) {
	ctx := t.Context()
	spec := componentSpec{Revision: strings.Repeat("b", 40), ApprovePlan: "reviewed", Destroy: true}
	r := newTeardownRun(t, &spec)
	require.NoError(t, r.schedule(ctx, teardownRepository))
	refreshTeardownRun(t, r)
	p := teardownPod(t, r)
	old := &deployAttempt{Repository: teardownRepository, Spec: componentSpec{Revision: strings.Repeat("a", 40)}, PodUID: "vanished"}
	r.status.PendingDeploy = old
	require.NoError(t, r.observePod(ctx, p))
	refreshTeardownRun(t, r)
	require.Equal(t, old.Spec, *r.status.AppliedSpec)
	require.Equal(t, p.UID, r.status.PendingDeploy.PodUID)
	require.NoError(t, r.observePod(ctx, teardownPod(t, r)))
	p = teardownPod(t, r)
	p.Status.Phase = core.PodSucceeded
	p.Status.ContainerStatuses = []core.ContainerStatus{{Name: "runner", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{Message: `{"reason":"PlanMismatch"}`}}}}
	require.NoError(t, r.observePod(ctx, p))
	refreshTeardownRun(t, r)
	require.Nil(t, r.status.PendingDeploy)
	require.Equal(t, old.Spec, *r.status.AppliedSpec)
	require.Equal(t, old.Repository, r.status.AppliedRepository)
}

func TestFirstMismatchClearsTeardownReservation(t *testing.T) {
	spec := componentSpec{Revision: strings.Repeat("a", 40), ApprovePlan: "reviewed"}
	r := newTeardownRun(t, &spec)
	require.NoError(t, r.schedule(t.Context(), teardownRepository))
	p := teardownPod(t, r)
	// An admission-injected sidecar must never supply the teardown identity.
	p.Spec.Containers = append([]core.Container{{Name: "sidecar"}}, p.Spec.Containers...)
	checkout, _, err := podCheckout(p)
	require.NoError(t, err)
	r.status.PendingDeploy = checkout
	require.NoError(t, r.status.recordFinishedPod(p, &runResult{Reason: "PlanMismatch"}, "PlanMismatch"))
	require.Nil(t, r.status.PendingDeploy)
	require.Nil(t, r.status.AppliedSpec)
}
