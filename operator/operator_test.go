package operator

import (
	"encoding/json"
	"os"
	"path/filepath"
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
)

func TestReviewedPlanIdentity(t *testing.T) {
	spec := componentSpec{Stack: "prod", Component: "network"}
	id := func(input, tree string) string {
		t.Helper()
		plan, _, err := fingerprint([]byte(input), "https://example.org/infra.git", tree, &spec)
		require.NoError(t, err)
		return plan
	}
	const original = `{"timestamp":"before","state":9007199254740992}`
	plan := id(original, "tree")
	require.Regexp(t, planID, plan)
	require.Equal(t, plan, id(`{"state":9007199254740992,"timestamp":"after"}`, "tree"))
	require.NotEqual(t, plan, id(`{"state":9007199254740993}`, "tree"))
	require.NotEqual(t, plan, id(original, "new tree"))

	receipt := core.ConfigMap{Immutable: ptr.To(true), Data: map[string]string{"plan": plan}}
	require.True(t, validReceipt(&receipt, plan))
	require.False(t, validReceipt(&receipt, id(original, "different")))
	receipt.Immutable = ptr.To(false)
	require.False(t, validReceipt(&receipt, plan))
}

func TestDependencyRequiresCurrentProducer(t *testing.T) {
	s := componentSpec{RepositoryRef: reference{Name: "source"}, Stack: "prod", Component: "app", Revision: strings.Repeat("a", 40)}
	deps, err := directDependencies([]byte(`[{"component":"app","stack":"prod","depends_on":[{"component":"network","stack":"shared"}]}]`), &s)
	require.NoError(t, err)
	require.Len(t, deps, 1)
	o := object(Component)
	o.SetGeneration(3)
	o.SetAnnotations(map[string]string{syncRevision: "delivery"})
	o.Object["spec"] = map[string]any{"component": "network", "stack": "shared", "repositoryRef": map[string]any{"name": "source"}}
	state := map[string]any{"observedGeneration": int64(3), "observedRevision": s.Revision, "observedSyncRevision": "delivery", "conditions": []any{
		map[string]any{"type": "Reconciling", "status": "False"},
		map[string]any{"type": "Ready", "status": "True", "observedGeneration": int64(3), "reason": "Applied"},
	}}
	o.Object["status"] = state
	items := []unstructured.Unstructured{*o}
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
	o := object(Component)
	o.SetName("app")
	o.SetNamespace("tenant")
	o.SetGeneration(4)
	o.SetAnnotations(map[string]string{syncRevision: "new-delivery"})
	c := fake.NewClientBuilder().WithStatusSubresource(o).WithObjects(o).Build()
	require.NoError(t, c.Get(ctx, client.ObjectKeyFromObject(o), o))
	spec := componentSpec{Revision: strings.Repeat("a", 40), Component: "app", Stack: "prod"}
	raw, err := json.Marshal(spec)
	require.NoError(t, err)
	pod := &core.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "previous-run", Annotations: map[string]string{"atmos.tools/generation": "4", syncRevision: "previous-delivery"}},
		Spec:       core.PodSpec{Containers: []core.Container{{Env: []core.EnvVar{{Name: "COMPONENT", Value: string(raw)}}}}},
		Status:     core.PodStatus{Phase: core.PodSucceeded, ContainerStatuses: []core.ContainerStatus{{Name: "runner", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{Message: `{"reason":"Applied"}`}}}}},
	}
	r := reconciler{Client: c}
	require.NoError(t, (&componentReconciliation{reconciler: &r, object: o, spec: spec}).observePod(ctx, pod))
	require.NoError(t, c.Get(ctx, client.ObjectKeyFromObject(o), o))
	st, err := field[status](o, "status")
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
	script := `#!/bin/sh
set -eu
case "$2" in
    planfile)
        [ "$3" = download ] && [ -n "$ATMOS_CI_SHA" ]
        while [ "$1" != --output ]; do shift; done
        printf '%s' "$STORED_PLAN" > "$2"
        ;;
    show)
        for arg in "$@"; do path="$arg"; done
        cat "$path"
        ;;
    *) exit 1 ;;
esac
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "atmos"), []byte(script), 0o700))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	spec := componentSpec{Stack: "prod", Component: "app", ApprovePlan: "reviewed", PlanfileStore: "reviews"}
	const fresh = `{"output_changes":{"message":{"after":"reviewed"}}}`
	const url = "https://example.org/infra.git"
	const tree = "tree"
	plan, _, err := fingerprint([]byte(fresh), url, tree, &spec)
	require.NoError(t, err)
	receipt := &core.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: "tenant", Name: receiptName(plan)}, Immutable: ptr.To(true), Data: map[string]string{"plan": plan}}
	r := runner{client: fake.NewClientBuilder().WithObjects(receipt).Build(), namespace: "tenant", workdir: dir, spec: spec, repository: url, tree: tree}
	t.Setenv("STORED_PLAN", fresh)
	ok, err := r.approved(t.Context(), plan)
	require.NoError(t, err)
	require.True(t, ok)
	t.Setenv("STORED_PLAN", `{"output_changes":{"message":{"after":"substituted"}}}`)
	ok, err = r.approved(t.Context(), plan)
	require.NoError(t, err)
	require.False(t, ok)
}
