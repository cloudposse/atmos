package controller

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/operator/internal/api"
)

func reservedDeploy(t *testing.T) (*componentReconciliation, *core.Pod) {
	t.Helper()
	r := newTeardownRun(t, &api.ComponentSpec{Kind: "terraform", Revision: strings.Repeat("a", 40), ApprovePlan: "auto", Destroy: true})
	require.NoError(t, r.schedule(t.Context(), teardownRepository))
	refreshTeardownRun(t, r)
	require.NoError(t, r.observePod(t.Context(), teardownPod(t, r)))
	refreshTeardownRun(t, r)
	p := teardownPod(t, r)
	require.Equal(t, p.UID, r.status.PendingDeploy.PodUID)
	require.NotEmpty(t, p.Spec.SchedulingGates)
	return r, p
}

func TestGatedCancellationSurvivesFailedStatusAndLostDeleteResponse(t *testing.T) {
	ctx := t.Context()
	r, p := reservedDeploy(t)
	require.NoError(t, r.Delete(ctx, r.object))
	refreshTeardownRun(t, r)
	real := r.Client.(client.WithWatch)
	r.Client = interceptor.NewClient(real, interceptor.Funcs{
		SubResourceUpdate: func(context.Context, client.Client, string, client.Object, ...client.SubResourceUpdateOption) error {
			return context.DeadlineExceeded
		},
	})
	require.ErrorIs(t, r.component(ctx), context.DeadlineExceeded)
	r.Client = real
	refreshTeardownRun(t, r)
	got := teardownPod(t, r)
	require.NotEmpty(t, got.Spec.SchedulingGates)
	require.Equal(t, "true", got.Annotations[cancelledPodAnnotation])
	require.NotNil(t, r.status.PendingDeploy)
	// A release that was already in flight must conflict with the Pod fence.
	stale := p.DeepCopy()
	stale.Spec.SchedulingGates = nil
	require.True(t, apierrors.IsConflict(r.Patch(ctx, stale, client.MergeFromWithOptions(p, client.MergeFromWithOptimisticLock{}))))
	r.Client = interceptor.NewClient(real, interceptor.Funcs{
		Delete: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.DeleteOption) error {
			require.NoError(t, c.Delete(ctx, obj, opts...))
			return context.DeadlineExceeded
		},
	})
	require.ErrorIs(t, r.component(ctx), context.DeadlineExceeded)
	r.Client = real
	refreshTeardownRun(t, r)
	require.Equal(t, p.UID, r.status.CancelledDeployUID)
	require.Nil(t, r.status.PendingDeploy)
	require.NoError(t, r.component(ctx))
	require.True(t, apierrors.IsNotFound(r.Get(ctx, client.ObjectKeyFromObject(r.object), api.Object(api.Component))))
	var pods core.PodList
	require.NoError(t, r.List(ctx, &pods))
	require.Empty(t, pods.Items)
}

func TestWithdrawalAfterReconcileReadCancelsReservedPod(t *testing.T) {
	ctx := t.Context()
	r, p := reservedDeploy(t)
	// r still holds the snapshot from the first read in Reconcile. Commit
	// the new generation after that read and before it attempts the release.
	live := r.object.DeepCopy()
	live.Object[api.SpecField] = map[string]any{"approvePlan": ""}
	live.SetGeneration(live.GetGeneration() + 1)
	require.NoError(t, r.Update(ctx, live))
	require.NoError(t, r.observePod(ctx, p))
	refreshTeardownRun(t, r)
	require.Equal(t, p.UID, r.status.CancelledDeployUID)
	require.Nil(t, r.status.PendingDeploy)
	require.True(t, apierrors.IsNotFound(r.Get(ctx, client.ObjectKeyFromObject(p), &core.Pod{})))
}

