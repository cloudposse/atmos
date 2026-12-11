package controller

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/operator/internal/api"
)

func TestReviewedPlanIdentity(t *testing.T) {
	spec := api.ComponentSpec{Stack: "prod", Component: "network"}
	id := func(input, tree string) string {
		t.Helper()
		plan, _, err := fingerprint([]byte(input), "https://example.org/infra.git", tree, &spec)
		require.NoError(t, err)
		return plan
	}
	const original = `{"timestamp":"before","state":9007199254740992}`
	plan := id(original, "tree")
	require.Regexp(t, "^plan-[a-f0-9]{64}$", plan)
	require.Equal(t, plan, id(`{"state":9007199254740992,"timestamp":"after"}`, "tree"))
	require.NotEqual(t, plan, id(`{"state":9007199254740993}`, "tree"))
	require.NotEqual(t, plan, id(original, "new tree"))

	receipt := core.ConfigMap{Immutable: ptr.To(true), Data: map[string]string{"plan": plan}}
	require.True(t, api.ValidReceipt(&receipt, plan))
	require.False(t, api.ValidReceipt(&receipt, id(original, "different")))
	receipt.Immutable = ptr.To(false)
	require.False(t, api.ValidReceipt(&receipt, plan))
}

func TestDependencyRequiresCurrentProducer(t *testing.T) {
	s := api.ComponentSpec{Kind: "kubernetes", RepositoryRef: api.Reference{Name: "source"}, Stack: "prod", Component: "app", Revision: strings.Repeat("a", 40)}
	deps, err := directDependencies([]byte(`[{"kind":"helm","component":"app","stack":"prod","depends_on":[]},{"kind":"kubernetes","component":"app","stack":"prod","depends_on":[{"kind":"terraform","component":"network","stack":"shared"}]}]`), &s)
	require.NoError(t, err)
	require.Len(t, deps, 1)
	o := api.Object(api.Component)
	o.SetGeneration(3)
	o.SetAnnotations(map[string]string{api.SyncRevision: "delivery"})
	o.Object["spec"] = map[string]any{"kind": "terraform", "component": "network", "stack": "shared", "repositoryRef": map[string]any{"name": "source"}}
	state := map[string]any{"observedGeneration": int64(3), "observedRevision": s.Revision, "observedSyncRevision": "delivery", "conditions": []any{
		map[string]any{"type": "Reconciling", "status": "False"},
		map[string]any{"type": "Ready", "status": "True", "observedGeneration": int64(3), "reason": "Applied"},
	}}
	o.Object["status"] = state
	otherKind := o.DeepCopy()
	otherKind.Object[api.SpecField].(map[string]any)["kind"] = "helm"
	items := []unstructured.Unstructured{*otherKind, *o}
	ready, err := dependencyReady(items, &s, "delivery", deps[0])
	require.NoError(t, err)
	require.True(t, ready)
	for _, key := range []string{"observedRevision", "observedSyncRevision", "observedGeneration"} {
		before := state[key]
		if key == "observedGeneration" {
			state[key] = int64(2)
		} else {
			state[key] = "old"
		}
		ready, err = dependencyReady(items, &s, "delivery", deps[0])
		require.NoError(t, err)
		require.False(t, ready, key)
		state[key] = before
	}
	_, err = dependencyReady(append(items, *o), &s, "delivery", deps[0])
	require.ErrorContains(t, err, "ambiguous")
	ready, err = dependencyReady(nil, &s, "delivery", deps[0])
	require.NoError(t, err)
	require.False(t, ready)
	deps[0].Optional = true
	ready, err = dependencyReady(nil, &s, "delivery", deps[0])
	require.NoError(t, err)
	require.True(t, ready)
	now := metav1.Now()
	o.SetDeletionTimestamp(&now)
	ready, err = dependencyReady(items, &s, "delivery", deps[0])
	require.NoError(t, err)
	require.False(t, ready)
}

func TestDependencyWaitRecordsRetryBeforeDeploy(t *testing.T) {
	r, _ := newNativeTestRunner(t, "kubernetes")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := r.waitDependencies(ctx, []dependencyRef{{Kind: "terraform", Stack: "prod", Component: "network"}})
	require.ErrorIs(t, err, context.Canceled)
	result := nativeTestResult(t, r)
	require.Equal(t, reasonDependencyWaitFailed, result.Reason)
	require.False(t, result.DeployStarted)
}

func TestDependencyWaitEndsWhenConsumerChanges(t *testing.T) {
	ctx := t.Context()
	r, _ := newNativeTestRunner(t, "kubernetes")
	consumer := api.Object(api.Component)
	consumer.SetName("app")
	consumer.SetNamespace(r.namespace)
	consumer.SetUID("consumer")
	consumer.SetGeneration(3)
	consumer.SetAnnotations(map[string]string{api.SyncRevision: "third"})
	require.NoError(t, r.client.Create(ctx, consumer))
	deps := []dependencyRef{{Kind: "terraform", Component: "network", Optional: true}}
	t.Setenv(componentUIDEnv, string(consumer.GetUID()))
	t.Setenv(componentGenerationEnv, "3")
	t.Setenv("SYNC_REVISION", "third")
	require.NoError(t, r.waitDependencies(ctx, deps))
	for _, tc := range []struct{ key, value string }{
		{componentGenerationEnv, "2"}, {"SYNC_REVISION", "second"}, {componentUIDEnv, "deleted-uid"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			t.Setenv(tc.key, tc.value)
			require.ErrorIs(t, r.waitDependencies(ctx, deps), errUtils.ErrOperatorRunSuperseded)
			result := nativeTestResult(t, r)
			require.True(t, result.failedBeforeDeploy())
		})
	}
}

func TestSelectRemoteRef(t *testing.T) {
	branch := strings.Repeat("a", 40)
	tag := strings.Repeat("b", 40)
	peeled := strings.Repeat("c", 40)
	refs := branch + "\trefs/heads/main\n" + branch + "\trefs/tags/v1.1.0\n" + tag + "\trefs/tags/v1.2.0\n" + peeled + "\trefs/tags/v1.2.0^{}\n"
	for _, tc := range []struct {
		ref  sourceRef
		want string
	}{
		{sourceRef{Branch: "main"}, branch}, {sourceRef{Tag: "v1.2.0"}, peeled}, {sourceRef{Semver: "~1.2"}, peeled},
	} {
		got, err := selectRemoteRef(refs, tc.ref)
		require.NoError(t, err)
		require.Equal(t, tc.want, got)
	}
	_, err := selectRemoteRef(refs, sourceRef{Tag: "missing"})
	require.Error(t, err)
}

func TestRepositoryAuthIsScopedToHTTPS(t *testing.T) {
	ctx := t.Context()
	creds := &core.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "reader", Namespace: "tenant"}, Type: core.SecretTypeBasicAuth,
		Data: map[string][]byte{"username": []byte("reader"), "password": []byte("test")},
	}
	c := fake.NewClientBuilder().WithObjects(creds).Build()
	address := "https://git.example.net/team/infra.git"
	env, err := gitEnvironment(ctx, c, "tenant", address, "reader")
	require.NoError(t, err)
	require.Contains(t, env, "GIT_CONFIG_KEY_0=http."+address+".extraHeader")
	_, err = gitEnvironment(ctx, c, "other", address, "reader")
	require.Error(t, err)
	_, err = gitEnvironment(ctx, c, "tenant", "http://git.example.net/infra", "reader")
	require.ErrorContains(t, err, "HTTPS")
}

func TestCompletedRunnerCannotMarkNewDeliveryReady(t *testing.T) {
	ctx := t.Context()
	o := api.Object(api.Component)
	o.SetName("app")
	o.SetNamespace("tenant")
	o.SetGeneration(4)
	o.SetAnnotations(map[string]string{api.SyncRevision: "new-delivery"})
	c := fake.NewClientBuilder().WithStatusSubresource(o).WithObjects(o).Build()
	require.NoError(t, c.Get(ctx, client.ObjectKeyFromObject(o), o))
	spec := api.ComponentSpec{Revision: strings.Repeat("a", 40), Component: "app", Stack: "prod"}
	raw, err := json.Marshal(spec)
	require.NoError(t, err)
	pod := &core.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "previous-run", Annotations: map[string]string{"atmos.tools/generation": "4", api.SyncRevision: "previous-delivery"}},
		Spec:       core.PodSpec{Containers: []core.Container{{Name: "runner", Env: []core.EnvVar{{Name: "COMPONENT", Value: string(raw)}}}}},
		Status:     core.PodStatus{Phase: core.PodSucceeded, ContainerStatuses: []core.ContainerStatus{{Name: "runner", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{Message: `{"reason":"Applied"}`}}}}},
	}
	r := reconciler{Client: c}
	require.NoError(t, (&componentReconciliation{reconciler: &r, object: o, spec: spec}).observePod(ctx, pod))
	require.NoError(t, c.Get(ctx, client.ObjectKeyFromObject(o), o))
	st, err := api.Field[status](o, "status")
	require.NoError(t, err)
	require.Equal(t, "previous-delivery", st.FinishedSync)
	require.Equal(t, "new-delivery", st.ObservedSync)
	ready := meta.FindStatusCondition(st.Conditions, "Ready")
	require.NotNil(t, ready)
	require.Equal(t, metav1.ConditionFalse, ready.Status)
	require.Equal(t, "Reconciling", ready.Reason)
}

func TestReviewedArtifactMustMatchReceipt(t *testing.T) {
	dir := t.TempDir()
	spec := api.ComponentSpec{Stack: "prod", Component: "app", ApprovePlan: "reviewed", PlanfileStore: "reviews"}
	const fresh = `{"output_changes":{"message":{"after":"reviewed"}}}`
	const url = "https://example.org/infra.git"
	const tree = "tree"
	plan, _, err := fingerprint([]byte(fresh), url, tree, &spec)
	require.NoError(t, err)
	receipt := &core.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: "tenant", Name: api.ReceiptName(plan)}, Immutable: ptr.To(true), Data: map[string]string{"plan": plan}}
	r := runner{client: fake.NewClientBuilder().WithObjects(receipt).Build(), namespace: "tenant", workdir: dir, spec: spec, repository: url, tree: tree}
	stored := fresh
	r.command = func(_ context.Context, out io.Writer, env []string, name string, args ...string) error {
		require.Equal(t, "atmos", name)
		require.Equal(t, "terraform", args[0])
		path := args[len(args)-1]
		switch args[1] {
		case "planfile":
			require.Contains(t, env, "ATMOS_CI_SHA="+tree)
			require.Equal(t, []string{"planfile", "download", "app", "-s", "prod", "--store", "reviews", "--output", path}, args[1:])
			return os.WriteFile(path, []byte(stored), 0o600)
		case "show":
			require.Equal(t, []string{"show", "app", "-s", "prod", "--", "-json", path}, args[1:])
			raw, err := os.ReadFile(path)
			require.NoError(t, err)
			_, err = out.Write(raw)
			return err
		default:
			t.Fatalf("unexpected command: %v", args)
			return nil
		}
	}
	ok, err := r.approved(t.Context(), plan)
	require.NoError(t, err)
	require.True(t, ok)
	stored = `{"output_changes":{"message":{"after":"substituted"}}}`
	ok, err = r.approved(t.Context(), plan)
	require.NoError(t, err)
	require.False(t, ok)
}

func TestExplicitApprovalDeploysExactLocalPlan(t *testing.T) {
	spec := api.ComponentSpec{Stack: "prod", Component: "app", PlanfileStore: "reviews"}
	const rawPlan = `{"resource_changes":[]}`
	const repo = "https://example.org/infra.git"
	const tree = "tree"
	approvedID, _, err := fingerprint([]byte(rawPlan), repo, tree, &spec)
	require.NoError(t, err)
	for _, tc := range []struct {
		name, approval, reason string
	}{
		{"explicit", approvedID, reasonApplied},
		{"auto", "auto", reasonApplied},
		{"mismatch", approvedID + "x", "PlanMismatch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "fresh.tfplan")
			r := runner{spec: spec, repository: repo, tree: tree, terminationPath: filepath.Join(dir, "termination")}
			r.spec.ApprovePlan = tc.approval
			var calls []string
			r.command = func(_ context.Context, out io.Writer, _ []string, name string, args ...string) error {
				require.Equal(t, "atmos", name)
				require.Equal(t, "terraform", args[0])
				calls = append(calls, args[1])
				switch args[1] {
				case "plan":
					require.Contains(t, args, "-out="+path)
				case "show":
					require.Equal(t, path, args[len(args)-1])
					_, err := io.WriteString(out, rawPlan)
					return err
				case "deploy":
					require.Equal(t, []string{"deploy", "app", "-s", "prod", "--planfile", path, "--verify-plan=false"}, args[1:])
				default:
					t.Fatalf("unexpected command: %v", args)
				}
				return nil
			}
			require.NoError(t, r.planAndDeploy(t.Context(), path))
			raw, err := os.ReadFile(r.terminationPath)
			require.NoError(t, err)
			var result runResult
			require.NoError(t, json.Unmarshal(raw, &result))
			require.Equal(t, tc.reason, result.Reason)
			require.Equal(t, approvedID, result.Plan)
			require.Equal(t, tc.reason == reasonApplied, slices.Contains(calls, "deploy"))
		})
	}
}

func TestManualPlanCanPreviewBeforeDependencyIsReady(t *testing.T) {
	r, _ := newNativeTestRunner(t, "terraform")
	ready := false
	plan := `{"output_changes":{"source":{"after":"before"}}}`
	r.command = func(_ context.Context, out io.Writer, _ []string, _ string, args ...string) error {
		switch args[1] {
		case "dependencies":
			if !ready {
				return context.DeadlineExceeded
			}
			_, err := io.WriteString(out, `[{"kind":"terraform","component":"app","stack":"dev"}]`)
			return err
		case "plan":
			return nil
		case "show":
			_, err := io.WriteString(out, plan)
			return err
		default:
			t.Fatalf("unexpected command %v", args)
			return nil
		}
	}
	require.NoError(t, r.reconcileKind(t.Context(), false))
	require.Equal(t, "PendingApproval", nativeTestResult(t, r).Reason)
	for _, approval := range []string{"auto", "reviewed", nativeTestResult(t, r).Plan} {
		r.spec.ApprovePlan = approval
		require.ErrorIs(t, r.reconcileKind(t.Context(), false), context.DeadlineExceeded)
	}
	// Once producers are ready, approval must match a fresh plan that sees
	// their new outputs. Reusing the original preview would deploy here.
	ready = true
	plan = `{"output_changes":{"source":{"after":"updated"}}}`
	require.NoError(t, r.reconcileKind(t.Context(), false))
	require.Equal(t, "PlanMismatch", nativeTestResult(t, r).Reason)
}

func TestDestroyVerifiesBackendState(t *testing.T) {
	const empty = `{"version":4,"resources":[]}`
	const deposed = `{"version":4,"resources":[{"module":"module.child","mode":"managed","instances":[{"deposed":"old"}]}]}`
	for _, tc := range []struct {
		name, state, show                     string
		destroyErr, readErr, showErr, wantErr error
	}{
		{name: "ignored failure with surviving instance", state: deposed, wantErr: errUtils.ErrOperatorDestroyIncomplete},
		{name: "empty remote state", state: empty},
		{name: "data sources only", state: `{"version":4,"resources":[{"mode":"data","instances":[{}]}]}`},
		{name: "never created", show: `{"format_version":"1.0"}`},
		{name: "ignored state reads", wantErr: errUtils.ErrOperatorDestroyIncomplete},
		{name: "inconsistent reads", show: `{"format_version":"1.0","values":{"root_module":{}}}`, wantErr: errUtils.ErrOperatorDestroyIncomplete},
		{name: "plan is not state", show: `{"format_version":"1.0","planned_values":{}}`, wantErr: errUtils.ErrOperatorDestroyIncomplete},
		{name: "unknown state", state: `{"version":5,"resources":[]}`, wantErr: errUtils.ErrOperatorDestroyIncomplete},
		{name: "invalid state", state: "invalid", wantErr: errUtils.ErrOperatorDestroyIncomplete},
		{name: "failed state read", readErr: context.Canceled, wantErr: errUtils.ErrOperatorDestroyIncomplete},
		{name: "failed empty-state verification", showErr: context.DeadlineExceeded, wantErr: errUtils.ErrOperatorDestroyIncomplete},
		{name: "failed destroy", destroyErr: context.Canceled, wantErr: context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, _ := newNativeTestRunner(t, "terraform")
			var calls []string
			r.command = func(_ context.Context, out io.Writer, _ []string, name string, args ...string) error {
				require.Equal(t, "atmos", name)
				calls = append(calls, args[1])
				switch args[1] {
				case "destroy":
					require.Equal(t, []string{"terraform", "destroy", "app", "-s", "dev", "--", "-auto-approve"}, args)
					return tc.destroyErr
				case "state":
					require.Equal(t, []string{"terraform", "state", "pull", "app", "-s", "dev"}, args)
					_, err := io.WriteString(out, tc.state)
					require.NoError(t, err)
					return tc.readErr
				case "show":
					require.Equal(t, []string{"terraform", "show", "app", "-s", "dev", "--", "-json"}, args)
					_, err := io.WriteString(out, tc.show)
					require.NoError(t, err)
					return tc.showErr
				default:
					t.Fatalf("unexpected command %v", args)
					return nil
				}
			}
			err := r.reconcileKind(t.Context(), true)
			require.ErrorIs(t, err, tc.wantErr)
			if tc.readErr != nil {
				require.ErrorIs(t, err, tc.readErr)
			}
			if tc.showErr != nil {
				require.ErrorIs(t, err, tc.showErr)
			}
			if tc.destroyErr != nil {
				require.Equal(t, []string{"destroy"}, calls)
			}
			if tc.wantErr == nil {
				require.Equal(t, reasonDestroyed, nativeTestResult(t, r).Reason)
			} else {
				require.NoFileExists(t, r.terminationPath)
			}
		})
	}
}
