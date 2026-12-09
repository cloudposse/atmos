package operator

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"regexp"
	"slices"
	"strconv"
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
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	metrics "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/cloudposse/atmos/pkg/perf"
)

var commitSHA = regexp.MustCompile("^[0-9a-f]{40}$")

const (
	pollJitterFraction  = 0.2
	generationBits      = 64
	pollInterval        = 10 * time.Second
	maxPollFailures     = 5
	runNameDigestLength = 32
	decimalBase         = 10
	runnerDeadline      = 30 * time.Minute
)

type reconciler struct {
	client.Client
	kind, image string
}

func Serve(ctx context.Context, config *rest.Config, namespace, image string) error {
	defer perf.Track(nil, "operator.Serve")()
	if namespace == "" || image == "" {
		return errOperatorConfig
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
	for _, kind := range []string{Component, Repository, Stack} {
		b := ctrl.NewControllerManagedBy(manager).Named(strings.ToLower(kind)).For(object(kind))
		if kind == Component {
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
	o := object(r.kind)
	if err := r.Get(ctx, req.NamespacedName, o); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	s, err := field[status](o, "status")
	if err != nil {
		return ctrl.Result{}, err
	}
	delay := pollInterval
	switch r.kind {
	case Repository:
		delay, err = r.repository(ctx, o, &s)
	case Stack:
		err = r.stack(ctx, o, &s)
	case Component:
		spec, e := field[componentSpec](o, specField)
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
	PlanfileStore      string     `json:"planfileStore,omitempty"`
	SecretRef          *reference `json:"secretRef,omitempty"`
	URL                string     `json:"url"`
	Interval           string     `json:"interval,omitempty"`
	StalenessThreshold string     `json:"stalenessThreshold,omitempty"`
	Ref                sourceRef  `json:"ref,omitempty"`
}

func (r *reconciler) repository(ctx context.Context, o *unstructured.Unstructured, s *status) (time.Duration, error) {
	spec, err := field[repoSpec](o, specField)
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
	stack, err := field[componentSpec](o, specField)
	if err != nil {
		return err
	}
	list := objects(Component)
	if err := r.List(ctx, list, client.InNamespace(o.GetNamespace())); err != nil {
		return err
	}
	s.Components, s.Ready = 0, 0
	for i := range list.Items {
		child := &list.Items[i]
		spec, err := field[componentSpec](child, specField)
		if err != nil {
			return err
		}
		if spec.PlanOnly || spec.Stack != stack.Stack || spec.RepositoryRef != stack.RepositoryRef {
			continue
		}
		s.Components++
		cs, err := field[status](child, "status")
		if err != nil {
			return err
		}
		if componentReady(child, &cs, o.GetAnnotations()[syncRevision]) {
			s.Ready++
		}
	}
	s.Pending = s.Components - s.Ready
	return s.report(ctx, r.Client, o, s.stackReason(stack.Suspend), "")
}

func (r *reconciler) stackSuspended(ctx context.Context, namespace string, spec *componentSpec) (bool, error) {
	stacks := objects(Stack)
	if err := r.List(ctx, stacks, client.InNamespace(namespace)); err != nil {
		return false, err
	}
	for i := range stacks.Items {
		st, err := field[componentSpec](&stacks.Items[i], specField)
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
	spec      componentSpec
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
	if s.AppliedSpec == nil || (s.FinishedDestroy && s.RunReason == "Destroyed") {
		return r.setFinalizer(ctx, r.object, false)
	}
	r.spec = *s.AppliedSpec
	return r.schedule(ctx, s.AppliedRepository)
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
	repo := object(Repository)
	err = r.Get(ctx, client.ObjectKey{Namespace: o.GetNamespace(), Name: spec.RepositoryRef.Name}, repo)
	if apierrors.IsNotFound(err) {
		return s.report(ctx, r.Client, o, "RepositoryMissing", desired)
	}
	if err != nil {
		return err
	}
	rs, err := field[repoSpec](repo, specField)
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
	if !r.driftDue(deleting) && r.sameRun(deleting) && r.sameSource(url) {
		return s.report(ctx, r.Client, o, s.RunReason, spec.Revision)
	}
	// Keep the failed Pod available for logs until a new run is due.
	if r.failedPod != nil {
		return client.IgnoreNotFound(r.Delete(ctx, r.failedPod))
	}
	encoded, err := json.Marshal(spec)
	if err != nil {
		return err
	}
	runID := fmt.Sprintf("%s/%d/%s/%s/%t/%s", o.GetUID(), o.GetGeneration(), o.GetAnnotations()[syncRevision], spec.Revision, deleting, s.FinishedRun)
	owner := metav1.NewControllerRef(o, group.WithKind(Component))
	owner.BlockOwnerDeletion = ptr.To(false)
	pod := &core.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:            "atmos-" + sha256Hex([]byte(runID))[:runNameDigestLength],
			Namespace:       o.GetNamespace(),
			OwnerReferences: []metav1.OwnerReference{*owner},
			Labels:          map[string]string{ownerLabel: string(o.GetUID())},
			Annotations: map[string]string{
				"atmos.tools/generation": strconv.FormatInt(o.GetGeneration(), decimalBase),
				syncRevision:             o.GetAnnotations()[syncRevision],
			},
		},
		Spec: core.PodSpec{
			RestartPolicy:         core.RestartPolicyNever,
			ActiveDeadlineSeconds: ptr.To(int64(runnerDeadline / time.Second)),
			ServiceAccountName:    spec.ServiceAccountName,
			Containers: []core.Container{{
				Name: "runner", Image: r.image, Command: []string{"atmos", "operator", "run"},
				Env: []core.EnvVar{
					{Name: "COMPONENT", Value: string(encoded)},
					{Name: "REPOSITORY", Value: url},
					{Name: "DESTROY", Value: strconv.FormatBool(deleting)},
					{Name: "SYNC_REVISION", Value: o.GetAnnotations()[syncRevision]},
				},
			}},
		},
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

func (r *componentReconciliation) observePod(ctx context.Context, p *core.Pod) error {
	o, spec, s := r.object, &r.spec, &r.status
	deleting := o.GetDeletionTimestamp() != nil
	if p.Status.Phase != core.PodSucceeded && p.Status.Phase != core.PodFailed {
		return s.report(ctx, r.Client, o, "Running", sourceSHA(spec, o))
	}
	if s.FinishedRun == p.Name {
		if spec.PlanOnly && !deleting && s.FinishedGeneration == o.GetGeneration() {
			return nil
		}
		return client.IgnoreNotFound(r.Delete(ctx, p))
	}
	result, reason := podResult(p)
	if err := s.recordFinishedPod(p, &result, reason); err != nil {
		return err
	}
	if s.FinishedGeneration != o.GetGeneration() || s.FinishedSync != o.GetAnnotations()[syncRevision] {
		reason = "Reconciling"
	}
	return s.report(ctx, r.Client, o, reason, s.FinishedRevision)
}

func componentReady(child *unstructured.Unstructured, cs *status, sync string) bool {
	ready := meta.FindStatusCondition(cs.Conditions, "Ready")
	return ready != nil && ready.Reason == reasonApplied && ready.Status == metav1.ConditionTrue &&
		ready.ObservedGeneration == child.GetGeneration() && child.GetDeletionTimestamp() == nil &&
		cs.ObservedSync == child.GetAnnotations()[syncRevision] && cs.ObservedSync == sync
}

func podResult(p *core.Pod) (runResult, string) {
	var result runResult
	for i := range p.Status.ContainerStatuses {
		cs := &p.Status.ContainerStatuses[i]
		term := cs.State.Terminated
		if cs.Name != "runner" || term == nil {
			continue
		}
		if json.Unmarshal([]byte(term.Message), &result) == nil && term.ExitCode == 0 {
			switch result.Reason {
			case reasonApplied, "Destroyed", "PlanMismatch", "PendingApproval":
				return result, result.Reason
			}
		}
	}
	return result, "RunnerFailed"
}

func (s *status) recordFinishedPod(p *core.Pod, result *runResult, reason string) error {
	var executed componentSpec
	for _, v := range p.Spec.Containers[0].Env {
		switch v.Name {
		case "COMPONENT":
			if err := json.Unmarshal([]byte(v.Value), &executed); err != nil {
				return err
			}
		case "REPOSITORY":
			s.FinishedRepository = v.Value
		case "DESTROY":
			s.FinishedDestroy = v.Value == "true"
		}
	}
	generation, err := strconv.ParseInt(p.Annotations["atmos.tools/generation"], decimalBase, generationBits)
	if err != nil {
		return err
	}
	now := metav1.Now()
	s.FinishedAt = &now
	s.FinishedRun = p.Name
	s.FinishedGeneration = generation
	s.FinishedRevision = executed.Revision
	s.FinishedPlanfileStore = executed.PlanfileStore
	s.FinishedRepositorySecret = executed.RepositorySecret
	s.FinishedSync = p.Annotations[syncRevision]
	s.recordPlan(&executed, result, reason)
	return nil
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

func (r *componentReconciliation) activePod(ctx context.Context) (*core.Pod, error) {
	o, s := r.object, &r.status
	var pods core.PodList
	if err := r.List(ctx, &pods, client.InNamespace(o.GetNamespace()), client.MatchingLabels{ownerLabel: string(o.GetUID())}); err != nil {
		return nil, err
	}

	for i := range pods.Items {
		p := &pods.Items[i]
		if !metav1.IsControlledBy(p, o) {
			continue
		}
		if s.FinishedRun == p.Name && s.RunReason == "RunnerFailed" {
			r.failedPod = p
			continue
		}
		return p, nil
	}
	return nil, nil
}

func repositoryRevision(desired string, repo *unstructured.Unstructured, rs *repoSpec) (string, error) {
	if desired == "" {
		source, e := field[status](repo, "status")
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

func (r *componentReconciliation) sameRun(deleting bool) bool {
	o, s := r.object, &r.status
	return s.FinishedRun != "" && s.FinishedGeneration == o.GetGeneration() && s.FinishedSync == o.GetAnnotations()[syncRevision] && s.FinishedDestroy == deleting
}

func (r *componentReconciliation) sameSource(url string) bool {
	spec, s := &r.spec, &r.status
	return s.FinishedRevision == spec.Revision && s.FinishedRepository == url &&
		s.FinishedPlanfileStore == spec.PlanfileStore && s.FinishedRepositorySecret == spec.RepositorySecret
}

func (s *status) recordPlan(executed *componentSpec, result *runResult, reason string) {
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
	if reason == reasonApplied || result.DeployStarted {
		s.AppliedSpec = executed
		s.AppliedRepository = s.FinishedRepository
	}
}