func TestReservedDeployWaitsForStackResume(t *testing.T) {
	ctx := t.Context()
	r, p := reservedDeploy(t)
	stack := api.Object(api.Stack)
	stack.SetName("paused")
	stack.SetNamespace(r.object.GetNamespace())
	stack.Object[api.SpecField] = map[string]any{"stack": r.spec.Stack, "repositoryRef": map[string]any{"name": r.spec.RepositoryRef.Name}, "suspend": true}
	require.NoError(t, r.Create(ctx, stack))
	require.NoError(t, r.observePod(ctx, p))
	refreshTeardownRun(t, r)
	require.Equal(t, "StackSuspended", r.status.Conditions[0].Reason)
	require.Equal(t, p.UID, r.status.PendingDeploy.PodUID)
	require.NotEmpty(t, teardownPod(t, r).Spec.SchedulingGates)
	stack.Object[api.SpecField].(map[string]any)["suspend"] = false
	require.NoError(t, r.Update(ctx, stack))
	// A temporary failure reading the resumed Stack must keep the same reservation gated.
	real := r.Client.(client.WithWatch)
	r.Client = interceptor.NewClient(real, interceptor.Funcs{
		List: func(context.Context, client.WithWatch, client.ObjectList, ...client.ListOption) error {
			return context.DeadlineExceeded
		},
	})
	require.ErrorIs(t, r.observePod(ctx, p), context.DeadlineExceeded)
	r.Client = real
	refreshTeardownRun(t, r)
	require.Equal(t, p.UID, r.status.PendingDeploy.PodUID)
	require.NotEmpty(t, teardownPod(t, r).Spec.SchedulingGates)
	require.NoError(t, r.observePod(ctx, teardownPod(t, r)))
	require.Empty(t, teardownPod(t, r).Spec.SchedulingGates)
}

func TestPodCheckoutPreservesLiteralEnvironment(t *testing.T) {
	spec := api.ComponentSpec{Stack: "prod-$(HOSTNAME)", Component: "app-$$", Revision: strings.Repeat("a", 40)}
	r := newTeardownRun(t, &spec)
	r.object.SetAnnotations(map[string]string{api.SyncRevision: "$$(SYNC)"})
	repository := "https://git.example/$(COMPONENT)/repo-$$.git"
	p, err := r.runnerPod(repository, false)
	require.NoError(t, err)
	values := map[string]string{}
	for _, v := range p.Spec.Containers[0].Env {
		values[v.Name] = v.Value
	}
	require.Contains(t, values["COMPONENT"], "prod-$$(HOSTNAME)")
	require.Contains(t, values["COMPONENT"], "app-$$$$")
	require.Equal(t, "https://git.example/$$(COMPONENT)/repo-$$$$.git", values["REPOSITORY"])
	require.Equal(t, "$$$$(SYNC)", values["SYNC_REVISION"])
	check := func() {
		t.Helper()
		actual, _, err := podCheckout(p)
		require.NoError(t, err)
		require.Equal(t, spec, actual.Spec)
		require.Equal(t, repository, actual.Repository)
	}
	check()
	// Retained Pods from an earlier controller have no generation environment
	// variable. Read their original checkout without changing literal dollars.
	raw, err := json.Marshal(spec)
	require.NoError(t, err)
	p.Spec.Containers[0].Env = []core.EnvVar{{Name: "COMPONENT", Value: string(raw)}, {Name: "REPOSITORY", Value: repository}}
	check()
}

