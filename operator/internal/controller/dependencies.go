package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/wait"
	"sigs.k8s.io/controller-runtime/pkg/client"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/operator/internal/api"
)

type dependencyRef struct {
	Kind      string `json:"kind,omitempty"`
	Stack     string `json:"stack"`
	Component string `json:"component"`
	Optional  bool   `json:"optional"`
}

// The Atmos graph builder resolves imports, legacy declarations and cross-stack references.
func directDependencies(raw []byte, s *api.ComponentSpec) ([]dependencyRef, error) {
	var entries []struct {
		dependencyRef
		DependsOn []dependencyRef `json:"depends_on"`
	}
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e.Stack == s.Stack && e.Component == s.Component && e.Kind == s.Kind {
			return e.DependsOn, nil
		}
	}
	return nil, fmt.Errorf("%w: %s/%s", errUtils.ErrOperatorGraphComponent, s.Stack, s.Component)
}

func (r *runner) waitDependencies(ctx context.Context, deps []dependencyRef) error {
	sync := podEnv.GetString("SYNC_REVISION")
	if len(deps) == 0 {
		return nil
	}
	uid, generation := podEnv.GetString(componentUIDEnv), podEnv.GetString(componentGenerationEnv)
	waiting := ""
	err := wait.PollUntilContextTimeout(ctx, 2*time.Second, 10*time.Minute, true, func(ctx context.Context) (bool, error) {
		list := api.Objects(api.Component)
		if err := r.client.List(ctx, list, client.InNamespace(r.namespace)); err != nil {
			return false, err
		}
		if uid != "" && !currentConsumer(list.Items, uid, generation, sync) {
			return false, errUtils.ErrOperatorRunSuperseded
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
		return errors.Join(fmt.Errorf("waiting for Atmos dependencies (%s): %w", waiting, err),
			r.record(runResult{Reason: reasonDependencyWaitFailed}))
	}
	return nil
}

// Both ends of a dependency can change independently during a wait. Only a
// change to this runner's own Component proves its wait is obsolete.
func currentConsumer(items []unstructured.Unstructured, uid, generation, sync string) bool {
	for i := range items {
		o := &items[i]
		if string(o.GetUID()) == uid {
			return o.GetDeletionTimestamp() == nil && strconv.FormatInt(o.GetGeneration(), decimalBase) == generation &&
				o.GetAnnotations()[api.SyncRevision] == sync
		}
	}
	return false
}

func dependencyReady(items []unstructured.Unstructured, s *api.ComponentSpec, sync string, dep dependencyRef) (bool, error) {
	producer, err := dependencyProducer(items, s, dep)
	if err != nil {
		return false, err
	}
	if producer == nil {
		return dep.Optional, nil
	}
	st, err := api.Field[status](producer, "status")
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
	case reasonRunnerFailed, "PlanMismatch", "RepositoryMissing", "ReconcileFailed", api.ReasonPolicyDenied, api.ReasonPolicyEvaluationFailed:
		return false, fmt.Errorf("%w: %s/%s: %s", errUtils.ErrOperatorFailedDependency, dep.Stack, dep.Component, cond.Reason)
	case reasonApplied:
		return cond.Status == metav1.ConditionTrue, nil
	default:
		return false, nil
	}
}

func dependencyProducer(items []unstructured.Unstructured, s *api.ComponentSpec, dep dependencyRef) (*unstructured.Unstructured, error) {
	var producer *unstructured.Unstructured
	for i := range items {
		o := &items[i]
		peer, err := api.Field[api.ComponentSpec](o, api.SpecField)
		if err != nil {
			return nil, err
		}
		if peer.PlanOnly || peer.RepositoryRef != s.RepositoryRef || !dep.matches(&peer) {
			continue
		}
		if producer != nil {
			return nil, fmt.Errorf("%w: %s/%s", errUtils.ErrOperatorAmbiguousDependency, dep.Stack, dep.Component)
		}
		producer = o
	}
	return producer, nil
}

func producerCurrent(producer *unstructured.Unstructured, st *status, revision, sync string) bool {
	return producer.GetDeletionTimestamp() == nil && st.ObservedGeneration == producer.GetGeneration() && st.ObservedRevision == revision && st.ObservedSync == sync && producer.GetAnnotations()[api.SyncRevision] == sync
}

func (d dependencyRef) matches(peer *api.ComponentSpec) bool {
	return d.Component == peer.Component && d.Stack == peer.Stack && d.Kind == peer.Kind
}
