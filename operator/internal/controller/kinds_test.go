package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/operator/internal/api"
	nativehelm "github.com/cloudposse/atmos/pkg/component/helm"
	// Register the same native handlers imported by the Atmos executable.
	_ "github.com/cloudposse/atmos/cmd/aws/cloudformation"
	_ "github.com/cloudposse/atmos/cmd/helm"
	_ "github.com/cloudposse/atmos/cmd/helmfile"
	_ "github.com/cloudposse/atmos/cmd/kubernetes"
)

type nativeTestCommands struct {
	kind, manifest, diff, provision string
	mutations                       [][]string
	disabled                        map[string]bool
	describeDisabled                bool
	listCalls                       int
}

func (c *nativeTestCommands) run(_ context.Context, stdout io.Writer, _ []string, name string, args ...string) error {
	if name != "atmos" {
		return fmt.Errorf("%w: unexpected executable %s", errUtils.ErrInvalidConfig, name)
	}
	if args[0] == "describe" {
		_, err := fmt.Fprintf(stdout, `{"dev":{"components":{%q:{"app":{"metadata":{"enabled":%t},"provision":%s}}}}}`, c.kind, !c.describeDisabled, c.provision)
		return err
	}
	if args[0] == "list" {
		c.listCalls++
		_, err := fmt.Fprintf(stdout, `[{"component":"app","kind":%q,"stack":"dev"}]`, c.kind)
		return err
	}
	kindWords := strings.Split(c.kind, "/")
	verb := args[len(kindWords)]
	if c.kind == "helm" {
		index := slices.Index(args, "--"+nativehelm.OperationResultFileFlag)
		if index < 0 || index != len(args)-2 {
			return fmt.Errorf("%w: missing Helm result path", errUtils.ErrInvalidConfig)
		}
		outcome := nativehelm.OperationCompleted
		if c.disabled[verb] {
			outcome = nativehelm.OperationSkipped
		}
		if err := os.WriteFile(args[index+1], []byte(outcome), privateFileMode); err != nil || c.disabled[verb] {
			return err
		}
		args = args[:index]
	}
	switch verb {
	case "plan", "diff":
		if c.kind == "helm" {
			if err := os.WriteFile(args[len(args)-1], []byte(sha256Hex([]byte(c.manifest))), privateFileMode); err != nil {
				return err
			}
		}
		_, err := io.WriteString(stdout, c.diff)
		return err
	case "render", "template":
		if c.kind == "helmfile" {
			_, err := io.WriteString(stdout, c.manifest)
			return err
		}
		return os.WriteFile(args[len(args)-1], []byte(c.manifest), privateFileMode)
	default:
		c.mutations = append(c.mutations, args)
		return nil
	}
}

func newNativeTestRunner(t *testing.T, kind string) (*runner, *nativeTestCommands) {
	t.Helper()
	commands := &nativeTestCommands{kind: kind, manifest: "desired", diff: "diff", provision: "{}"}
	r := &runner{
		terminationPath: filepath.Join(t.TempDir(), "result"), client: fake.NewClientBuilder().Build(),
		namespace: "tenant", spec: api.ComponentSpec{Kind: kind, Component: "app", Stack: "dev"}, repository: "repo", tree: "tree", command: commands.run,
		previewCommand: func(ctx context.Context, out, _ io.Writer, args ...string) error {
			return commands.run(ctx, out, nil, "atmos", args...)
		},
	}
	return r, commands
}

func nativeTestResult(t *testing.T, r *runner) runResult {
	t.Helper()
	body, err := os.ReadFile(r.terminationPath)
	require.NoError(t, err)
	var result runResult
	require.NoError(t, json.Unmarshal(body, &result))
	return result
}

