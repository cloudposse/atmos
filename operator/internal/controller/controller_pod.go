package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/operator/internal/api"
)

const (
	componentUIDEnv        = "ATMOS_COMPONENT_UID"
	componentGenerationEnv = "ATMOS_COMPONENT_GENERATION"
)

// Kubernetes expands references in EnvVar.Value and treats $$ as a literal $.
func literalEnvValue(value string) string {
	return strings.ReplaceAll(value, "$", "$$")
}

func (r *componentReconciliation) runnerPod(url string, deleting bool) (*core.Pod, error) {
	o, spec, s := r.object, &r.spec, &r.status
	encoded, err := json.Marshal(spec)
	if err != nil {
		return nil, err
	}
	runID := fmt.Sprintf("%s/%d/%s/%s/%t/%s", o.GetUID(), o.GetGeneration(), o.GetAnnotations()[api.SyncRevision], spec.Revision, deleting, s.FinishedRun)
	owner := metav1.NewControllerRef(o, api.GroupVersion.WithKind(api.Component))
	owner.BlockOwnerDeletion = ptr.To(false)
	pod := &core.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:            "atmos-" + sha256Hex([]byte(runID))[:runNameDigestLength],
			Namespace:       o.GetNamespace(),
			OwnerReferences: []metav1.OwnerReference{*owner},
			Labels:          map[string]string{ownerLabel: string(o.GetUID())},
			Annotations: map[string]string{
				"atmos.tools/generation": strconv.FormatInt(o.GetGeneration(), decimalBase),
				api.SyncRevision:         o.GetAnnotations()[api.SyncRevision],
			},
		},
		Spec: core.PodSpec{
			RestartPolicy:         core.RestartPolicyNever,
			ActiveDeadlineSeconds: ptr.To(int64(runnerDeadline / time.Second)),
			ServiceAccountName:    spec.ServiceAccountName,
			Containers: []core.Container{{
				Name: "runner", Image: r.image, Command: []string{"atmos-operator", "run"},
				Env: []core.EnvVar{
					{Name: componentUIDEnv, Value: string(o.GetUID())},
					{Name: componentGenerationEnv, Value: strconv.FormatInt(o.GetGeneration(), decimalBase)},
					{Name: "COMPONENT", Value: literalEnvValue(string(encoded))},
					{Name: "REPOSITORY", Value: literalEnvValue(url)},
					{Name: "DESTROY", Value: strconv.FormatBool(deleting)},
					{Name: "SYNC_REVISION", Value: literalEnvValue(o.GetAnnotations()[api.SyncRevision])},
				},
			}},
		},
	}
	if !deleting && !spec.PlanOnly && spec.ApprovePlan != "" {
		pod.Spec.SchedulingGates = []core.PodSchedulingGate{{Name: deployIdentityGate}}
	}
	return pod, nil
}

func (r *componentReconciliation) observePod(ctx context.Context, p *core.Pod) error {
	o, spec, s := r.object, &r.spec, &r.status
	deleting := o.GetDeletionTimestamp() != nil
	if slices.Contains(p.Spec.SchedulingGates, core.PodSchedulingGate{Name: deployIdentityGate}) {
		return r.prepareDeploy(ctx, p)
	}
	if p.Status.Phase != core.PodSucceeded && p.Status.Phase != core.PodFailed {
		checkout, _, err := podCheckout(p)
		if err != nil {
			return err
		}
		return s.report(ctx, r.Client, o, "Running", checkout.Spec.Revision)
	}
	if s.FinishedRun == p.Name {
		if spec.PlanOnly && !deleting && r.sameRun(false) {
			r.retainedPod = p
			return r.reconcileDesired(ctx)
		}
		return client.IgnoreNotFound(r.Delete(ctx, p))
	}
	result, reason := podResult(p)
	if err := s.recordFinishedPod(p, &result, reason); err != nil {
		return err
	}
	return s.report(ctx, r.Client, o, s.finishedReason(o, reason), s.FinishedRevision)
}

