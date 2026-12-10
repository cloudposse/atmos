package controller

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/cloudposse/atmos/operator/internal/api"
)

const teardownRepository = "https://example.com/infra.git"

func newTeardownRun(t *testing.T, spec *api.ComponentSpec) *componentReconciliation {
	t.Helper()
	o := api.Object(api.Component)
	o.SetNamespace("tenant")
	o.SetName("component")
	o.SetUID("component-uid")
	o.SetGeneration(1)
	o.SetFinalizers([]string{finalizer})
	fields, err := runtime.DefaultUnstructuredConverter.ToUnstructured(spec)
	require.NoError(t, err)
	o.Object[api.SpecField] = fields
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
	o := api.Object(api.Component)
	require.NoError(t, r.Get(t.Context(), client.ObjectKeyFromObject(r.object), o))
	r.object = o
	s, err := api.Field[status](o, "status")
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
	spec := api.ComponentSpec{Kind: "terraform", Stack: "prod", Component: "app", Revision: strings.Repeat("a", 40), ApprovePlan: "reviewed", Destroy: true}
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
	r := newTeardownRun(t, &api.ComponentSpec{Revision: strings.Repeat("a", 40), ApprovePlan: "auto", Destroy: true})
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
	require.True(t, apierrors.IsNotFound(r.Get(ctx, client.ObjectKeyFromObject(r.object), api.Object(api.Component))))
}

func TestIneligibleRunsDoNotReserveTeardown(t *testing.T) {
	for _, spec := range []api.ComponentSpec{{Destroy: true}, {Destroy: true, PlanOnly: true, ApprovePlan: "auto"}} {
		r := newTeardownRun(t, &spec)
		require.NoError(t, r.schedule(t.Context(), teardownRepository))
		require.Empty(t, teardownPod(t, r).Spec.SchedulingGates)
		refreshTeardownRun(t, r)
		require.Nil(t, r.status.PendingDeploy)
	}
}

func TestReplacementMismatchRetainsLostRun(t *testing.T) {
	ctx := t.Context()
	spec := api.ComponentSpec{Revision: strings.Repeat("b", 40), ApprovePlan: "reviewed", Destroy: true}
	r := newTeardownRun(t, &spec)
	require.NoError(t, r.schedule(ctx, teardownRepository))
	refreshTeardownRun(t, r)
	p := teardownPod(t, r)
	old := &api.DeployAttempt{Repository: teardownRepository, Spec: api.ComponentSpec{Revision: strings.Repeat("a", 40)}, PodUID: "vanished"}
	r.status.PendingDeploy = old
	require.NoError(t, r.observePod(ctx, p))
	refreshTeardownRun(t, r)
	require.Nil(t, r.status.AppliedSpec)
	require.Equal(t, []api.DeployAttempt{*old}, r.status.RetainedTeardowns)
	require.Equal(t, p.UID, r.status.PendingDeploy.PodUID)
	require.NoError(t, r.observePod(ctx, teardownPod(t, r)))
	p = teardownPod(t, r)
	p.Status.Phase = core.PodSucceeded
	p.Status.ContainerStatuses = []core.ContainerStatus{{Name: "runner", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{Message: `{"reason":"PlanMismatch"}`}}}}
	require.NoError(t, r.observePod(ctx, p))
	refreshTeardownRun(t, r)
	require.Nil(t, r.status.PendingDeploy)
	require.Nil(t, r.status.AppliedSpec)
	require.Equal(t, []api.DeployAttempt{*old}, r.status.RetainedTeardowns)
}