func TestNativeReviewedDelivery(t *testing.T) {
	for _, kind := range []string{"kubernetes", "helm", "helmfile"} {
		t.Run(kind, func(t *testing.T) {
			r, cmd := newNativeTestRunner(t, kind)
			r.spec.PlanOnly = true
			require.NoError(t, r.runNative(t.Context(), false))
			preview := nativeTestResult(t, r)
			require.Equal(t, "PendingApproval", preview.Reason)
			require.Regexp(t, "^plan-[a-f0-9]{64}$", preview.Plan)
			require.Empty(t, cmd.mutations)

			r.spec.PlanOnly = false
			r.spec.ApprovePlan = "reviewed"
			r.spec.PlanfileStore = "terraform-only"
			require.NoError(t, r.runNative(t.Context(), false))
			require.Equal(t, "PlanMismatch", nativeTestResult(t, r).Reason)
			receipt := &core.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: r.namespace, Name: api.ReceiptName(preview.Plan)}, Immutable: ptr.To(true), Data: map[string]string{"plan": preview.Plan}}
			require.NoError(t, r.client.Create(t.Context(), receipt))

			// A redacted Secret may have the same textual diff but a new value.
			cmd.manifest = "changed desired"
			require.NoError(t, r.runNative(t.Context(), false))
			require.Equal(t, "PlanMismatch", nativeTestResult(t, r).Reason)
			cmd.manifest = "desired"
			cmd.diff = "changed live baseline"
			require.NoError(t, r.runNative(t.Context(), false))
			require.Equal(t, "PlanMismatch", nativeTestResult(t, r).Reason)
			require.Empty(t, cmd.mutations)

			cmd.diff = "diff"
			require.NoError(t, r.runNative(t.Context(), false))
			require.Equal(t, reasonApplied, nativeTestResult(t, r).Reason)
			require.Len(t, cmd.mutations, 1)
			verb := "deploy"
			if kind == "helmfile" {
				verb = "apply"
			}
			want := []string{kind, verb, "--stack=dev", "app"}
			if kind == "helm" {
				want = append(want, "--require-review-digest", sha256Hex([]byte(cmd.manifest)))
			}
			require.Equal(t, want, cmd.mutations[0])
			require.NoError(t, r.runNative(t.Context(), true))
			require.Equal(t, "Destroyed", nativeTestResult(t, r).Reason)
		})
	}
}

func TestNativeAutoOnlyKinds(t *testing.T) {
	for _, tc := range []struct{ kind, apply, destroy string }{
		{"packer", "build", ""}, {"ansible", "playbook", ""}, {"container", "up", "down"}, {"emulator", "up", "down"}, {"aws/cloudformation", "deploy", "destroy"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			r, cmd := newNativeTestRunner(t, tc.kind)
			for _, approval := range []string{"", "reviewed", "plan-" + strings.Repeat("0", 64)} {
				r.spec.ApprovePlan = approval
				require.ErrorIs(t, r.runNative(t.Context(), false), errUtils.ErrProviderNotSupported)
			}
			r.spec.ApprovePlan = "auto"
			r.spec.PlanOnly = true
			require.ErrorIs(t, r.runNative(t.Context(), false), errUtils.ErrProviderNotSupported)
			r.spec.PlanOnly = false
			r.spec.Destroy = true
			if tc.destroy == "" {
				require.ErrorIs(t, r.runNative(t.Context(), false), errUtils.ErrProviderNotSupported)
				require.ErrorIs(t, r.runNative(t.Context(), true), errUtils.ErrProviderNotSupported)
				r.spec.Destroy = false
			}
			require.Empty(t, cmd.mutations)
			require.NoError(t, r.runNative(t.Context(), false))
			path := strings.Split(tc.kind, "/")
			require.Equal(t, append(path, tc.apply, "--stack=dev", "app"), cmd.mutations[0])
			require.Equal(t, reasonApplied, nativeTestResult(t, r).Reason)
			if tc.destroy != "" {
				require.NoError(t, r.runNative(t.Context(), true))
				want := append(strings.Split(tc.kind, "/"), tc.destroy, "--stack=dev", "app")
				if tc.kind == "aws/cloudformation" {
					want = append(want, "--auto-approve")
				}
				require.Equal(t, want, cmd.mutations[1])
			}
		})
	}
}