func (s *status) finishedReason(o *unstructured.Unstructured, reason string) string {
	if s.FinishedGeneration != o.GetGeneration() || s.FinishedSync != o.GetAnnotations()[api.SyncRevision] {
		return "Reconciling"
	}
	if reason == reasonDestroyed {
		if next, _ := s.nextTeardown(); next != nil {
			return "Destroying"
		}
	}
	return reason
}

// Kubernetes cannot schedule the Pod until its exact UID and checkout are durable.
// Persisting and releasing the gate in separate reconciles also makes status-write failures safe.
func (r *componentReconciliation) prepareDeploy(ctx context.Context, p *core.Pod) error {
	o, s := r.object, &r.status
	if r.cancelBeforeDeploy(p) {
		return r.cancelGatedPod(ctx, p)
	}
	if s.PendingDeploy != nil && s.PendingDeploy.PodUID == p.UID {
		return r.releaseGatedPod(ctx, p)
	}
	checkout, _, err := podCheckout(p)
	if err != nil {
		return err
	}
	if checkout.PodUID == "" || checkout.Repository == "" || !commitSHA.MatchString(checkout.Spec.Revision) {
		return errUtils.ErrOperatorRunnerCheckout
	}
	// The previous attempt disappeared without a terminal result. A later
	// plan mismatch proves nothing about what that earlier Pod deployed.
	s.retainPendingDeploy()
	s.PendingDeploy = checkout
	return s.report(ctx, r.Client, o, "Running", checkout.Spec.Revision)
}

// Refresh the Component through the controller's direct API reader at the
// release boundary. Status changes on other resources are not atomic with this patch.
func (r *componentReconciliation) releaseGatedPod(ctx context.Context, p *core.Pod) error {
	live := api.Object(api.Component)
	if err := r.Get(ctx, client.ObjectKeyFromObject(r.object), live); err != nil {
		return client.IgnoreNotFound(err)
	}
	if !metav1.IsControlledBy(p, live) {
		return nil
	}
	s, err := api.Field[status](live, "status")
	if err != nil {
		return err
	}
	spec, err := api.Field[api.ComponentSpec](live, api.SpecField)
	if err != nil {
		return err
	}
	r.object, r.status, r.spec = live, s, spec
	return r.releaseCurrentDeploy(ctx, p)
}

func (r *componentReconciliation) releaseCurrentDeploy(ctx context.Context, p *core.Pod) error {
	if r.cancelBeforeDeploy(p) {
		return r.cancelGatedPod(ctx, p)
	}
	if r.status.PendingDeploy == nil || r.status.PendingDeploy.PodUID != p.UID {
		return nil
	}
	reason, err := r.suspensionReason(ctx)
	if err != nil {
		return err
	}
	if reason != "" {
		return r.status.report(ctx, r.Client, r.object, reason, sourceSHA(&r.spec, r.object))
	}
	desired, err := api.CurrentRevision(ctx, r.Client, r.object, &r.spec)
	if err != nil {
		return err
	}
	if desired == "" {
		return r.status.report(ctx, r.Client, r.object, "SourceStale", "")
	}
	if desired != r.status.PendingDeploy.Spec.Revision {
		return r.cancelGatedPod(ctx, p)
	}
	base := p.DeepCopy()
	p.Spec.SchedulingGates = slices.DeleteFunc(p.Spec.SchedulingGates, func(gate core.PodSchedulingGate) bool { return gate.Name == deployIdentityGate })
	return r.Patch(ctx, p, client.MergeFromWithOptions(base, client.MergeFromWithOptimisticLock{}))
}

func (r *componentReconciliation) cancelBeforeDeploy(p *core.Pod) bool {
	o := r.object
	return (r.status.CancelledDeployUID != "" && r.status.CancelledDeployUID == p.UID) || p.Annotations[cancelledPodAnnotation] == cancelledPodValue ||
		o.GetDeletionTimestamp() != nil || p.DeletionTimestamp != nil ||
		p.Annotations["atmos.tools/generation"] != strconv.FormatInt(o.GetGeneration(), decimalBase) ||
		p.Annotations[api.SyncRevision] != o.GetAnnotations()[api.SyncRevision]
}

