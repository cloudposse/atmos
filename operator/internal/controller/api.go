package controller

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"reflect"
	"time"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	kjson "k8s.io/apimachinery/pkg/util/json"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/cloudposse/atmos/operator/internal/api"
)

const (
	reasonRunnerFailed         = "RunnerFailed"
	reasonCheckoutFailed       = "CheckoutFailed"
	reasonDependencyWaitFailed = "DependencyWaitFailed"
	reasonApplied              = "Applied"
	reasonDestroyed            = "Destroyed"
	finalizer                  = "atmos.tools/destroy"
	ownerLabel                 = "atmos.tools/component-uid"
)

// status implements controller-side transitions on the shared wire representation.
type status api.Status

type runResult struct {
	Reason        string           `json:"reason"`
	Plan          string           `json:"plan,omitempty"`
	DeployStarted bool             `json:"deployStarted,omitempty"`
	Changes       *api.PlanSummary `json:"changes,omitempty"`
}

// Only a terminal result from before deploy can release the matching reservation.
func (r *runResult) failedBeforeDeploy() bool {
	return !r.DeployStarted && (r.Reason == reasonCheckoutFailed || r.Reason == reasonDependencyWaitFailed)
}

func (s *status) report(ctx context.Context, c client.Client, o *unstructured.Unstructured, reason, revision string) error {
	cond := metav1.ConditionFalse
	switch reason {
	case "RevisionProvidedByComponent", reasonApplied, "Resolved", "ComponentsReady", reasonDestroyed:
		cond = metav1.ConditionTrue
	}
	return s.reportReady(ctx, c, o, revision, &metav1.Condition{Status: cond, Reason: reason, Message: readyMessage(s, reason)})
}

func (s *status) reportReady(ctx context.Context, c client.Client, o *unstructured.Unstructured, revision string, ready *metav1.Condition) error {
	ready.Type, ready.ObservedGeneration = "Ready", o.GetGeneration()
	meta.SetStatusCondition(&s.Conditions, *ready)
	s.ObservedRevision, s.ObservedSync, s.ObservedGeneration = revision, o.GetAnnotations()[api.SyncRevision], o.GetGeneration()
	prev, err := api.Field[status](o, "status")
	if err != nil {
		return err
	}
	if reflect.DeepEqual(&prev, s) {
		return nil
	}
	// Convert through Kubernetes JSON to retain integer generation fields.
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	next := o.DeepCopy()
	var fields map[string]any
	if err := kjson.Unmarshal(raw, &fields); err != nil {
		return err
	}
	next.Object["status"] = fields
	if err := c.Status().Update(ctx, next); err != nil {
		return err
	}
	prior := meta.FindStatusCondition(prev.Conditions, "Ready")
	if prior == nil || prior.Reason != ready.Reason || prev.ObservedRevision != revision || prev.ObservedGeneration != s.ObservedGeneration {
		ctrl.Log.Info("Reconciled", "kind", o.GetKind(), "name", o.GetName(), "namespace", o.GetNamespace(), "reason", ready.Reason, "revision", revision)
	}
	return nil
}

func readyMessage(s *status, reason string) string {
	switch reason {
	case api.ReasonSkipped:
		return "Atmos skipped this component."
	case "PlanMismatch":
		return fmt.Sprintf("No matching approval for %s. Review a fresh plan for this revision.", s.Plan)
	case reasonRunnerFailed:
		if s.CheckoutFailed {
			return fmt.Sprintf("Runner Pod %s failed during checkout. The controller will retry.", s.FinishedRun)
		}
		if s.DependencyWaitFailed {
			return fmt.Sprintf("Runner Pod %s failed while waiting for dependencies. The controller will retry.", s.FinishedRun)
		}
		return fmt.Sprintf("Runner Pod %s failed. Inspect its logs before retrying.", s.FinishedRun)
	case "PendingApproval":
		return fmt.Sprintf("Waiting for approval of %s.", s.Plan)
	case "RepositoryMissing":
		return "Referenced AtmosRepository does not exist in this namespace."
	case "SourceStale":
		return "No current source revision is available."
	default:
		return reason
	}
}

func interval(value string, fallback time.Duration) time.Duration {
	d, err := time.ParseDuration(value)
	if err != nil || d <= 0 {
		return fallback
	}
	return d
}

func sourceSHA(spec *api.ComponentSpec, o *unstructured.Unstructured) string {
	if spec.Revision != "" {
		return spec.Revision
	}
	return o.GetAnnotations()[api.SyncRevision]
}

func sha256Hex(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }
