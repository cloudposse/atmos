package controller

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/cloudposse/atmos/operator/internal/api"
	"github.com/cloudposse/atmos/pkg/policy/admission"
)

func pinNamespacePolicy(t *testing.T, predicate string) {
	t.Helper()
	bundle := t.TempDir()
	raw, err := os.ReadFile(filepath.Join("..", "..", "demo", "namespace-policy", "policy.yaml"))
	require.NoError(t, err)
	doc := strings.Replace(string(raw), "input.stack == 'payments-prod' && input.namespace != 'payments-prod'", predicate, 1)
	path := filepath.Join(bundle, "policy.yaml")
	require.NoError(t, os.WriteFile(path, []byte(doc), 0o600))
	t.Setenv("ATMOS_POLICY_DIR", bundle)
	restore, err := admission.BeginInvocation()
	require.NoError(t, err)
	t.Cleanup(restore)
	// A later change to the file must not change the running controller's bundle.
	require.NoError(t, os.Remove(path))
}

func TestOperatorRunNamespacePolicy(t *testing.T) {
	pinNamespacePolicy(t, "input.stack == 'payments-prod' && input.namespace != 'payments-prod'")
	t.Setenv("POD_NAMESPACE", "payments-prod")
	revision := strings.Repeat("a", 40)
	for _, namespace := range []string{"payments-prod", "other-team"} {
		t.Run(namespace, func(t *testing.T) {
			o := api.Object(api.Component)
			o.SetName("release")
			o.SetNamespace(namespace)
			o.SetUID("release-uid")
			o.SetGeneration(2)
			o.SetAnnotations(map[string]string{api.SyncRevision: revision})
			o.Object[api.SpecField] = map[string]any{"kind": "helm", "component": "api", "stack": "payments-prod", "approvePlan": "reviewed", "repositoryRef": map[string]any{"name": "source"}}
			repo := api.Object(api.Repository)
			repo.SetNamespace(namespace)
			repo.SetName("source")
			repo.Object[api.SpecField] = map[string]any{"url": teardownRepository}
			r := reconciler{Client: fake.NewClientBuilder().WithObjects(o, repo).WithStatusSubresource(o).Build(), kind: api.Component}
			key := client.ObjectKeyFromObject(o)
			_, err := r.Reconcile(t.Context(), reconcile.Request{NamespacedName: key})
			require.NoError(t, err)
			require.NoError(t, r.Get(t.Context(), key, o))
			s, err := api.Field[status](o, "status")
			require.NoError(t, err)
			ready := meta.FindStatusCondition(s.Conditions, "Ready")
			require.NotNil(t, ready)
			require.Equal(t, o.GetGeneration(), ready.ObservedGeneration)
			require.Equal(t, revision, s.ObservedRevision)
			require.Equal(t, revision, s.ObservedSync)
			var pods core.PodList
			require.NoError(t, r.List(t.Context(), &pods))
			if namespace == "payments-prod" {
				require.Equal(t, "Running", ready.Reason)
				require.Len(t, pods.Items, 1)
				require.Equal(t, namespace, pods.Items[0].Namespace)
				return
			}
			require.Empty(t, pods.Items)
			require.Equal(t, metav1.ConditionFalse, ready.Status)
			require.Equal(t, api.ReasonPolicyDenied, ready.Reason)
			require.Contains(t, ready.Message, "payments/require-namespace")
			require.Contains(t, ready.Message, "The payments-prod stack must run in the payments-prod namespace.")
		})
	}
}

func TestOperatorRunAdmissionInputs(t *testing.T) {
	const requireReviewed = "input.action == 'apply' && input.approval_mode != 'reviewed'"
	for _, tc := range []struct {
		name, approve, account, predicate, reason string
		planOnly, destroy, allowed                bool
	}{
		{name: "branch preview", approve: "auto", planOnly: true, predicate: "input.action == 'preview' && input.approval_mode == 'auto' && input.service_account == 'default'"},
		{name: "pending approval", predicate: "input.action == 'preview' && input.approval_mode == 'pending'"},
		{name: "deploy", approve: "auto", account: "deploy", predicate: "input.action == 'apply' && input.service_account == 'deploy'"},
		{name: "reviewed apply allowed", approve: "reviewed", predicate: requireReviewed, allowed: true},
		{name: "auto apply denied", approve: "auto", predicate: requireReviewed},
		{name: "explicit plan denied", approve: "plan-" + strings.Repeat("c", 64), predicate: requireReviewed},
		{name: "explicit approval mode", approve: "plan-" + strings.Repeat("c", 64), predicate: "input.approval_mode == 'explicit'"},
		{name: "teardown of recorded stack", approve: "auto", destroy: true, predicate: "input.action == 'destroy' && input.stack == 'deployed' && input.approval_mode == 'auto'"},
		{name: "evaluation error", predicate: "input.unknown == 'sensitive-value'", reason: api.ReasonPolicyEvaluationFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pinNamespacePolicy(t, "input.namespace == 'tenant' && input.name == 'component' && input.repository == 'source' && input.component_type == 'helm' && input.component == 'api' && input.revision == '"+strings.Repeat("b", 40)+"' && "+tc.predicate)
			spec := api.ComponentSpec{Kind: "helm", Component: "api", Stack: "deployed", Revision: strings.Repeat("b", 40), RepositoryRef: api.Reference{Name: "source"}, ApprovePlan: tc.approve, PlanOnly: tc.planOnly, ServiceAccountName: tc.account}
			r := newTeardownRun(t, &spec)
			if tc.destroy {
				require.NoError(t, r.Delete(t.Context(), r.object))
				refreshTeardownRun(t, r)
				r.status.AppliedSpec, r.status.AppliedRepository = &spec, teardownRepository
				r.spec.Stack, r.spec.Revision, r.spec.ApprovePlan = "edited", strings.Repeat("c", 40), "reviewed"
				require.NoError(t, r.reconcileDeletion(t.Context()))
			} else {
				require.NoError(t, r.schedule(t.Context(), teardownRepository))
			}
			refreshTeardownRun(t, r)
			ready := meta.FindStatusCondition(r.status.Conditions, "Ready")
			require.NotNil(t, ready)
			var pods core.PodList
			require.NoError(t, r.List(t.Context(), &pods))
			if tc.allowed {
				require.Equal(t, "Running", ready.Reason)
				require.Len(t, pods.Items, 1)
				return
			}
			reason := api.ReasonPolicyDenied
			if tc.reason != "" {
				reason = tc.reason
			}
			require.Equal(t, reason, ready.Reason)
			require.NotContains(t, ready.Message, "sensitive-value")
			require.Equal(t, spec.Revision, r.status.ObservedRevision)
			require.Empty(t, pods.Items)
			if tc.destroy {
				require.Contains(t, r.object.GetFinalizers(), finalizer)
				require.Equal(t, &spec, r.status.AppliedSpec)
			}
		})
	}
}