func TestRetainedPreviewFollowsRepositoryAndSync(t *testing.T) {
	ctx := t.Context()
	first, second := strings.Repeat("a", 40), strings.Repeat("b", 40)
	r := newTeardownRun(t, &api.ComponentSpec{Kind: "terraform", RepositoryRef: api.Reference{Name: "repo"}, PlanOnly: true, Destroy: true})
	repo := api.Object(api.Repository)
	repo.SetName("repo")
	repo.SetNamespace(r.object.GetNamespace())
	repo.Object[api.SpecField] = map[string]any{"url": teardownRepository}
	repo.Object["status"] = map[string]any{"resolvedRevision": first, "lastPollTime": time.Now().UTC().Format(time.RFC3339)}
	require.NoError(t, r.Create(ctx, repo))
	r.kind = api.Component
	reconcileComponent := func() {
		t.Helper()
		_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(r.object)})
		require.NoError(t, err)
	}
	reconcileComponent()
	preview := teardownPod(t, r)
	preview.Status.Phase = core.PodSucceeded
	preview.Status.ContainerStatuses = []core.ContainerStatus{{Name: "runner", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{Message: `{"reason":"PendingApproval","plan":"first"}`}}}}
	require.NoError(t, r.Status().Update(ctx, preview))
	reconcileComponent()
	reconcileComponent()
	require.Equal(t, preview.Name, teardownPod(t, r).Name)
	require.NoError(t, r.Get(ctx, client.ObjectKeyFromObject(repo), repo))
	repo.Object["status"].(map[string]any)["resolvedRevision"] = second
	require.NoError(t, r.Update(ctx, repo))
	reconcileComponent()
	require.True(t, apierrors.IsNotFound(r.Get(ctx, client.ObjectKeyFromObject(preview), &core.Pod{})))
	reconcileComponent()
	next := teardownPod(t, r)
	checkout, _, err := podCheckout(next)
	require.NoError(t, err)
	require.Equal(t, second, checkout.Spec.Revision)
	// A new sync also replaces a completed preview, even if the checkout
	// is pinned to the same commit and the generation stays unchanged.
	next.Status = preview.Status
	require.NoError(t, r.Status().Update(ctx, next))
	reconcileComponent()
	refreshTeardownRun(t, r)
	r.object.SetAnnotations(map[string]string{api.SyncRevision: second})
	require.NoError(t, r.Update(ctx, r.object))
	reconcileComponent()
	require.True(t, apierrors.IsNotFound(r.Get(ctx, client.ObjectKeyFromObject(next), &core.Pod{})))
	reconcileComponent()
	replacement := teardownPod(t, r)
	require.NotEqual(t, next.Name, replacement.Name)
	require.Equal(t, second, replacement.Annotations[api.SyncRevision])
}

func observeDestroyResult(t *testing.T, r *componentReconciliation, p *core.Pod, failed bool) {
	t.Helper()
	term := &core.ContainerStateTerminated{Message: `{"reason":"Destroyed"}`}
	p.Status.Phase = core.PodSucceeded
	if failed {
		p.Status.Phase = core.PodFailed
		term.ExitCode = 1
		term.Message = ""
	}
	p.Status.ContainerStatuses = []core.ContainerStatus{{Name: "runner", State: core.ContainerState{Terminated: term}}}
	require.NoError(t, r.Status().Update(t.Context(), p))
	refreshTeardownRun(t, r)
	require.NoError(t, r.observePod(t.Context(), p))
	refreshTeardownRun(t, r)
}

func TestFailedSecondDestroyRetriesWithoutComponentChange(t *testing.T) {
	ctx := t.Context()
	first := api.ComponentSpec{Kind: "terraform", Revision: strings.Repeat("a", 40), Stack: "prod", Component: "first", Destroy: true}
	second := first
	second.Component = "second"
	r := newTeardownRun(t, &second)
	r.status.AppliedSpec = &first
	r.status.AppliedRepository = teardownRepository
	r.status.retainTeardown(&api.DeployAttempt{Repository: teardownRepository, Spec: second})
	require.NoError(t, r.status.report(ctx, r.Client, r.object, reasonApplied, first.Revision))
	require.NoError(t, r.Delete(ctx, r.object))
	refreshTeardownRun(t, r)
	generation := r.object.GetGeneration()
	r.kind = api.Component
	reconcileDeletion := func() {
		t.Helper()
		_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(r.object)})
		require.NoError(t, err)
	}
	reconcileDeletion()
	firstPod := teardownPod(t, r)
	observeDestroyResult(t, r, firstPod, false)
	reconcileDeletion() // remove completed first Pod
	reconcileDeletion() // schedule second checkout
	failed := teardownPod(t, r)
	observeDestroyResult(t, r, failed, true)
	reconcileDeletion()
	require.Equal(t, failed.UID, teardownPod(t, r).UID)
	require.Contains(t, r.object.GetFinalizers(), finalizer)
	require.Len(t, r.status.RetainedTeardowns, 1)
	// Restore the persisted state a restarted controller would see once the
	// delay has elapsed. No change to Component generation or sync revision.
	finished := metav1.NewTime(time.Now().Add(-failedRunRetryDelay))
	r.status.FinishedAt = &finished
	require.NoError(t, r.status.report(ctx, r.Client, r.object, "RunnerFailed", second.Revision))
	refreshTeardownRun(t, r)
	reconcileDeletion() // remove failed Pod
	reconcileDeletion() // schedule retry
	retry := teardownPod(t, r)
	require.NotEqual(t, failed.UID, retry.UID)
	got, destroy, err := podCheckout(retry)
	require.NoError(t, err)
	require.True(t, destroy)
	require.Equal(t, second, got.Spec)
	require.Equal(t, generation, r.object.GetGeneration())
	require.Empty(t, r.object.GetAnnotations()[api.SyncRevision])
	observeDestroyResult(t, r, retry, false)
	require.Empty(t, r.status.RetainedTeardowns)
	reconcileDeletion() // remove completed retry Pod
	reconcileDeletion() // release finalizer
	require.True(t, apierrors.IsNotFound(r.Get(ctx, client.ObjectKeyFromObject(r.object), api.Object(api.Component))))
}

