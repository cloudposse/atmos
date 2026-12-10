package controller

import (
	"context"
	"log/slog"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/go-logr/logr"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	metrics "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/operator/internal/api"
	"github.com/cloudposse/atmos/pkg/perf"
)

var commitSHA = regexp.MustCompile("^[0-9a-f]{40}$")

const (
	destroyRetryDelay      = 30 * time.Second
	cancelledPodAnnotation = "atmos.tools/deploy-cancelled"
	cancelledPodValue      = "true"
	deployIdentityGate     = "atmos.tools/teardown-identity"
	pollJitterFraction     = 0.2
	generationBits         = 64
	pollInterval           = 10 * time.Second
	maxPollFailures        = 5
	runNameDigestLength    = 32
	decimalBase            = 10
	runnerDeadline         = 30 * time.Minute
)

type reconciler struct {
	client.Client
	kind, image string
}

func Serve(ctx context.Context, config *rest.Config, namespace, image string) error {
	defer perf.Track(nil, "operator.Serve")()
	if namespace == "" || image == "" {
		return errUtils.ErrOperatorConfig
	}
	ctrl.SetLogger(logr.FromSlogHandler(slog.NewJSONHandler(os.Stderr, nil)))
	manager, err := ctrl.NewManager(config, ctrl.Options{
		Cache:                  cache.Options{DefaultNamespaces: map[string]cache.Config{namespace: {}}},
		Metrics:                metrics.Options{BindAddress: "0"},
		HealthProbeBindAddress: "0",
	})
	if err != nil {
		return err
	}
	// Live reads serialize Pod completion, status updates, and finalization across restarts.
	direct, err := client.New(config, client.Options{})
	if err != nil {
		return err
	}
	for _, kind := range []string{api.Component, api.Repository, api.Stack} {
		b := ctrl.NewControllerManagedBy(manager).Named(strings.ToLower(kind)).For(api.Object(kind))
		if kind == api.Component {
			b = b.Owns(&core.Pod{})
		}
		if err := b.Complete(&reconciler{direct, kind, image}); err != nil {
			return err
		}
	}
	return manager.Start(ctx)
}

func (r *reconciler) Reconcile(ctx context.Context, req reconcile.Request) (ctrl.Result, error) {
	defer perf.Track(nil, "operator.reconciler.Reconcile")()
	o := api.Object(r.kind)
	if err := r.Get(ctx, req.NamespacedName, o); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	s, err := api.Field[status](o, "status")
	if err != nil {
		return ctrl.Result{}, err
	}
	delay := pollInterval
	switch r.kind {
	case api.Repository:
		delay, err = r.repository(ctx, o, &s)
	case api.Stack:
		err = r.stack(ctx, o, &s)
	case api.Component:
		spec, e := api.Field[api.ComponentSpec](o, api.SpecField)
		if e != nil {
			return ctrl.Result{}, e
		}
		run := componentReconciliation{reconciler: r, object: o, spec: spec, status: s}
		err = run.component(ctx)
		if err != nil && !apierrors.IsConflict(err) {
			_ = s.report(ctx, r.Client, o, "ReconcileFailed", sourceSHA(&spec, o))
		}
	}
	return ctrl.Result{RequeueAfter: delay}, err
}

type sourceRef struct {
	Branch string `json:"branch,omitempty"`
	Tag    string `json:"tag,omitempty"`
	Semver string `json:"semver,omitempty"`
	Commit string `json:"commit,omitempty"`
}

type repoSpec struct {
	PlanfileStore      string         `json:"planfileStore,omitempty"`
	SecretRef          *api.Reference `json:"secretRef,omitempty"`
	URL                string         `json:"url"`
	Interval           string         `json:"interval,omitempty"`
	StalenessThreshold string         `json:"stalenessThreshold,omitempty"`
	Ref                sourceRef      `json:"ref,omitempty"`
}

