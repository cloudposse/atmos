// Package operator implements the Atmos Kubernetes controller and its client.
package operator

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
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	kjson "k8s.io/apimachinery/pkg/util/json"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	specField       = "spec"
	reasonApplied   = "Applied"
	reasonDestroyed = "Destroyed"
	reasonSkipped   = "Skipped"
	Component       = "AtmosComponent"
	Repository      = "AtmosRepository"
	Stack           = "AtmosStack"
	syncRevision    = "atmos.tools/sync-revision"
	finalizer       = "atmos.tools/destroy"
	ownerLabel      = "atmos.tools/component-uid"
	OperatorName    = "atmos-operator"
)

var group = schema.GroupVersion{Group: "atmos.tools", Version: "v1alpha1"}

func object(kind string) *unstructured.Unstructured {
	o := &unstructured.Unstructured{}
	o.SetGroupVersionKind(group.WithKind(kind))
	return o
}

func objects(kind string) *unstructured.UnstructuredList {
	o := &unstructured.UnstructuredList{}
	o.SetGroupVersionKind(group.WithKind(kind + "List"))
	return o
}

type reference struct {
	Name string `json:"name"`
}

type componentSpec struct {
	PlanfileStore      string     `json:"planfileStore,omitempty"`    // Resolved from the repository for both preview and deploy.
	RepositorySecret   string     `json:"repositorySecret,omitempty"` // Resolved from the AtmosRepository by the controller.
	RepositoryRef      reference  `json:"repositoryRef"`
	Component          string     `json:"component"`
	Kind               string     `json:"kind"`
	Stack              string     `json:"stack"`
	Revision           string     `json:"revision,omitempty"`
	ApprovePlan        string     `json:"approvePlan,omitempty"`
	PlanOnly           bool       `json:"planOnly,omitempty"`
	Suspend            bool       `json:"suspend,omitempty"`
	ServiceAccountName string     `json:"serviceAccountName,omitempty"`
	DriftInterval      string     `json:"driftDetectionInterval,omitempty"`
	Destroy            bool       `json:"destroyResourcesOnDeletion,omitempty"`
	Outputs            *reference `json:"writeOutputsToSecret,omitempty"`
}

type runResult struct {
	Reason        string       `json:"reason"`
	Plan          string       `json:"plan,omitempty"`
	DeployStarted bool         `json:"deployStarted,omitempty"`
	Changes       *planSummary `json:"changes,omitempty"`
}

// deployAttempt identifies the checkout a particular runner Pod may have applied.
type deployAttempt struct {
	PodUID     types.UID     `json:"podUID,omitempty"`
	Spec       componentSpec `json:"spec"`
	Repository string        `json:"repository"`
}

type status struct {
	CancelledDeployUID types.UID       `json:"cancelledDeployUID,omitempty"`
	PendingDeploy      *deployAttempt  `json:"pendingDeploy,omitempty"`
	RetainedTeardowns  []deployAttempt `json:"retainedTeardowns,omitempty"`

	Conditions               []metav1.Condition `json:"conditions"`
	ObservedRevision         string             `json:"observedRevision"`
	ObservedSync             string             `json:"observedSyncRevision"`
	ObservedGeneration       int64              `json:"observedGeneration"`
	FinishedRun              string             `json:"finishedRun,omitempty"`
	FinishedRevision         string             `json:"finishedRevision,omitempty"`
	FinishedSync             string             `json:"finishedSyncRevision,omitempty"`
	FinishedPlanfileStore    string             `json:"finishedPlanfileStore,omitempty"`
	FinishedRepositorySecret string             `json:"finishedRepositorySecret,omitempty"`
	FinishedRepository       string             `json:"finishedRepository,omitempty"`
	FinishedGeneration       int64              `json:"finishedGeneration,omitempty"`
	FinishedDestroy          bool               `json:"finishedDestroy,omitempty"`
	FinishedAt               *metav1.Time       `json:"finishedAt,omitempty"`
	RunReason                string             `json:"runReason,omitempty"`
	AppliedSpec              *componentSpec     `json:"appliedSpec,omitempty"`
	AppliedRepository        string             `json:"appliedRepository,omitempty"`
	Plan                     string             `json:"plan,omitempty"`
	Changes                  *planSummary       `json:"changes,omitempty"`
	ResolvedRevision         string             `json:"resolvedRevision,omitempty"`
	LastSyncedRevision       string             `json:"lastSyncedRevision,omitempty"`
	LastPollTime             *metav1.Time       `json:"lastPollTime,omitempty"`
	NextPollTime             *metav1.Time       `json:"nextPollTime,omitempty"`
	Failures                 int                `json:"failures,omitempty"`
	Components               int                `json:"components,omitempty"`
	Pending                  int                `json:"pending,omitempty"`
	LastPlannedRevision      string             `json:"lastPlannedRevision,omitempty"`
	LastAppliedRevision      string             `json:"lastAppliedRevision,omitempty"`
	Drift                    bool               `json:"drift,omitempty"`
	Ready                    int                `json:"ready,omitempty"`
}

func field[T any](obj *unstructured.Unstructured, key string) (T, error) {
	var value T
	if obj.Object[key] == nil {
		return value, nil
	}
	raw, err := json.Marshal(obj.Object[key])
	if err == nil {
		err = json.Unmarshal(raw, &value)
	}
	return value, err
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
	s.ObservedRevision, s.ObservedSync, s.ObservedGeneration = revision, o.GetAnnotations()[syncRevision], o.GetGeneration()
	prev, err := field[status](o, "status")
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
	return c.Status().Update(ctx, next)
}

func readyMessage(s *status, reason string) string {
	switch reason {
	case reasonSkipped:
		return "Atmos skipped this component."
	case "PlanMismatch":
		return fmt.Sprintf("No matching approval for %s. Review a fresh plan for this revision.", s.Plan)
	case "RunnerFailed":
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

func sourceSHA(spec *componentSpec, o *unstructured.Unstructured) string {
	if spec.Revision != "" {
		return spec.Revision
	}
	return o.GetAnnotations()[syncRevision]
}

func sha256Hex(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }
