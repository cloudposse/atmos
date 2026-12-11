package operator

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	typedcore "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/rest"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/operator/internal/api"
	"github.com/cloudposse/atmos/pkg/kube/podlogs"
)

func TestDisabledRevisionPlanFinishesWithoutReceipt(t *testing.T) {
	t.Setenv("GITHUB_STEP_SUMMARY", "")
	var creates int
	c := fake.NewClientBuilder().WithInterceptorFuncs(interceptor.Funcs{
		Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			creates++
			require.Equal(t, api.Component, obj.GetObjectKind().GroupVersionKind().Kind)
			preview := obj.(*unstructured.Unstructured)
			preview.SetGeneration(1)
			preview.Object["status"] = map[string]any{"finishedRun": "runner", "finishedGeneration": int64(1), "runReason": api.ReasonSkipped}
			return c.Create(ctx, obj, opts...)
		},
	}).Build()
	cluster := Cluster{Client: c, Namespace: "tenant"}
	var output bytes.Buffer
	require.NoError(t, cluster.PreviewComponent(t.Context(), &output, []string{"repo", "revision", "prod", "app"}, PreviewOptions{Kind: "helm"}))
	require.Equal(t, 1, creates)
	require.Equal(t, "Skipped disabled component app in stack prod.\n", output.String())
}

func TestDeleteQualifiedComponentWaitsForResolvedObject(t *testing.T) {
	obj := api.Object(api.Component)
	obj.SetName("platform-app")
	obj.SetNamespace("tenant")
	obj.SetUID("original")
	obj.Object[api.SpecField] = map[string]any{"stack": "prod", "component": "app"}
	var observed []client.ObjectKey
	c := fake.NewClientBuilder().WithObjects(obj).WithInterceptorFuncs(interceptor.Funcs{
		Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
			observed = append(observed, key)
			return c.Get(ctx, key, obj, opts...)
		},
	}).Build()
	cluster := Cluster{Client: c, Namespace: "tenant"}
	require.NoError(t, cluster.Delete(t.Context(), "prod/app"))
	require.Equal(t, []client.ObjectKey{client.ObjectKeyFromObject(obj)}, observed)
}

func TestRevisionPlanIsolatedFromRegisteredComponents(t *testing.T) {
	plan := "plan-" + strings.Repeat("a", 64)
	registered := func(ns string) *unstructured.Unstructured {
		o := api.Object(api.Component)
		o.SetNamespace(ns)
		o.SetName("message")
		o.Object[api.SpecField] = map[string]any{"approvePlan": "auto"}
		return o
	}
	c := fake.NewClientBuilder().WithObjects(registered("payments"), registered("other")).WithInterceptorFuncs(interceptor.Funcs{
		Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			if o, ok := obj.(*unstructured.Unstructured); ok {
				require.Equal(t, "payments", o.GetNamespace())
				spec := o.Object[api.SpecField].(map[string]any)
				require.Equal(t, true, spec["planOnly"])
				require.NotContains(t, spec, "approvePlan")
				require.Equal(t, "planner", spec["serviceAccountName"])
				require.Equal(t, "kubernetes", spec["kind"])
				o.SetGeneration(1)
				o.Object["status"] = map[string]any{"finishedRun": "runner", "finishedGeneration": int64(1), "runReason": "PendingApproval", "plan": plan}
			}
			return c.Create(ctx, obj, opts...)
		},
	}).Build()
	cluster := Cluster{Client: c, Namespace: "payments"}
	var out bytes.Buffer
	require.NoError(t, cluster.PreviewComponent(t.Context(), &out, []string{"repo", strings.Repeat("b", 40), "prod", "message"}, PreviewOptions{Kind: "kubernetes", ServiceAccount: "planner"}))
	require.Equal(t, plan+"\n", out.String())
	for _, ns := range []string{"payments", "other"} {
		list := api.Objects(api.Component)
		require.NoError(t, c.List(t.Context(), list, client.InNamespace(ns)))
		require.Len(t, list.Items, 1)
		require.Equal(t, registered(ns).Object[api.SpecField], list.Items[0].Object[api.SpecField])
		var receipts core.ConfigMapList
		require.NoError(t, c.List(t.Context(), &receipts, client.InNamespace(ns)))
		if ns == "payments" {
			require.Len(t, receipts.Items, 1)
			require.True(t, api.ValidReceipt(&receipts.Items[0], plan))
		} else {
			require.Empty(t, receipts.Items)
		}
	}
}

func TestRunnerSelection(t *testing.T) {
	o := api.Object(api.Component)
	o.SetNamespace("payments")
	o.SetName("message")
	o.SetUID("uid")
	pod := func(name, ns string, phase core.PodPhase, offset int64) *core.Pod {
		return &core.Pod{ObjectMeta: metav1.ObjectMeta{
			Name: name, Namespace: ns, CreationTimestamp: metav1.NewTime(time.Unix(offset, 0)),
			OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(o, api.GroupVersion.WithKind(api.Component))},
			Labels:          map[string]string{"atmos.tools/component-uid": "uid"},
		}, Status: core.PodStatus{Phase: phase}}
	}
	c := fake.NewClientBuilder().WithObjects(o, pod("old", "payments", core.PodFailed, 1), pod("new", "payments", core.PodSucceeded, 2), pod("foreign", "other", core.PodRunning, 4)).Build()
	ctx := t.Context()
	cluster := Cluster{Client: c, Namespace: "payments"}
	selectRun := func(run, want string) {
		t.Helper()
		p, err := cluster.Runner(ctx, "message", run)
		require.NoError(t, err)
		require.Equal(t, want, p.Name)
	}
	selectRun("", "new")
	selectRun("old", "old")
	tied := pod("tie", "payments", core.PodFailed, 2)
	require.NoError(t, c.Create(ctx, tied))
	_, tieErr := cluster.Runner(ctx, "message", "")
	require.ErrorContains(t, tieErr, "--run from new, tie")
	selectRun("tie", "tie")
	require.NoError(t, c.Delete(ctx, tied))
	_, err := cluster.Runner(ctx, "message", "foreign")
	require.Error(t, err)
	fakeOwner := pod("fake", "payments", core.PodRunning, 3)
	fakeOwner.OwnerReferences[0].UID = "wrong"
	require.NoError(t, c.Create(ctx, fakeOwner))
	selectRun("", "new")
	for _, name := range []string{"live", "another"} {
		require.NoError(t, c.Create(ctx, pod(name, "payments", core.PodRunning, 4)))
		if name == "live" {
			selectRun("", "live")
		}
	}
	_, err = cluster.Runner(ctx, "message", "")
	require.ErrorContains(t, err, "--run from another, live")
	selectRun("another", "another")
}

func TestRunnerLogRequests(t *testing.T) {
	for _, tc := range []struct {
		name   string
		tail   *int64
		follow bool
	}{{"all", nil, false}, {"new lines", ptr.To(int64(0)), true}, {"last lines", ptr.To(int64(7)), false}} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "/api/v1/namespaces/payments/pods/run/log", r.URL.Path)
				q := r.URL.Query()
				assert.Equal(t, "runner", q.Get("container"))
				assert.Equal(t, tc.follow, q.Get("follow") == "true")
				assert.Equal(t, tc.tail != nil, q.Has("tailLines"))
				if tc.tail != nil {
					assert.Equal(t, strconv.FormatInt(*tc.tail, 10), q.Get("tailLines"))
				}
				_, _ = io.WriteString(w, "exact runner bytes\n")
			}))
			defer server.Close()
			c := Cluster{Namespace: "payments", Config: &rest.Config{Host: server.URL}}
			var out bytes.Buffer
			require.NoError(t, c.streamRunnerLogs(t.Context(), "run", tc.tail, tc.follow, &out))
			require.Equal(t, "exact runner bytes\n", out.String())
		})
	}
}

// Forward each copied line to the test before it cancels the watch.
type logCapture struct {
	bytes.Buffer
	lines chan string
}

