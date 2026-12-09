package operator

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"time"

	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	errUtils "github.com/cloudposse/atmos/errors"
)

func (r *componentReconciliation) runnerPod(url string, deleting bool) (*core.Pod, error) {
	o, spec, s := r.object, &r.spec, &r.status
	encoded, err := json.Marshal(spec)
	if err != nil {
		return nil, err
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
	return s.report(ctx, r.Client, o, s.finishedReason(o, reason), s.FinishedRevision)
}

func (s *status) finishedReason(o *unstructured.Unstructured, reason string) string {
	if s.FinishedGeneration != o.GetGeneration() || s.FinishedSync != o.GetAnnotations()[syncRevision] {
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
		base := p.DeepCopy()
		p.Spec.SchedulingGates = slices.DeleteFunc(p.Spec.SchedulingGates, func(gate core.PodSchedulingGate) bool { return gate.Name == deployIdentityGate })
		return r.Patch(ctx, p, client.MergeFromWithOptions(base, client.MergeFromWithOptimisticLock{}))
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

func (r *componentReconciliation) cancelBeforeDeploy(p *core.Pod) bool {
	o := r.object
	return o.GetDeletionTimestamp() != nil || p.DeletionTimestamp != nil ||
		p.Annotations["atmos.tools/generation"] != strconv.FormatInt(o.GetGeneration(), decimalBase) ||
		p.Annotations[syncRevision] != o.GetAnnotations()[syncRevision]
}

func (r *componentReconciliation) cancelGatedPod(ctx context.Context, p *core.Pod) error {
	// The gate is still present. Delete this resource version so a concurrently
	// released (or name-reused) Pod cannot be mistaken for an unstarted one.
	err := r.Delete(ctx, p, client.Preconditions{UID: &p.UID, ResourceVersion: &p.ResourceVersion})
	if err != nil {
		return client.IgnoreNotFound(err)
	}
	s := &r.status
	if s.PendingDeploy != nil && s.PendingDeploy.PodUID == p.UID {
		s.PendingDeploy = nil
		return s.report(ctx, r.Client, r.object, "Reconciling", sourceSHA(&r.spec, r.object))
	}
	return nil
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
			case reasonApplied, reasonDestroyed, "PlanMismatch", "PendingApproval":
				return result, result.Reason
			}
		}
	}
	return result, "RunnerFailed"
}

func (s *status) recordFinishedPod(p *core.Pod, result *runResult, reason string) error {
	checkout, destroy, err := podCheckout(p)
	if err != nil {
		return err
	}
	executed := checkout.Spec
	s.FinishedRepository = checkout.Repository
	s.FinishedDestroy = destroy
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
	s.recordDeployment(checkout, destroy, result, reason)
	s.recordPlan(&executed, result, reason)
	return nil
}

func podCheckout(p *core.Pod) (*deployAttempt, bool, error) {
	checkout := &deployAttempt{PodUID: p.UID}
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
	for _, v := range env {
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
		if s.FinishedRun == p.Name && s.RunReason == "RunnerFailed" {
			r.failedPod = p
			continue
		}
		return p, nil
	}
	return nil, nil
}
