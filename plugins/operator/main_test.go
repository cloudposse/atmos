package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	gogit "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
	"k8s.io/client-go/tools/remotecommand"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/cloudposse/atmos/operator"
	pluginv1 "github.com/cloudposse/atmos/sdk/proto/atmos/plugin/v1"
)

func operatorCommand(directory string, environment map[string]string, interactive bool) *cobra.Command {
	return operatorCommands(directory, environment, interactive, operatorCluster, &operatorSettings{})
}

type captureStream struct {
	grpc.ServerStreamingServer[pluginv1.CommandEvent]
	stdout, stderr bytes.Buffer
	exit           *pluginv1.CommandExit
}

func (*captureStream) Context() context.Context { return context.Background() }

func (s *captureStream) Send(event *pluginv1.CommandEvent) error {
	if s.exit != nil {
		return errors.New("event after exit")
	}
	if len(event.GetStdout()) > 64<<10 || len(event.GetStderr()) > 64<<10 {
		return errors.New("oversized stream event")
	}
	s.stdout.Write(event.GetStdout())
	s.stderr.Write(event.GetStderr())
	s.exit = event.GetExit()
	return nil
}

func TestInstalledCommandContract(t *testing.T) {
	if description().GetPluginVersion() != operator.Version {
		t.Fatal("controller and plugin versions differ")
	}
	for _, tc := range []struct {
		name   string
		args   []string
		code   uint32
		output string
	}{
		{"plan help", []string{"plan", "--help"}, 0, "REPOSITORY REVISION STACK COMPONENT"},
		{"ambiguous plan", []string{"plan", "repo", "revision", "stack"}, 1, "supply NAME or"},
		{"registered plan with kind", []string{"plan", "message", "--kind", "terraform"}, 1, "--kind requires"},
		{"registered plan with summary", []string{"plan", "message", "--summary-file", "other"}, 1, "--summary-file requires"},
		{"registered plan with account", []string{"plan", "message", "--service-account", "other"}, 1, "--service-account requires"},
		{"negative tail", []string{"logs", "--tail=-1"}, 1, "--tail must be nonnegative"},
		{"exec delimiter", []string{"exec", "message", "date"}, 1, "TARGET -- COMMAND"},
		{"empty exec", []string{"exec", "message", "--"}, 1, "TARGET -- COMMAND"},
		{"help", []string{"install", "--help"}, 0, operator.Image},
		{"comparison error", []string{"install", "--diff", "--kubeconfig", t.TempDir() + "/missing"}, 2, "missing"},
		{"usage error", []string{"delete"}, 1, "accepts 1 arg"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stream captureStream
			err := (&commands{}).Run(&pluginv1.CommandRequest{Name: "operator", Arguments: tc.args}, &stream)
			if err != nil || stream.exit == nil || stream.exit.Code != tc.code {
				t.Fatalf("exit %v, error %v", stream.exit, err)
			}
			output := &stream.stdout
			if tc.code != 0 {
				output = &stream.stderr
			}
			if !bytes.Contains(output.Bytes(), []byte(tc.output)) {
				t.Fatalf("unexpected output %q", output.String())
			}
		})
	}
}

func TestCallerKubeconfigAndSummaryPaths(t *testing.T) {
	dir := t.TempDir()
	absolute := filepath.Join(dir, "other")
	rules := loadingRules(dir, "override", "base"+string(os.PathListSeparator)+absolute+string(os.PathListSeparator)+"base")
	if rules.ExplicitPath != filepath.Join(dir, "override") || !slices.Equal(rules.Precedence, []string{filepath.Join(dir, "base"), absolute}) {
		t.Fatalf("kubeconfig selection: explicit %q precedence %v", rules.ExplicitPath, rules.Precedence)
	}
	group := operatorCommand(dir, map[string]string{"GITHUB_STEP_SUMMARY": "plan.md"}, false)
	preview, _, err := group.Find([]string{"plan"})
	if err != nil || callerPath(dir, preview.Flags().Lookup("summary-file").DefValue) != filepath.Join(dir, "plan.md") {
		t.Fatalf("plan summary flag: %v", err)
	}
	if group.PersistentFlags().Lookup("summary-file") != nil {
		t.Fatal("only plan writes a summary")
	}
}

func TestOperatorActionsUseSelectedNamespaceAndPreserveApproval(t *testing.T) {
	makeComponent := func(ns string) *unstructured.Unstructured {
		o := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "atmos.tools/v1alpha1", "kind": "AtmosComponent", "spec": map[string]any{"approvePlan": "reviewed"}}}
		o.SetNamespace(ns)
		o.SetName("message")
		return o
	}
	for _, verb := range []string{"reconcile", "plan"} {
		c := fake.NewClientBuilder().WithObjects(makeComponent("payments"), makeComponent("other")).Build()
		cmd := operatorCommands(t.TempDir(), nil, false, func(_ string, settings *operatorSettings, _ map[string]string) (operator.Cluster, error) {
			require.Equal(t, "payments", settings.namespace)
			require.Equal(t, "test", settings.context)
			return operator.Cluster{Client: c, Namespace: settings.namespace}, nil
		}, &operatorSettings{})
		cmd.SetArgs([]string{verb, "message", "-n", "payments", "--context", "test"})
		require.NoError(t, cmd.Execute())
		for _, ns := range []string{"payments", "other"} {
			o := makeComponent(ns)
			require.NoError(t, c.Get(t.Context(), client.ObjectKeyFromObject(o), o))
			spec := o.Object["spec"].(map[string]any)
			if ns == "payments" {
				require.NotEmpty(t, spec["reconcileRequest"])
				if verb == "plan" {
					require.Equal(t, "", spec["approvePlan"])
					continue
				}
			} else {
				require.NotContains(t, spec, "reconcileRequest")
			}
			require.Equal(t, "reviewed", spec["approvePlan"])
		}
	}
}

func TestExecPreservesRemoteArgvAndAuthorization(t *testing.T) {
	argv := []string{"printenv", "two words", "--namespace", "other", ";", "$HOME"}
	for _, tty := range []bool{false, true} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, "POST", r.Method)
			assert.Equal(t, "/api/v1/namespaces/payments/pods/live/exec", r.URL.Path)
			q := r.URL.Query()
			assert.Equal(t, argv, q["command"])
			assert.Equal(t, "runner", q.Get("container"))
			assert.Equal(t, tty, q.Get("tty") == "true")
			assert.Equal(t, tty, q.Get("stdin") == "true")
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Forbidden","message":"pods/exec denied","code":403}`)
		}))
		cluster := operator.Cluster{Namespace: "payments", Config: &rest.Config{Host: server.URL}}
		streams := remotecommand.StreamOptions{Stdout: io.Discard, Stderr: io.Discard}
		if tty {
			streams.Tty = true
			streams.Stderr = nil
			streams.Stdin = strings.NewReader("")
		}
		p := &core.Pod{ObjectMeta: metav1.ObjectMeta{Name: "live"}, Status: core.PodStatus{Phase: core.PodRunning}}
		err := runnerExec(t.Context(), cluster, p, argv, streams)
		server.Close()
		require.ErrorContains(t, err, "pods/exec denied")
		p.Status.Phase = core.PodSucceeded
		require.ErrorContains(t, runnerExec(t.Context(), cluster, p, argv, streams), "exec requires a live runner")
	}
}

func TestCallerIdentityUsesAtmosCredentialProvider(t *testing.T) {
	for _, provider := range []string{"aws eks token", "azure aks token", "gcp gke token"} {
		e := &clientcmdapi.ExecConfig{Command: "atmos", Args: append(strings.Fields(provider), "--identity", "first", "--identity=second"), Env: []clientcmdapi.ExecEnvVar{{Name: "ATMOS_IDENTITY", Value: "first"}}}
		require.NoError(t, bindCallerIdentity(&rest.Config{ExecProvider: e}, "reader", "/project", "payments"))
		require.Equal(t, append(strings.Fields(provider), "--identity=reader"), e.Args)
		require.Equal(t, []clientcmdapi.ExecEnvVar{{Name: "ATMOS_IDENTITY", Value: "reader"}, {Name: "ATMOS_CHDIR", Value: "/project"}, {Name: "ATMOS_PROFILE", Value: "payments"}}, e.Env)
	}
	for _, rc := range []*rest.Config{{}, {ExecProvider: &clientcmdapi.ExecConfig{Command: "aws", Args: []string{"eks", "get-token"}}}, {BearerToken: "static", ExecProvider: &clientcmdapi.ExecConfig{Command: "atmos", Args: strings.Fields("aws eks token")}}} {
		require.ErrorContains(t, bindCallerIdentity(rc, "reader", "", ""), "exec-credential kubeconfig")
	}
}