func TestFirstMismatchClearsTeardownReservation(t *testing.T) {
	spec := api.ComponentSpec{Revision: strings.Repeat("a", 40), ApprovePlan: "reviewed"}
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

func TestDeleteRetiresKnownAndMissingPodCheckouts(t *testing.T) {
	first := api.ComponentSpec{Kind: "terraform", Stack: "prod", Component: "app", Revision: strings.Repeat("a", 40), ApprovePlan: "auto", Destroy: true}
	for _, test := range []struct {
		name                string
		component, revision string
	}{
		{name: "commit changed the backend", component: first.Component, revision: strings.Repeat("b", 40)},
		{name: "same commit but different component", component: "new-app", revision: first.Revision},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := t.Context()
			second := first
			second.Component, second.Revision = test.component, test.revision
			r := newTeardownRun(t, &second)
			r.status.AppliedSpec = &first
			r.status.AppliedRepository = teardownRepository
			require.NoError(t, r.schedule(ctx, teardownRepository))
			refreshTeardownRun(t, r)
			pod := teardownPod(t, r)
			require.NoError(t, r.observePod(ctx, pod))
			refreshTeardownRun(t, r)
			require.Equal(t, pod.UID, r.status.PendingDeploy.PodUID)
			// Disappear after reservation and before gate release. The controller
			// cannot infer whether the missing Pod created any resources.
			require.NotEmpty(t, teardownPod(t, r).Spec.SchedulingGates)
			require.NoError(t, r.Delete(ctx, pod))
			require.NoError(t, r.Delete(ctx, r.object))

			for i, want := range []*api.ComponentSpec{&first, &second} {
				refreshTeardownRun(t, r)
				require.Contains(t, r.object.GetFinalizers(), finalizer)
				require.NoError(t, r.component(ctx))
				pod := teardownPod(t, r)
				got, destroy, err := podCheckout(pod)
				require.NoError(t, err)
				require.True(t, destroy)
				require.Equal(t, *want, got.Spec)
				require.Equal(t, teardownRepository, got.Repository)
				refreshTeardownRun(t, r)
				pod.Status.Phase = core.PodSucceeded
				pod.Status.ContainerStatuses = []core.ContainerStatus{{Name: "runner", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{Message: `{"reason":"Destroyed"}`}}}}
				require.NoError(t, r.observePod(ctx, pod))
				refreshTeardownRun(t, r)
				if i == 0 {
					require.Equal(t, "Destroying", r.status.Conditions[0].Reason)
				} else {
					require.Equal(t, reasonDestroyed, r.status.Conditions[0].Reason)
				}
				require.NoError(t, r.Delete(ctx, pod))
			}

			refreshTeardownRun(t, r)
			require.NoError(t, r.component(ctx))
			require.True(t, apierrors.IsNotFound(r.Get(ctx, client.ObjectKeyFromObject(r.object), api.Object(api.Component))))
		})
	}
}

func TestUncertainTeardownRequiresSuccessfulMatchingDestroy(t *testing.T) {
	first := api.ComponentSpec{Kind: "terraform", Revision: strings.Repeat("a", 40), Stack: "prod", Component: "app"}
	s := status{AppliedSpec: &first, AppliedRepository: teardownRepository}
	lost := api.DeployAttempt{PodUID: "first-lost", Spec: first, Repository: "https://example.com/other.git"}
	s.PendingDeploy = &lost
	s.retainPendingDeploy()
	again := lost
	again.PodUID = "second-lost"
	again.Spec.ApprovePlan = "reviewed"
	s.PendingDeploy = &again
	s.retainPendingDeploy()
	require.Len(t, s.RetainedTeardowns, 2)
	s.recordDeployment(&lost, true, &runResult{}, "RunnerFailed")
	require.Len(t, s.RetainedTeardowns, 2)
	require.Equal(t, &first, s.AppliedSpec)
	s.recordDeployment(&again, true, &runResult{Reason: "Destroyed"}, "Destroyed")
	require.Len(t, s.RetainedTeardowns, 1)
	require.Equal(t, &first, s.AppliedSpec)
}

func TestLaterSuccessPreservesBothAmbiguousMigrationCheckouts(t *testing.T) {
	first := api.ComponentSpec{Kind: "terraform", Revision: strings.Repeat("a", 40)}
	s := status{AppliedSpec: &first, AppliedRepository: teardownRepository}
	lost := api.DeployAttempt{Repository: teardownRepository, Spec: api.ComponentSpec{Kind: "terraform", Revision: strings.Repeat("b", 40)}, PodUID: "lost"}
	s.PendingDeploy = &lost
	current := api.DeployAttempt{Repository: teardownRepository, Spec: api.ComponentSpec{Kind: "terraform", Revision: strings.Repeat("c", 40)}, PodUID: "finished"}
	s.recordDeployment(&current, false, &runResult{Reason: reasonApplied}, reasonApplied)
	require.Equal(t, current.Spec, *s.AppliedSpec)
	require.Len(t, s.RetainedTeardowns, 2)
	require.Equal(t, first, s.RetainedTeardowns[0].Spec)
	require.Equal(t, lost, s.RetainedTeardowns[1])
}

func TestLegacyDestroyStatusFinalizesWithoutRepeating(t *testing.T) {
	spec := api.ComponentSpec{Kind: "terraform", Revision: strings.Repeat("a", 40), Destroy: true}
	r := newTeardownRun(t, &spec)
	ctx := t.Context()
	r.status.AppliedSpec = &spec
	r.status.AppliedRepository = teardownRepository
	r.status.FinishedRevision = spec.Revision
	r.status.FinishedRepository = teardownRepository
	r.status.FinishedDestroy = true
	r.status.RunReason = reasonDestroyed
	require.NoError(t, r.status.report(ctx, r.Client, r.object, reasonDestroyed, spec.Revision))
	require.NoError(t, r.Delete(ctx, r.object))
	refreshTeardownRun(t, r)
	require.NoError(t, r.component(ctx))
	require.True(t, apierrors.IsNotFound(r.Get(ctx, client.ObjectKeyFromObject(r.object), api.Object(api.Component))))
	var pods core.PodList
	require.NoError(t, r.List(ctx, &pods))
	require.Empty(t, pods.Items)
}