func (out *logCapture) Write(p []byte) (int, error) {
	n, err := out.Buffer.Write(p)
	for _, line := range strings.SplitAfter(string(p), "\n") {
		if strings.HasSuffix(line, "\n") {
			out.lines <- line
		}
	}
	return n, err
}

func TestControllerLogsFollowConcurrentAndReplacementPods(t *testing.T) {
	deployment := &apps.Deployment{ObjectMeta: metav1.ObjectMeta{Name: api.OperatorName, Namespace: "payments", UID: "installation"}, Spec: apps.DeploymentSpec{Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": api.OperatorName}}}}
	rs := &apps.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Name: "rollout", Namespace: "payments", UID: "rs-1", OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(deployment, apps.SchemeGroupVersion.WithKind("Deployment"))}}}
	nextRS := rs.DeepCopy()
	nextRS.Name = "next"
	nextRS.UID = "rs-2"
	pod := func(name, ns string) *core.Pod {
		p := &core.Pod{
			TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Pod"}, ObjectMeta: metav1.ObjectMeta{
				Name: name, Namespace: ns, UID: types.UID(name), ResourceVersion: "22",
				OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(rs, apps.SchemeGroupVersion.WithKind("ReplicaSet"))},
			},
			Spec: core.PodSpec{Containers: []core.Container{{Name: "controller"}}}, Status: core.PodStatus{Phase: core.PodRunning, ContainerStatuses: []core.ContainerStatus{{Name: "controller", State: core.ContainerState{Running: &core.ContainerStateRunning{}}}}},
		}
		if name == "replacement" {
			p.OwnerReferences = []metav1.OwnerReference{*metav1.NewControllerRef(nextRS, apps.SchemeGroupVersion.WithKind("ReplicaSet"))}
		}
		return p
	}
	started := make(chan string, 6)
	closed := make(chan string, 6)
	replacement := make(chan struct{})
	finishFirst := make(chan struct{})
	forged := pod("forged", "payments")
	forged.OwnerReferences[0].UID = "somebody-else"
	runner := pod("runner", "payments")
	runner.OwnerReferences[0].Kind = api.Component
	unrelated := pod("unrelated", "payments")
	unrelated.OwnerReferences = nil
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path == "/api/v1/namespaces/payments/pods" {
			assert.Equal(t, "app=atmos-operator", q.Get("labelSelector"))
			w.Header().Set("Content-Type", "application/json")
			if q.Get("watch") != "true" {
				_ = json.NewEncoder(w).Encode(core.PodList{
					TypeMeta: metav1.TypeMeta{Kind: "PodList", APIVersion: "v1"}, ListMeta: metav1.ListMeta{ResourceVersion: "21"},
					Items: []core.Pod{*pod("first", "payments"), *pod("second", "payments"), *pod("other", "neighbor"), *forged, *runner, *unrelated},
				})
				return
			}
			assert.Equal(t, "21", q.Get("resourceVersion"))
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
				return
			case <-replacement:
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"type": "ADDED", "object": pod("replacement", "payments")})
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		assert.True(t, strings.HasPrefix(r.URL.Path, "/api/v1/namespaces/payments/pods/"))
		name := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/namespaces/payments/pods/"), "/log")
		assert.Equal(t, "controller", q.Get("container"))
		assert.Equal(t, "0", q.Get("tailLines"))
		assert.Equal(t, "true", q.Get("follow"))
		_, _ = fmt.Fprintf(w, "line from %s\n", name)
		w.(http.Flusher).Flush()
		started <- name
		defer func() { closed <- name }()
		if name == "first" {
			select {
			case <-finishFirst:
			case <-r.Context().Done():
			}
			return
		}
		<-r.Context().Done()
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	c := Cluster{Namespace: "payments", Config: &rest.Config{Host: server.URL}, Client: fake.NewClientBuilder().WithObjects(deployment, rs, nextRS).Build()}
	out := logCapture{lines: make(chan string, 8)}
	done := make(chan error, 1)
	go func() { done <- c.Logs(ctx, ptr.To(int64(0)), true, &out) }()
	next := func(ch <-chan string) string {
		t.Helper()
		select {
		case s := <-ch:
			return s
		case <-ctx.Done():
			t.Fatal(ctx.Err())
			return ""
		}
	}
	require.ElementsMatch(t, []string{"first", "second"}, []string{next(started), next(started)})
	require.ElementsMatch(t, []string{"[payments/first/controller] line from first\n", "[payments/second/controller] line from second\n"}, []string{next(out.lines), next(out.lines)})
	close(finishFirst)
	require.Equal(t, "first", next(closed))
	close(replacement)
	require.Equal(t, "replacement", next(started))
	require.Equal(t, "[payments/replacement/controller] line from replacement\n", next(out.lines))
	cancel()
	select {
	case err := <-done:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(5 * time.Second):
		t.Fatal("log watch did not stop after cancellation")
	}
	for _, name := range []string{"first", "second", "replacement"} {
		require.Contains(t, out.String(), "[payments/"+name+"/controller] line from "+name)
	}
	require.NotContains(t, out.String(), "neighbor")
	require.NotContains(t, out.String(), "forged")
}

func TestControllerLogSnapshotAndAuthorization(t *testing.T) {
	deployment := &apps.Deployment{ObjectMeta: metav1.ObjectMeta{Name: api.OperatorName, Namespace: "payments", UID: "deployment"}, Spec: apps.DeploymentSpec{Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": api.OperatorName}}}}
	rs := &apps.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Name: "rollout", Namespace: "payments", UID: "set", OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(deployment, apps.SchemeGroupVersion.WithKind("Deployment"))}}}
	pod := core.Pod{ObjectMeta: metav1.ObjectMeta{Name: "operator", Namespace: "payments", UID: "pod", OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(rs, apps.SchemeGroupVersion.WithKind("ReplicaSet"))}}, Spec: core.PodSpec{Containers: []core.Container{{Name: "controller"}, {Name: "sidecar"}}}, Status: core.PodStatus{ContainerStatuses: []core.ContainerStatus{{Name: "controller", State: core.ContainerState{Running: &core.ContainerStateRunning{}}}}}}
	for _, tc := range []struct {
		name string
		tail *int64
		deny bool
	}{{"omitted", nil, false}, {"zero", ptr.To(int64(0)), false}, {"recent", ptr.To(int64(9)), false}, {"RBAC", nil, true}} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/v1/namespaces/payments/pods" {
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(core.PodList{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "PodList"}, Items: []core.Pod{pod}})
					return
				}
				assert.Equal(t, "/api/v1/namespaces/payments/pods/operator/log", r.URL.Path)
				q := r.URL.Query()
				assert.Equal(t, "controller", q.Get("container"))
				assert.False(t, q.Has("follow"))
				assert.Equal(t, tc.tail != nil, q.Has("tailLines"))
				if tc.tail != nil {
					assert.Equal(t, strconv.FormatInt(*tc.tail, 10), q.Get("tailLines"))
				}
				if tc.deny {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusForbidden)
					_, _ = io.WriteString(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Forbidden","message":"pods/log denied","code":403}`)
					return
				}
				_, _ = io.WriteString(w, "reconciled\n")
			}))
			defer server.Close()
			c := Cluster{Namespace: "payments", Client: fake.NewClientBuilder().WithObjects(deployment, rs).Build(), Config: &rest.Config{Host: server.URL}}
			var out bytes.Buffer
			err := c.Logs(t.Context(), tc.tail, false, &out)
			if tc.deny {
				require.ErrorContains(t, err, "pods/log denied")
				return
			}
			require.NoError(t, err)
			require.Equal(t, "[payments/operator/controller] reconciled\n", out.String())
		})
	}
}

