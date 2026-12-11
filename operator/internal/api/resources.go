// Package api defines the Kubernetes resources and review receipts shared by the operator client and controller.
package api

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"time"

	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/cloudposse/atmos/pkg/perf"
)

const (
	receiptLabelLength           = 32
	ReasonPolicyDenied           = "PolicyDenied"
	ReasonPolicyEvaluationFailed = "PolicyEvaluationFailed"
	SpecField                    = "spec"
	ReasonSkipped                = "Skipped"
	Component                    = "AtmosComponent"
	Repository                   = "AtmosRepository"
	Stack                        = "AtmosStack"
	SyncRevision                 = "atmos.tools/sync-revision"
	OperatorName                 = "atmos-operator"
)

var GroupVersion = schema.GroupVersion{Group: "atmos.tools", Version: "v1alpha1"}

// Object creates an unstructured Atmos resource with the requested kind.
func Object(kind string) *unstructured.Unstructured {
	defer perf.Track(nil, "operator.api.Object")()
	o := &unstructured.Unstructured{}
	o.SetGroupVersionKind(GroupVersion.WithKind(kind))
	return o
}

// Objects creates an unstructured list of an Atmos resource kind.
func Objects(kind string) *unstructured.UnstructuredList {
	defer perf.Track(nil, "operator.api.Objects")()
	o := &unstructured.UnstructuredList{}
	o.SetGroupVersionKind(GroupVersion.WithKind(kind + "List"))
	return o
}

type Reference struct {
	Name string `json:"name"`
}

type ComponentSpec struct {
	PlanfileStore      string     `json:"planfileStore,omitempty"`    // Resolved from the repository for both preview and deploy.
	RepositorySecret   string     `json:"repositorySecret,omitempty"` // Resolved from the AtmosRepository by the controller.
	RepositoryRef      Reference  `json:"repositoryRef"`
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
	Outputs            *Reference `json:"writeOutputsToSecret,omitempty"`
}

// DeployAttempt identifies the checkout a particular runner Pod may have applied.
type DeployAttempt struct {
	PodUID     types.UID     `json:"podUID,omitempty"`
	Spec       ComponentSpec `json:"spec"`
	Repository string        `json:"repository"`
}

type Status struct {
	CancelledDeployUID types.UID       `json:"cancelledDeployUID,omitempty"`
	PendingDeploy      *DeployAttempt  `json:"pendingDeploy,omitempty"`
	RetainedTeardowns  []DeployAttempt `json:"retainedTeardowns,omitempty"`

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
	CheckoutFailed           bool               `json:"checkoutFailed,omitempty"`
	DependencyWaitFailed     bool               `json:"dependencyWaitFailed,omitempty"`
	FinishedAt               *metav1.Time       `json:"finishedAt,omitempty"`
	RunReason                string             `json:"runReason,omitempty"`
	AppliedSpec              *ComponentSpec     `json:"appliedSpec,omitempty"`
	AppliedRepository        string             `json:"appliedRepository,omitempty"`
	Plan                     string             `json:"plan,omitempty"`
	Changes                  *PlanSummary       `json:"changes,omitempty"`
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

// Field decodes a resource field into its wire representation.
func Field[T any](obj *unstructured.Unstructured, key string) (T, error) {
	defer perf.Track(nil, "operator.api.Field")()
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

type PlanChange struct {
	Address string   `json:"address"`
	Actions []string `json:"actions"`
}

type PlanSummary struct {
	Resources []PlanChange `json:"resources"`
	Total     int          `json:"total"`
}

// ReceiptName maps a plan digest to a Kubernetes ConfigMap name.
func ReceiptName(plan string) string {
	defer perf.Track(nil, "operator.api.ReceiptName")()
	digest := strings.TrimPrefix(plan, "plan-")
	return "atmos-review-" + digest[:receiptLabelLength] + "." + digest[receiptLabelLength:]
}

// ValidReceipt checks that an existing receipt is immutable and matches the plan.
func ValidReceipt(cm *core.ConfigMap, plan string) bool {
	defer perf.Track(nil, "operator.api.ValidReceipt")()
	return cm.Immutable != nil && *cm.Immutable && cm.Data["plan"] == plan
}

var planID = regexp.MustCompile("^plan-[a-f0-9]{64}$")

// ValidPlanID checks the wire format used by approval requests and review receipts.
func ValidPlanID(plan string) bool {
	defer perf.Track(nil, "operator.api.ValidPlanID")()
	return planID.MatchString(plan)
}

// CurrentRevision resolves a pin or sync stamp directly, or reads the current
// branch revision from the namespaced repository with the same freshness bound
// used to schedule runners. An empty result means the source is not ready.
func CurrentRevision(ctx context.Context, reader client.Reader, obj *unstructured.Unstructured, spec *ComponentSpec) (string, error) {
	defer perf.Track(nil, "operator.api.CurrentRevision")()
	if spec.Revision != "" {
		return spec.Revision, nil
	}
	if revision := obj.GetAnnotations()[SyncRevision]; revision != "" {
		return revision, nil
	}
	repo := Object(Repository)
	if err := reader.Get(ctx, client.ObjectKey{Namespace: obj.GetNamespace(), Name: spec.RepositoryRef.Name}, repo); err != nil {
		return "", client.IgnoreNotFound(err)
	}
	return RepositoryRevision(repo)
}

// RepositoryRevision returns the current checkout only while its observation is fresh.
func RepositoryRevision(repo *unstructured.Unstructured) (string, error) {
	defer perf.Track(nil, "operator.api.RepositoryRevision")()
	source, err := Field[Status](repo, "status")
	if err != nil {
		return "", err
	}
	spec, err := Field[struct {
		Interval           string `json:"interval"`
		StalenessThreshold string `json:"stalenessThreshold"`
	}](repo, SpecField)
	if err != nil {
		return "", err
	}
	cadence, err := time.ParseDuration(spec.Interval)
	if err != nil || cadence <= 0 {
		cadence = time.Minute
	}
	threshold, err := time.ParseDuration(spec.StalenessThreshold)
	if err != nil || threshold <= 0 {
		threshold = 2 * max(5*time.Second, cadence)
	}
	if source.ObservedGeneration == repo.GetGeneration() && source.LastPollTime != nil && time.Since(source.LastPollTime.Time) < threshold {
		return source.ResolvedRevision, nil
	}
	return "", nil
}