func (r *reconciler) repository(ctx context.Context, o *unstructured.Unstructured, s *status) (time.Duration, error) {
	spec, err := api.Field[repoSpec](o, api.SpecField)
	if err != nil {
		return 0, err
	}
	if spec.Ref == (sourceRef{}) {
		meta.RemoveStatusCondition(&s.Conditions, "SourceStale")
		s.LastPollTime, s.NextPollTime = nil, nil
		s.Failures = 0
		s.ResolvedRevision = ""
		return 0, s.report(ctx, r.Client, o, "RevisionProvidedByComponent", "")
	}
	if s.ObservedGeneration == o.GetGeneration() && s.NextPollTime != nil && time.Until(s.NextPollTime.Time) > 0 {
		return time.Until(s.NextPollTime.Time), nil
	}
	fetchCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	revision, err := resolveSource(fetchCtx, r.Client, o.GetNamespace(), &spec)
	reason := "Resolved"
	if err != nil {
		reason = "SourceStale"
		s.Failures = min(maxPollFailures, s.Failures+1)
		s.ResolvedRevision = ""
	} else {
		s.Failures = 0
		s.ResolvedRevision = revision
		s.LastSyncedRevision = revision
	}
	delay := max(5*time.Second, interval(spec.Interval, time.Minute)) * time.Duration(1<<s.Failures)
	delay = wait.Jitter(delay, pollJitterFraction)
	now := metav1.Now()
	due := metav1.NewTime(now.Add(delay))
	cond := metav1.ConditionFalse
	if err != nil {
		cond = metav1.ConditionTrue
	}
	meta.SetStatusCondition(&s.Conditions, metav1.Condition{
		Type: "SourceStale", Status: cond, Reason: reason, Message: readyMessage(s, reason), ObservedGeneration: o.GetGeneration(),
	})
	s.LastPollTime = &now
	s.NextPollTime = &due
	return delay, s.report(ctx, r.Client, o, reason, s.ResolvedRevision)
}

func (r *reconciler) stack(ctx context.Context, o *unstructured.Unstructured, s *status) error {
	stack, err := api.Field[api.ComponentSpec](o, api.SpecField)
	if err != nil {
		return err
	}
	list := api.Objects(api.Component)
	if err := r.List(ctx, list, client.InNamespace(o.GetNamespace())); err != nil {
		return err
	}
	s.Components, s.Ready = 0, 0
	for i := range list.Items {
		child := &list.Items[i]
		spec, err := api.Field[api.ComponentSpec](child, api.SpecField)
		if err != nil {
			return err
		}
		if spec.PlanOnly || spec.Stack != stack.Stack || spec.RepositoryRef != stack.RepositoryRef {
			continue
		}
		s.Components++
		cs, err := api.Field[status](child, "status")
		if err != nil {
			return err
		}
		if componentReady(child, &cs, o.GetAnnotations()[api.SyncRevision]) {
			s.Ready++
		}
	}
	s.Pending = s.Components - s.Ready
	return s.report(ctx, r.Client, o, s.stackReason(stack.Suspend), "")
}

func (r *reconciler) stackSuspended(ctx context.Context, namespace string, spec *api.ComponentSpec) (bool, error) {
	stacks := api.Objects(api.Stack)
	if err := r.List(ctx, stacks, client.InNamespace(namespace)); err != nil {
		return false, err
	}
	for i := range stacks.Items {
		st, err := api.Field[api.ComponentSpec](&stacks.Items[i], api.SpecField)
		if err != nil {
			return false, err
		}
		if st.Suspend && st.RepositoryRef == spec.RepositoryRef && st.Stack == spec.Stack {
			return true, nil
		}
	}
	return false, nil
}

type componentReconciliation struct {
	*reconciler
	object    *unstructured.Unstructured
	spec      api.ComponentSpec
	status    status
	failedPod *core.Pod
}

func (r *componentReconciliation) component(ctx context.Context) error {
	o, spec := r.object, &r.spec
	deleting := o.GetDeletionTimestamp() != nil
	has := slices.Contains(o.GetFinalizers(), finalizer)
	if deleting && !has {
		return nil
	}
	if !deleting && has != spec.Destroy {
		return r.setFinalizer(ctx, o, spec.Destroy)
	}
	p, err := r.activePod(ctx)
	if err != nil {
		return err
	}
	if p != nil {
		return r.observePod(ctx, p)
	}
	if deleting {
		return r.reconcileDeletion(ctx)
	}
	return r.reconcileDesired(ctx)
}

func (r *componentReconciliation) reconcileDeletion(ctx context.Context) error {
	s := &r.status
	// Older controllers kept appliedSpec after completing their only teardown.
	if s.legacyTeardownComplete() {
		return r.setFinalizer(ctx, r.object, false)
	}
	s.retainPendingDeploy()
	spec, repository := s.nextTeardown()
	if spec == nil {
		return r.setFinalizer(ctx, r.object, false)
	}
	r.spec = *spec
	return r.schedule(ctx, repository)
}