func TestPartialRevisionAndExecInputs(t *testing.T) {
	for _, tc := range []struct {
		name               string
		args, want, inputs []string
	}{
		{"partial", []string{"plan", "source", "sha"}, []string{"source", "sha", "prod", "subnet"}, []string{"prod", "subnet"}},
		{"registered", []string{"plan"}, []string{"subnet"}, []string{"Registered component", "subnet"}},
		{"revision", []string{"plan", "--kind", "helm"}, []string{"source", "sha", "prod", "subnet"}, []string{"source", "sha", "prod", "subnet"}},
		{"remote argv", []string{"exec", "--", "printf", "two words", "--namespace"}, []string{"subnet", "printf", "two words", "--namespace"}, []string{"subnet"}},
		{"executable", []string{"exec", "subnet", "--"}, []string{"subnet", "uptime"}, []string{"uptime"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := operator.Cluster{Namespace: "payments", Client: fake.NewClientBuilder().Build()}
			root := operatorCommand("", nil, true)
			cmd, _, err := root.Find(tc.args[:1])
			require.NoError(t, err)
			require.NoError(t, cmd.ParseFlags(tc.args[1:]))
			args := cmd.Flags().Args()
			require.True(t, missingInputs(cmd, args))
			var requested int
			got, err := completeInputs(cmd, args, c, func(_ string, _ []string) (string, error) {
				require.Less(t, requested, len(tc.inputs))
				result := tc.inputs[requested]
				requested++
				return result, nil
			})
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
			require.Len(t, tc.inputs, requested)
		})
	}
	for _, verb := range []string{"logs", "get", "install", "uninstall"} {
		require.False(t, missingInputs(&cobra.Command{Use: verb}, nil))
	}
}

func TestSelectedKubeconfigCannotFallBackWhenMissing(t *testing.T) {
	dir := t.TempDir()
	_, err := operatorCluster(dir, &operatorSettings{}, map[string]string{"KUBECONFIG": filepath.Join(dir, "missing")})
	require.ErrorIs(t, err, clientcmd.ErrEmptyConfig)
}

func TestReconciliationEventsPreserveSourceAndOutcome(t *testing.T) {
	var out bytes.Buffer
	w := reconciliationEvents{out: &out}
	lines := []string{"[team/pod/controller] starting\n", "[team/pod/controller] {\"msg\":\"Reconciled\",\"kind\":\"AtmosComponent\",\"name\":\"message\",\"reason\":\"Applied\",\"revision\":\"aabbcc\"}\n"}
	for _, line := range lines {
		n, err := io.WriteString(w, line)
		require.NoError(t, err)
		require.Equal(t, len(line), n)
	}
	require.Equal(t, "[team/pod/controller] AtmosComponent/message  Applied\n", out.String())
}

func TestRevisionPreviewUsesCallerCheckout(t *testing.T) {
	dir := t.TempDir()
	repo, err := gogit.PlainInit(dir, false)
	require.NoError(t, err)
	tree, err := repo.Worktree()
	require.NoError(t, err)
	head, err := tree.Commit("fixture", &gogit.CommitOptions{AllowEmptyCommits: true, Author: &object.Signature{Name: "demo", Email: "demo@example.test"}})
	require.NoError(t, err)
	subdir := filepath.Join(dir, "stacks")
	require.NoError(t, os.Mkdir(subdir, 0o700))
	got, err := previewRevision(subdir, "HEAD")
	require.NoError(t, err)
	require.Equal(t, head.String(), got)
	got, err = previewRevision(t.TempDir(), head.String())
	require.NoError(t, err)
	require.Equal(t, head.String(), got)
	_, err = previewRevision(t.TempDir(), "HEAD")
	require.ErrorContains(t, err, "caller checkout")
}