func TestControllerStreamRelistsExpiredVersionAndFollowsRestarts(t *testing.T) {
	for _, oldEnds := range []bool{false, true} {
		t.Run(fmt.Sprintf("old stream finished %t", oldEnds), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			var lists, logRequests atomic.Int32
			oldStarted, newStarted := make(chan struct{}), make(chan struct{})
			pod := core.Pod{
				TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Pod"}, ObjectMeta: metav1.ObjectMeta{Name: "controller", Namespace: "team", UID: "pod-uid", ResourceVersion: "4"},
				Status: core.PodStatus{ContainerStatuses: []core.ContainerStatus{{Name: "controller", ContainerID: "containerd://first", State: core.ContainerState{Running: &core.ContainerStateRunning{}}}}},
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				q := r.URL.Query()
				switch {
				case strings.HasSuffix(r.URL.Path, "/log"):
					_, _ = fmt.Fprintln(w, "controller log")
					w.(http.Flusher).Flush()
					switch logRequests.Add(1) {
					case 1:
						close(oldStarted)
						if oldEnds {
							return
						}
					case 2:
						close(newStarted)
					default:
						t.Error("duplicate log request")
					}
					<-r.Context().Done()
				case q.Get("watch") != "true":
					version := lists.Add(1)
					assert.NoError(t, json.NewEncoder(w).Encode(core.PodList{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "PodList"}, ListMeta: metav1.ListMeta{ResourceVersion: strconv.Itoa(int(version))}, Items: []core.Pod{pod}}))
				case q.Get("resourceVersion") == "1":
					w.WriteHeader(http.StatusGone)
					_ = json.NewEncoder(w).Encode(metav1.Status{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Status"}, Status: metav1.StatusFailure, Code: http.StatusGone, Reason: metav1.StatusReasonExpired})
				default:
					select {
					case <-oldStarted:
					case <-r.Context().Done():
						return
					}
					restarted := pod.DeepCopy()
					restarted.Status.ContainerStatuses[0].ContainerID = "containerd://second"
					restarted.Status.ContainerStatuses[0].RestartCount++
					for _, version := range []string{"5", "6"} {
						restarted.ResourceVersion = version
						_ = json.NewEncoder(w).Encode(map[string]any{"type": "MODIFIED", "object": restarted})
						w.(http.Flusher).Flush()
					}
					<-r.Context().Done()
				}
			}))
			defer server.Close()
			coreClient, err := typedcore.NewForConfig(&rest.Config{Host: server.URL})
			require.NoError(t, err)
			done := make(chan error, 1)
			go func() {
				done <- podlogs.Stream(ctx, coreClient.Pods("team"), podlogs.Selection{Containers: func(context.Context, *core.Pod) ([]string, error) { return []string{"controller"}, nil }}, podlogs.Options{Follow: true}, io.Discard)
			}()
			select {
			case <-newStarted:
			case <-ctx.Done():
				t.Fatal("restart was not streamed after the expired watch")
			}
			cancel()
			select {
			case err := <-done:
				require.ErrorIs(t, err, context.Canceled)
			case <-time.After(time.Second):
				t.Fatal("follow did not exit")
			}
			require.EqualValues(t, 2, lists.Load())
			require.EqualValues(t, 2, logRequests.Load())
		})
	}
}

func TestPreviewArgumentsAndHumanOutput(t *testing.T) {
	c := Cluster{}
	for _, n := range []int{0, 1, 2, 3, 5} {
		require.ErrorIs(t, c.PreviewComponent(t.Context(), io.Discard, make([]string, n), PreviewOptions{}), errUtils.ErrInvalidArguments)
	}
	plan := "Terraform will perform the following actions:\n\n  # demo will be created\nPlan: 1 to add.\n\nChanges to Outputs:\n  + secret = (sensitive value)"
	require.Equal(t, plan, readablePlan("Initializing\n"+plan+"\n▶ Completed demo\nReviewed plan ID: test\nUploaded archive\n", "test"))
	require.Equal(t, "kubernetes/change", readablePlan("kubernetes/change\nReviewed plan ID: test\n", "test"))
}