func TestSkippedPodRecordsNoDeployment(t *testing.T) {
	ctx := t.Context()
	r, p := reservedDeploy(t)
	require.NoError(t, r.observePod(ctx, p))
	p = teardownPod(t, r)
	require.Empty(t, p.Spec.SchedulingGates)
	p.Status.Phase = core.PodSucceeded
	p.Status.ContainerStatuses = []core.ContainerStatus{{Name: "runner", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{Message: `{"reason":"Skipped"}`}}}}
	require.NoError(t, r.observePod(ctx, p))
	refreshTeardownRun(t, r)
	require.Equal(t, api.ReasonSkipped, r.status.RunReason)
	require.Equal(t, metav1.ConditionFalse, r.status.Conditions[0].Status)
	require.Nil(t, r.status.PendingDeploy)
	require.Nil(t, r.status.AppliedSpec)
	require.Empty(t, r.status.LastAppliedRevision)
	require.Empty(t, r.status.RetainedTeardowns)
}

func TestFailedRunnerReservationAndRetry(t *testing.T) {
	for _, tc := range []struct {
		name    string
		message string
		retry   bool
		retain  bool
	}{
		{"dependency wait", `{"reason":"DependencyWaitFailed"}`, true, false},
		{"checkout", `{"reason":"CheckoutFailed"}`, true, false},
		{"checkout after deploy started", `{"reason":"CheckoutFailed","deployStarted":true}`, false, true},
		{"lost diagnostic", "", false, true},
		{"incomplete diagnostic", `{"reason":"CheckoutFailed","deployStarted":"invalid"}`, false, true},
		{"deployment started", `{"deployStarted":true}`, false, true},
		{"conflicting diagnostic", `{"reason":"DependencyWaitFailed","deployStarted":true}`, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, p := reservedDeploy(t)
			require.NoError(t, r.observePod(t.Context(), p))
			p = teardownPod(t, r)
			previous := r.spec
			previous.Revision = strings.Repeat("b", 40)
			r.status.AppliedSpec = &previous
			r.status.AppliedRepository = teardownRepository
			p.Status.Phase = core.PodFailed
			p.Status.ContainerStatuses = []core.ContainerStatus{{Name: "runner", State: core.ContainerState{
				Terminated: &core.ContainerStateTerminated{ExitCode: 1, Message: tc.message},
			}}}
			require.NoError(t, r.observePod(t.Context(), p))
			refreshTeardownRun(t, r)
			require.Nil(t, r.status.PendingDeploy)
			require.Equal(t, &previous, r.status.AppliedSpec)
			require.Equal(t, tc.retain, len(r.status.RetainedTeardowns) != 0)
			require.Equal(t, "RunnerFailed", r.status.RunReason)
			require.True(t, r.reuseFinishedRun(teardownRepository, false))

			finished := metav1.NewTime(time.Now().Add(-failedRunRetryDelay))
			r.status.FinishedAt = &finished
			require.Equal(t, !tc.retry, r.reuseFinishedRun(teardownRepository, false))
		})
	}
}

func TestBranchTrackedPodReportsItsCheckoutWhileRunning(t *testing.T) {
	ctx := t.Context()
	revision := strings.Repeat("a", 40)
	r := newTeardownRun(t, &api.ComponentSpec{Kind: "terraform"})
	r.spec.Revision = revision
	require.NoError(t, r.schedule(ctx, teardownRepository))
	refreshTeardownRun(t, r)
	p := teardownPod(t, r)
	for _, desired := range []string{"", strings.Repeat("b", 40)} {
		r.spec.Revision = desired
		require.NoError(t, r.observePod(ctx, p))
		refreshTeardownRun(t, r)
		require.Equal(t, revision, r.status.ObservedRevision)
		require.Equal(t, "Running", r.status.Conditions[0].Reason)
		require.Equal(t, metav1.ConditionFalse, r.status.Conditions[0].Status)
	}
}

func TestSchedulingFailureReportsResolvedRepositoryRevision(t *testing.T) {
	ctx := t.Context()
	revision := strings.Repeat("a", 40)
	r := newTeardownRun(t, &api.ComponentSpec{Kind: "terraform", RepositoryRef: api.Reference{Name: "repo"}, Stack: "dev", Component: "producer", Destroy: true})
	repo := api.Object(api.Repository)
	repo.SetName("repo")
	repo.SetNamespace(r.object.GetNamespace())
	repo.Object[api.SpecField] = map[string]any{"url": teardownRepository}
	repo.Object["status"] = map[string]any{"resolvedRevision": revision, "lastPollTime": time.Now().UTC().Format(time.RFC3339)}
	require.NoError(t, r.Create(ctx, repo))
	r.kind = api.Component
	r.Client = interceptor.NewClient(r.Client.(client.WithWatch), interceptor.Funcs{
		Create: func(_ context.Context, _ client.WithWatch, o client.Object, _ ...client.CreateOption) error {
			require.IsType(t, &core.Pod{}, o)
			return context.DeadlineExceeded
		},
	})
	_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(r.object)})
	require.ErrorIs(t, err, context.DeadlineExceeded)
	refreshTeardownRun(t, r)
	require.Equal(t, "ReconcileFailed", r.status.Conditions[0].Reason)
	require.Equal(t, revision, r.status.ObservedRevision)
	consumer := r.spec
	consumer.Revision = revision
	_, err = dependencyReady([]unstructured.Unstructured{*r.object}, &consumer, "", dependencyRef{Kind: "terraform", Stack: "dev", Component: "producer"})
	require.ErrorIs(t, err, errUtils.ErrOperatorFailedDependency)
}

func TestReservedDeployChecksTrackedRevisionAtRelease(t *testing.T) {
	for _, tc := range []struct {
		name, revision string
		poll           time.Time
	}{
		{"fresh", strings.Repeat("a", 40), time.Now()},
		{"advanced", strings.Repeat("b", 40), time.Now()},
		{"stale", strings.Repeat("a", 40), time.Now().Add(-time.Hour)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newTeardownRun(t, &api.ComponentSpec{Kind: "terraform", RepositoryRef: api.Reference{Name: "repo"}, ApprovePlan: "auto", Destroy: true})
			repo := api.Object(api.Repository)
			repo.SetName("repo")
			repo.SetNamespace(r.object.GetNamespace())
			repo.Object[api.SpecField] = map[string]any{"url": teardownRepository}
			repo.Object["status"] = map[string]any{"resolvedRevision": tc.revision, "lastPollTime": tc.poll.UTC().Format(time.RFC3339)}
			ctx := t.Context()
			require.NoError(t, r.Create(ctx, repo))
			// The pending Pod pins the revision seen when it was scheduled.
			r.spec.Revision = strings.Repeat("a", 40)
			require.NoError(t, r.schedule(ctx, teardownRepository))
			refreshTeardownRun(t, r)
			require.NoError(t, r.observePod(ctx, teardownPod(t, r)))
			refreshTeardownRun(t, r)
			pod := teardownPod(t, r)
			require.NotEmpty(t, pod.Spec.SchedulingGates)
			require.NoError(t, r.observePod(ctx, pod))
			switch tc.name {
			case "fresh":
				require.Empty(t, teardownPod(t, r).Spec.SchedulingGates)
			case "advanced":
				require.True(t, apierrors.IsNotFound(r.Get(ctx, client.ObjectKeyFromObject(pod), &core.Pod{})))
			case "stale":
				require.NotEmpty(t, teardownPod(t, r).Spec.SchedulingGates)
				refreshTeardownRun(t, r)
				require.Equal(t, "SourceStale", r.status.Conditions[0].Reason)
			}
		})
	}
}