func TestNativeDisabledHelm(t *testing.T) {
	r, cmd := newNativeTestRunner(t, "helm")
	r.spec.ApprovePlan = "auto"
	require.NoError(t, r.runNative(t.Context(), false))
	require.Equal(t, reasonApplied, nativeTestResult(t, r).Reason)
	require.Equal(t, [][]string{{"helm", "deploy", "--stack=dev", "app"}}, cmd.mutations)
	cmd.mutations = nil
	cmd.disabled = map[string]bool{"plan": true, "deploy": true, "destroy": true}

	require.NoError(t, r.runNative(t.Context(), false))
	require.Equal(t, runResult{Reason: api.ReasonSkipped}, nativeTestResult(t, r))
	r.spec.PlanOnly = true
	require.NoError(t, r.runNative(t.Context(), false))
	require.Equal(t, runResult{Reason: api.ReasonSkipped}, nativeTestResult(t, r))
	r.spec.PlanOnly = false
	require.ErrorIs(t, r.runNative(t.Context(), true), errUtils.ErrNodeSkipped)
	require.Empty(t, cmd.mutations)

	// The executor can resolve a different enabled state between plan and apply.
	cmd.disabled["plan"] = false
	r.spec.ApprovePlan = ""
	require.NoError(t, r.runNative(t.Context(), false))
	r.spec.ApprovePlan = nativeTestResult(t, r).Plan
	require.NoError(t, r.runNative(t.Context(), false))
	require.Equal(t, runResult{Reason: api.ReasonSkipped}, nativeTestResult(t, r))
	require.Empty(t, cmd.mutations)
}

func TestNativeHelmRequiresOperationResult(t *testing.T) {
	r, _ := newNativeTestRunner(t, "helm")
	err := r.helmOperation(func(string) error { return nil })
	require.ErrorIs(t, err, os.ErrNotExist)
	require.ErrorIs(t, err, errUtils.ErrHelmReleaseOperation)
	require.ErrorIs(t, r.helmOperation(func(path string) error {
		return os.WriteFile(path, []byte("unknown"), privateFileMode)
	}), errUtils.ErrHelmReleaseOperation)
}

func TestDisabledHelmSkipsBeforeGraphResolution(t *testing.T) {
	r, cmd := newNativeTestRunner(t, "helm")
	r.spec.ApprovePlan = "auto"
	cmd.describeDisabled = true
	require.NoError(t, r.reconcileKind(t.Context(), false))
	require.Equal(t, runResult{Reason: api.ReasonSkipped}, nativeTestResult(t, r))
	require.ErrorIs(t, r.reconcileKind(t.Context(), true), errUtils.ErrNodeSkipped)
	require.Zero(t, cmd.listCalls)
	require.Empty(t, cmd.mutations)
}

func TestNativeRejectsExternalDeliveryTargets(t *testing.T) {
	for _, kind := range []string{"kubernetes", "helm", "aws/cloudformation"} {
		r, cmd := newNativeTestRunner(t, kind)
		r.spec.ApprovePlan = "auto"
		cmd.provision = `{"default":"delivery","targets":{"delivery":{"kind":"git"}}}`
		require.ErrorIs(t, r.runNative(t.Context(), false), errUtils.ErrProviderNotSupported)
		require.ErrorIs(t, r.runNative(t.Context(), true), errUtils.ErrProviderNotSupported)
		require.Empty(t, cmd.mutations)
	}
}

func TestNativeExplicitPlanAndFailedDeploy(t *testing.T) {
	r, cmd := newNativeTestRunner(t, "helm")
	require.NoError(t, r.runNative(t.Context(), false))
	plan := nativeTestResult(t, r).Plan
	r.spec.ApprovePlan = plan
	fail := fmt.Errorf("native deploy: %w", errUtils.ErrInvalidConfig)
	r.command = func(ctx context.Context, out io.Writer, env []string, name string, args ...string) error {
		if args[0] == "helm" && args[1] == "deploy" {
			return fail
		}
		return cmd.run(ctx, out, env, name, args...)
	}
	require.ErrorIs(t, r.runNative(t.Context(), false), fail)
	require.True(t, nativeTestResult(t, r).DeployStarted)
}

func TestNativeRejectsInvalidInputs(t *testing.T) {
	for _, spec := range []api.ComponentSpec{
		{Kind: "other", Stack: "dev", Component: "app"},
		{Kind: "helm", Stack: "dev", Component: "--all"},
		{Kind: "kubernetes", Stack: "dev", Component: "app", Outputs: &api.Reference{Name: "secret"}},
	} {
		require.Error(t, validateNative(&spec))
	}
}