func TestApproveRejectsPlanForPreviousBranchRevision(t *testing.T) {
	old := strings.Repeat("a", 40)
	current := strings.Repeat("b", 40)
	plan := "plan-" + strings.Repeat("c", 64)
	obj := api.Object(api.Component)
	obj.SetName("message")
	obj.SetNamespace("payments")
	obj.SetGeneration(2)
	obj.Object[api.SpecField] = map[string]any{"repositoryRef": map[string]any{"name": "source"}}
	obj.Object["status"] = map[string]any{"runReason": "PendingApproval", "finishedGeneration": int64(2), "finishedRevision": old, "plan": plan}
	repo := api.Object(api.Repository)
	repo.SetName("source")
	repo.SetNamespace("payments")
	repo.Object[api.SpecField] = map[string]any{"interval": "1m"}
	repo.Object["status"] = map[string]any{"resolvedRevision": current, "lastPollTime": time.Now().UTC().Format(time.RFC3339)}
	cluster := Cluster{Client: fake.NewClientBuilder().WithObjects(obj, repo).Build(), Namespace: "payments"}
	require.ErrorIs(t, cluster.Approve(t.Context(), "message", ""), errUtils.ErrOperatorPendingPlan)
	stored := api.Object(api.Component)
	require.NoError(t, cluster.Client.Get(t.Context(), client.ObjectKeyFromObject(obj), stored))
	spec, err := api.Field[api.ComponentSpec](stored, api.SpecField)
	require.NoError(t, err)
	require.Empty(t, spec.ApprovePlan)
}

func TestPreviewReplacementIsNeverConsumedOrDeleted(t *testing.T) {
	c := fake.NewClientBuilder().WithInterceptorFuncs(interceptor.Funcs{
		Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			obj.SetName("preview")
			obj.SetUID("created")
			replacement := obj.DeepCopyObject().(client.Object)
			replacement.SetUID("replacement")
			return c.Create(ctx, replacement, opts...)
		},
		Delete: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.DeleteOption) error {
			options := (&client.DeleteOptions{}).ApplyOptions(opts)
			require.NotNil(t, options.Preconditions)
			require.EqualValues(t, "created", *options.Preconditions.UID)
			return nil
		},
	}).Build()
	cluster := Cluster{Client: c, Namespace: "team"}
	err := cluster.Preview(t.Context(), io.Discard, []string{"source", strings.Repeat("a", 40), "prod", "message"}, "planner")
	require.ErrorIs(t, err, errUtils.ErrOperatorPreviewFailed)
	require.ErrorContains(t, err, "was replaced")
	var receipts core.ConfigMapList
	require.NoError(t, c.List(t.Context(), &receipts))
	require.Empty(t, receipts.Items)
}

// Capture the client deadline before net/http crosses the server boundary.
type previewLogTransport struct {
	http.RoundTripper
	deadline time.Time
}

func (rt *previewLogTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	rt.deadline, _ = req.Context().Deadline()
	return rt.RoundTripper.RoundTrip(req)
}

func TestPreviewReportsRunnerAndSummaryFailuresTogether(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "runner logs forbidden", http.StatusForbidden)
	}))
	defer server.Close()
	c := fake.NewClientBuilder().WithInterceptorFuncs(interceptor.Funcs{
		Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			preview := obj.(*unstructured.Unstructured)
			preview.SetUID("created")
			preview.SetGeneration(1)
			preview.Object["status"] = map[string]any{"finishedGeneration": int64(1), "finishedRun": "runner", "runReason": "RunnerFailed"}
			return c.Create(ctx, preview, opts...)
		},
	}).Build()
	transport := &previewLogTransport{RoundTripper: server.Client().Transport}
	started := time.Now()
	cluster := Cluster{Client: c, Config: &rest.Config{Host: server.URL, Transport: transport}, Namespace: "team"}
	err := cluster.PreviewComponent(t.Context(), io.Discard, []string{"source", strings.Repeat("b", 40), "demo", "message"}, PreviewOptions{SummaryFile: filepath.Join(t.TempDir(), "plan.md")})
	require.ErrorIs(t, err, errUtils.ErrOperatorPreviewFailed)
	require.True(t, apierrors.IsForbidden(err))
	require.False(t, transport.deadline.IsZero())
	require.False(t, transport.deadline.Before(started))
	require.False(t, transport.deadline.After(time.Now().Add(previewLogTimeout)))
}