func (r *componentReconciliation) reconcileDesired(ctx context.Context) error {
	o, spec, s := r.object, &r.spec, &r.status
	desired := sourceSHA(spec, o)
	if spec.Suspend {
		return s.report(ctx, r.Client, o, "Suspended", desired)
	}
	paused, err := r.stackSuspended(ctx, o.GetNamespace(), spec)
	if err != nil {
		return err
	}
	if paused {
		return s.report(ctx, r.Client, o, "StackSuspended", desired)
	}
	repo := api.Object(api.Repository)
	err = r.Get(ctx, client.ObjectKey{Namespace: o.GetNamespace(), Name: spec.RepositoryRef.Name}, repo)
	if apierrors.IsNotFound(err) {
		return s.report(ctx, r.Client, o, "RepositoryMissing", desired)
	}
	if err != nil {
		return err
	}
	rs, err := api.Field[repoSpec](repo, api.SpecField)
	if err != nil {
		return err
	}
	spec.PlanfileStore = rs.PlanfileStore
	spec.RepositorySecret = ""
	if rs.SecretRef != nil {
		spec.RepositorySecret = rs.SecretRef.Name
	}
	desired, err = repositoryRevision(desired, repo, &rs)
	if err != nil {
		return err
	}
	if !commitSHA.MatchString(desired) {
		return s.report(ctx, r.Client, o, "SourceStale", desired)
	}
	spec.Revision = desired
	return r.schedule(ctx, rs.URL)
}

func (r *componentReconciliation) schedule(ctx context.Context, url string) error {
	o, spec, s := r.object, &r.spec, &r.status
	deleting := o.GetDeletionTimestamp() != nil
	// A completed destroy retires one checkout. The next checkout may even
	// share its revision and repository but address another stack or component.
	if r.reuseFinishedRun(url, deleting) {
		return s.report(ctx, r.Client, o, s.RunReason, spec.Revision)
	}
	if blocked := r.runPolicyCondition(ctx, deleting); blocked != nil {
		return s.reportReady(ctx, r.Client, o, spec.Revision, blocked)
	}
	// Keep the failed Pod available for logs until a new run is due.
	if r.failedPod != nil {
		return client.IgnoreNotFound(r.Delete(ctx, r.failedPod))
	}
	pod, err := r.runnerPod(url, deleting)
	if err != nil {
		return err
	}
	if err := r.Create(ctx, pod); err != nil {
		return err
	}
	return s.report(ctx, r.Client, o, "Running", spec.Revision)
}

func (r *reconciler) setFinalizer(ctx context.Context, o *unstructured.Unstructured, add bool) error {
	base := o.DeepCopy()
	if add {
		o.SetFinalizers(append(o.GetFinalizers(), finalizer))
	} else {
		o.SetFinalizers(slices.DeleteFunc(o.GetFinalizers(), func(f string) bool { return f == finalizer }))
	}
	return r.Patch(ctx, o, client.MergeFromWithOptions(base, client.MergeFromWithOptimisticLock{}))
}

// sameTarget compares fields that can select different infrastructure during
// teardown. In particular the repository revision can change the state backend,
// and the runner service account can change the cloud account.
func sameTarget(a *api.DeployAttempt, spec *api.ComponentSpec, repo string) bool {
	return spec != nil && a.Repository == repo && a.Spec.Revision == spec.Revision &&
		a.Spec.Kind == spec.Kind && a.Spec.Stack == spec.Stack && a.Spec.Component == spec.Component &&
		a.Spec.ServiceAccountName == spec.ServiceAccountName && a.Spec.RepositorySecret == spec.RepositorySecret
}

func (s *status) retainPendingDeploy() {
	if s.PendingDeploy == nil {
		return
	}
	if s.CancelledDeployUID == "" || s.PendingDeploy.PodUID != s.CancelledDeployUID {
		s.rememberUncertain(s.PendingDeploy)
	}
	s.PendingDeploy = nil
}

// Preserve the known-good checkout as well: another successful run could
// replace appliedSpec before the ambiguous migration is torn down.
func (s *status) rememberUncertain(attempt *api.DeployAttempt) {
	if s.AppliedSpec != nil {
		s.retainTeardown(&api.DeployAttempt{Repository: s.AppliedRepository, Spec: *s.AppliedSpec})
	}
	s.retainTeardown(attempt)
}

func (s *status) retainTeardown(attempt *api.DeployAttempt) {
	for i := range s.RetainedTeardowns {
		if sameTarget(attempt, &s.RetainedTeardowns[i].Spec, s.RetainedTeardowns[i].Repository) {
			return
		}
	}
	s.RetainedTeardowns = append(s.RetainedTeardowns, *attempt)
}

func (s *status) forgetTeardown(checkout *api.DeployAttempt) {
	for i := range s.RetainedTeardowns {
		if sameTarget(checkout, &s.RetainedTeardowns[i].Spec, s.RetainedTeardowns[i].Repository) {
			s.RetainedTeardowns = slices.Delete(s.RetainedTeardowns, i, i+1)
			return
		}
	}
}

func (s *status) legacyTeardownComplete() bool {
	return s.PendingDeploy == nil && len(s.RetainedTeardowns) == 0 && s.AppliedSpec != nil &&
		s.FinishedDestroy && s.RunReason == reasonDestroyed && s.FinishedRevision == s.AppliedSpec.Revision &&
		s.FinishedRepository == s.AppliedRepository
}

func (s *status) nextTeardown() (*api.ComponentSpec, string) {
	if s.AppliedSpec != nil {
		return s.AppliedSpec, s.AppliedRepository
	}
	if len(s.RetainedTeardowns) > 0 {
		return &s.RetainedTeardowns[0].Spec, s.RetainedTeardowns[0].Repository
	}
	return nil, ""
}

func (s *status) recordDeployment(checkout *api.DeployAttempt, destroy bool, result *runResult, reason string) {
	if s.PendingDeploy != nil && s.PendingDeploy.PodUID == checkout.PodUID {
		// A matching terminal result supersedes the Pod reservation. A
		// failure without a result cannot rule out a partial deploy.
		if reason == "RunnerFailed" {
			s.rememberUncertain(checkout)
		}
		s.PendingDeploy = nil
	}
	s.retainPendingDeploy()
	switch {
	case destroy && reason == reasonDestroyed:
		s.forgetTeardown(checkout)
		if sameTarget(checkout, s.AppliedSpec, s.AppliedRepository) {
			s.AppliedSpec = nil
			s.AppliedRepository = ""
		}
	case reason == reasonApplied:
		s.AppliedSpec = &checkout.Spec
		s.AppliedRepository = checkout.Repository
	case result.DeployStarted:
		s.rememberUncertain(checkout)
	}
}

func componentReady(child *unstructured.Unstructured, cs *status, sync string) bool {
	ready := meta.FindStatusCondition(cs.Conditions, "Ready")
	return ready != nil && ready.Reason == reasonApplied && ready.Status == metav1.ConditionTrue &&
		ready.ObservedGeneration == child.GetGeneration() && child.GetDeletionTimestamp() == nil &&
		cs.ObservedSync == child.GetAnnotations()[api.SyncRevision] && cs.ObservedSync == sync
}

func (s *status) stackReason(suspended bool) string {
	if suspended {
		return "Suspended"
	}
	if s.Components > 0 && s.Ready == s.Components {
		return "ComponentsReady"
	}
	return "ComponentsPending"
}

func repositoryRevision(desired string, repo *unstructured.Unstructured, rs *repoSpec) (string, error) {
	if desired == "" {
		source, e := api.Field[status](repo, "status")
		if e != nil {
			return "", e
		}
		threshold := interval(rs.StalenessThreshold, 2*max(5*time.Second, interval(rs.Interval, time.Minute)))
		if source.ObservedGeneration == repo.GetGeneration() && source.LastPollTime != nil && time.Since(source.LastPollTime.Time) < threshold {
			desired = source.ResolvedRevision
		}
	}
	return desired, nil
}

func (r *componentReconciliation) driftDue(deleting bool) bool {
	spec, s := &r.spec, &r.status
	drift := interval(spec.DriftInterval, 0)
	return !deleting && !spec.PlanOnly && drift > 0 && s.FinishedAt != nil && time.Since(s.FinishedAt.Time) >= drift
}

func (r *componentReconciliation) reuseFinishedRun(url string, deleting bool) bool {
	s := &r.status
	if deleting && (s.RunReason == reasonDestroyed || s.destroyRetryDue()) {
		return false
	}
	return !r.driftDue(deleting) && r.sameRun(deleting) && r.sameSource(url)
}

// Keep the failed Pod accessible for diagnosis during the retry delay. The
// persisted finish time lets a restarted controller observe the same deadline.
func (s *status) destroyRetryDue() bool {
	return s.FinishedDestroy && s.RunReason == "RunnerFailed" &&
		(s.FinishedAt == nil || time.Since(s.FinishedAt.Time) >= destroyRetryDelay)
}

func (r *componentReconciliation) sameRun(deleting bool) bool {
	o, s := r.object, &r.status
	return s.FinishedRun != "" && s.FinishedGeneration == o.GetGeneration() && s.FinishedSync == o.GetAnnotations()[api.SyncRevision] && s.FinishedDestroy == deleting
}

func (r *componentReconciliation) sameSource(url string) bool {
	spec, s := &r.spec, &r.status
	return s.FinishedRevision == spec.Revision && s.FinishedRepository == url &&
		s.FinishedPlanfileStore == spec.PlanfileStore && s.FinishedRepositorySecret == spec.RepositorySecret
}

func (s *status) recordPlan(executed *api.ComponentSpec, result *runResult, reason string) {
	s.RunReason = reason
	if result.Plan != "" {
		s.LastPlannedRevision = executed.Revision
		s.Drift = s.LastAppliedRevision == executed.Revision && result.Changes != nil && result.Changes.Total > 0
	}
	if reason == reasonApplied {
		s.LastAppliedRevision = executed.Revision
		s.Drift = false
	}
	s.Changes = result.Changes
	s.Plan = result.Plan
}