func (r *componentReconciliation) cancelGatedPod(ctx context.Context, p *core.Pod) error {
	// Fence this gated Pod at its observed resource version. An in-flight
	// release patch now conflicts, and later readers must honor the marker.
	if p.Annotations[cancelledPodAnnotation] != cancelledPodValue {
		base := p.DeepCopy()
		metav1.SetMetaDataAnnotation(&p.ObjectMeta, cancelledPodAnnotation, cancelledPodValue)
		if err := r.Patch(ctx, p, client.MergeFromWithOptions(base, client.MergeFromWithOptimisticLock{})); err != nil {
			return client.IgnoreNotFound(err)
		}
	}
	s := &r.status
	s.CancelledDeployUID = p.UID
	if s.PendingDeploy != nil && s.PendingDeploy.PodUID == p.UID {
		s.PendingDeploy = nil
	}
	// Commit proof that this UID was fenced before asking Kubernetes to
	// remove it. A failed status write leaves the gated, marked Pod for retry.
	if err := s.report(ctx, r.Client, r.object, "Reconciling", sourceSHA(&r.spec, r.object)); err != nil {
		return err
	}
	return client.IgnoreNotFound(r.Delete(ctx, p, client.Preconditions{UID: &p.UID, ResourceVersion: &p.ResourceVersion}))
}

func podResult(p *core.Pod) (runResult, string) {
	var result runResult
	for i := range p.Status.ContainerStatuses {
		cs := &p.Status.ContainerStatuses[i]
		term := cs.State.Terminated
		if cs.Name != "runner" || term == nil {
			continue
		}
		if err := json.Unmarshal([]byte(term.Message), &result); err != nil {
			return runResult{}, reasonRunnerFailed
		}
		if term.ExitCode == 0 {
			switch result.Reason {
			case reasonApplied, reasonDestroyed, api.ReasonSkipped, "PlanMismatch", "PendingApproval":
				return result, result.Reason
			}
		}
	}
	return result, reasonRunnerFailed
}

func (s *status) recordFinishedPod(p *core.Pod, result *runResult, reason string) error {
	checkout, destroy, err := podCheckout(p)
	if err != nil {
		return err
	}
	executed := checkout.Spec
	s.FinishedRepository = checkout.Repository
	s.FinishedDestroy = destroy
	retryable := !destroy && reason == reasonRunnerFailed && result.failedBeforeDeploy()
	s.DependencyWaitFailed = retryable && result.Reason == reasonDependencyWaitFailed
	s.CheckoutFailed = retryable && result.Reason == reasonCheckoutFailed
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
	s.FinishedSync = p.Annotations[api.SyncRevision]
	s.recordDeployment(checkout, destroy, result, reason)
	s.recordPlan(&executed, result, reason)
	return nil
}

func podCheckout(p *core.Pod) (*api.DeployAttempt, bool, error) {
	checkout := &api.DeployAttempt{PodUID: p.UID}
	destroy := false
	var env []core.EnvVar
	for i := range p.Spec.Containers {
		if p.Spec.Containers[i].Name == "runner" {
			env = p.Spec.Containers[i].Env
			break
		}
	}
	if env == nil {
		return nil, false, errUtils.ErrOperatorRunnerCheckout
	}
	// Pods predating the immutable Component identity stored unescaped values.
	literal := slices.ContainsFunc(env, func(v core.EnvVar) bool { return v.Name == componentGenerationEnv })
	for _, v := range env {
		if literal {
			v.Value = strings.ReplaceAll(v.Value, "$$", "$")
		}
		switch v.Name {
		case "COMPONENT":
			if err := json.Unmarshal([]byte(v.Value), &checkout.Spec); err != nil {
				return nil, false, err
			}
		case "REPOSITORY":
			checkout.Repository = v.Value
		case "DESTROY":
			destroy = v.Value == "true"
		}
	}
	return checkout, destroy, nil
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
		if s.FinishedRun == p.Name && (p.Status.Phase == core.PodSucceeded || p.Status.Phase == core.PodFailed) {
			r.retainedPod = p
			continue
		}
		return p, nil
	}
	return nil, nil
}
