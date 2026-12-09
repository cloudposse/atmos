package operator

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/wait"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type dependencyRef struct {
	Stack     string `json:"stack"`
	Component string `json:"component"`
	Optional  bool   `json:"optional"`
}

// The Atmos graph builder resolves imports, legacy declarations and cross-stack references.
func directDependencies(raw []byte, s *componentSpec) ([]dependencyRef, error) {
	var entries []struct {
		dependencyRef
		DependsOn []dependencyRef `json:"depends_on"`
	}
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e.Stack == s.Stack && e.Component == s.Component {
			return e.DependsOn, nil
		}
	}
	return nil, fmt.Errorf("%w: %s/%s", errGraphComponent, s.Stack, s.Component)
}

func (r *runner) waitDependencies(ctx context.Context, deps []dependencyRef) error {
	sync := podEnv.GetString("SYNC_REVISION")
	if len(deps) == 0 {
		return nil
	}
	waiting := ""
	err := wait.PollUntilContextTimeout(ctx, 2*time.Second, 10*time.Minute, true, func(ctx context.Context) (bool, error) {
		list := objects(Component)
		if err := r.client.List(ctx, list, client.InNamespace(r.namespace)); err != nil {
			return false, err
		}
		for _, dep := range deps {
			ready, err := dependencyReady(list.Items, &r.spec, sync, dep)
			if err != nil || !ready {
				waiting = dep.Stack + "/" + dep.Component
				return false, err
			}
		}
		return true, nil
	})
	if err != nil {
		return fmt.Errorf("waiting for Atmos dependencies (%s): %w", waiting, err)
	}
	return nil
}

func dependencyReady(items []unstructured.Unstructured, s *componentSpec, sync string, dep dependencyRef) (bool, error) {
	producer, err := dependencyProducer(items, s, dep)
	if err != nil {
		return false, err
	}
	if producer == nil {
		return dep.Optional, nil
	}
	st, err := field[status](producer, "status")
	if err != nil {
		return false, err
	}
	generation := producer.GetGeneration()
	if !producerCurrent(producer, &st, s.Revision, sync) {
		return false, nil
	}
	cond := meta.FindStatusCondition(st.Conditions, "Ready")
	if cond == nil || cond.ObservedGeneration != generation {
		return false, nil
	}
	switch cond.Reason {
	case "RunnerFailed", "PlanMismatch", "RepositoryMissing", "ReconcileFailed":
		return false, fmt.Errorf("%w: %s/%s: %s", errFailedDependency, dep.Stack, dep.Component, cond.Reason)
	case reasonApplied:
		return cond.Status == metav1.ConditionTrue, nil
	default:
		return false, nil
	}
}

func dependencyProducer(items []unstructured.Unstructured, s *componentSpec, dep dependencyRef) (*unstructured.Unstructured, error) {
	var producer *unstructured.Unstructured
	for i := range items {
		o := &items[i]
		peer, err := field[componentSpec](o, specField)
		if err != nil {
			return nil, err
		}
		if peer.PlanOnly || peer.RepositoryRef != s.RepositoryRef || peer.Component != dep.Component || peer.Stack != dep.Stack {
			continue
		}
		if producer != nil {
			return nil, fmt.Errorf("%w: %s/%s", errAmbiguousDependency, dep.Stack, dep.Component)
		}
		producer = o
	}
	return producer, nil
}

func producerCurrent(producer *unstructured.Unstructured, st *status, revision, sync string) bool {
	return producer.GetDeletionTimestamp() == nil && st.ObservedGeneration == producer.GetGeneration() && st.ObservedRevision == revision && st.ObservedSync == sync && producer.GetAnnotations()[syncRevision] == sync
}
