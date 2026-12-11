package controller

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/spf13/viper"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/operator/internal/api"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/perf"
)

const (
	terminationLog         = "/dev/termination-log"
	maxSummaryBytes        = 3000
	privateFileMode        = 0o600
	privateDirMode         = 0o700
	terraformArgsSeparator = "--"
)

func fingerprint(raw []byte, url, tree string, s *api.ComponentSpec) (string, *api.PlanSummary, error) {
	// UseNumber preserves arbitrary-precision Terraform values while Marshal sorts map keys.
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var doc map[string]any
	if err := decoder.Decode(&doc); err != nil {
		return "", nil, err
	}
	delete(doc, "timestamp")
	identity, err := json.Marshal([]any{url, tree, []string{s.Component, "-s", s.Stack}, doc})
	if err != nil {
		return "", nil, err
	}
	var view struct {
		Resources []struct {
			Address string `json:"address"`
			Change  struct {
				Actions []string `json:"actions"`
			} `json:"change"`
		} `json:"resource_changes"`
	}
	if err := json.Unmarshal(raw, &view); err != nil {
		return "", nil, err
	}
	summary := &api.PlanSummary{Resources: []api.PlanChange{}}
	used := 0
	for _, r := range view.Resources {
		actions := r.Change.Actions
		if len(actions) == 1 && actions[0] == "no-op" {
			continue
		}
		summary.Total++
		change := api.PlanChange{Address: r.Address, Actions: actions}
		encoded, err := json.Marshal(change)
		if err != nil {
			return "", nil, err
		}
		used += len(encoded) + 1
		if used <= maxSummaryBytes {
			summary.Resources = append(summary.Resources, change)
		}
	}
	return "plan-" + sha256Hex(identity), summary, nil
}

func (r *runner) record(result runResult) error {
	raw, err := json.Marshal(result)
	if err != nil {
		return err
	}
	return os.WriteFile(r.terminationPath, raw, privateFileMode)
}

var podEnv = func() *viper.Viper {
	v := viper.New()
	v.AutomaticEnv()
	return v
}()

type runnerCommand func(context.Context, io.Writer, []string, string, ...string) error

type runner struct {
	command                   runnerCommand
	previewCommand            func(context.Context, io.Writer, io.Writer, ...string) error
	terminationPath           string
	client                    client.Client
	namespace                 string
	spec                      api.ComponentSpec
	repository, workdir, tree string
}

// Run is the entry point for a single ephemeral runner Pod.
func Run(ctx context.Context, c client.Client, namespace string) error {
	defer perf.Track(nil, "operator.Run")()
	r := runner{client: c, namespace: namespace, repository: podEnv.GetString("REPOSITORY"), terminationPath: terminationLog}
	r.command = r.execCommand
	r.previewCommand = r.execPreview
	if err := json.Unmarshal([]byte(podEnv.GetString("COMPONENT")), &r.spec); err != nil {
		return err
	}
	if !commitSHA.MatchString(r.spec.Revision) {
		return errUtils.ErrOperatorSourceRevision
	}
	dir, err := os.MkdirTemp("", "atmos-run-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	r.workdir = filepath.Join(dir, "source")
	if err := os.Mkdir(r.workdir, privateDirMode); err != nil {
		return err
	}
	if err := r.checkout(ctx); err != nil {
		return errors.Join(err, r.record(runResult{Reason: reasonCheckoutFailed}))
	}
	return r.reconcileKind(ctx, podEnv.GetString("DESTROY") == "true")
}

func (r *runner) reconcileKind(ctx context.Context, destroying bool) error {
	if r.spec.Kind != "terraform" {
		return r.runNative(ctx, destroying)
	}
	if destroying {
		return r.destroyTerraform(ctx)
	}
	if err := r.awaitDependencies(ctx); err != nil {
		return err
	}
	return r.planAndDeploy(ctx, filepath.Join(filepath.Dir(r.workdir), "review.tfplan"))
}

// Atmos may ignore an engine error and return success. Verify the selected
// backend independently of the destroy's console output, including remote runs.
func (r *runner) destroyTerraform(ctx context.Context) error {
	if err := r.terraform(ctx, os.Stdout, "destroy", terraformArgsSeparator, "-auto-approve"); err != nil {
		return err
	}
	// State may contain secrets. Keep it out of the Pod logs and termination message.
	var state bytes.Buffer
	err := r.command(ctx, &state, nil, cfg.AtmosCommand, "terraform", "state", "pull", r.spec.Component, "-s", r.spec.Stack)
	if err != nil {
		return fmt.Errorf("%w: verify Terraform state after destroy: %w", errUtils.ErrOperatorDestroyIncomplete, err)
	}
	if len(bytes.TrimSpace(state.Bytes())) == 0 {
		// A never-created state and an ignored state-read error can both have
		// empty stdout. Require the engine's structured empty-state response.
		state.Reset()
		if err := r.terraform(ctx, &state, "show", terraformArgsSeparator, "-json"); err != nil {
			return fmt.Errorf("%w: verify absent Terraform state: %w", errUtils.ErrOperatorDestroyIncomplete, err)
		}
		var empty map[string]string
		if json.Unmarshal(state.Bytes(), &empty) != nil || len(empty) != 1 || empty["format_version"] != "1.0" {
			return errUtils.ErrOperatorDestroyIncomplete
		}
	} else if !noManagedInstances(state.Bytes()) {
		return errUtils.ErrOperatorDestroyIncomplete
	}
	return r.record(runResult{Reason: reasonDestroyed})
}

// Terraform and OpenTofu state v4 includes current and deposed instances from
// all modules in this list. Data sources are reads and need no teardown.
func noManagedInstances(raw []byte) bool {
	var state struct {
		Version   int `json:"version"`
		Resources []struct {
			Mode      string     `json:"mode"`
			Instances []struct{} `json:"instances"`
		} `json:"resources"`
	}
	if json.Unmarshal(raw, &state) != nil || state.Version != 4 || state.Resources == nil {
		return false
	}
	for _, resource := range state.Resources {
		if resource.Mode != "data" && (resource.Mode != "managed" || resource.Instances == nil || len(resource.Instances) != 0) {
			return false
		}
	}
	return true
}

func (r *runner) execCommand(ctx context.Context, stdout io.Writer, env []string, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = r.workdir
	cmd.Env = env
	cmd.Stdout, cmd.Stderr = stdout, os.Stderr
	return cmd.Run()
}

// Native previews emit semantic changes on both streams. Separate diagnostics
// while retaining stderr actions, including redacted Secret changes.
func (r *runner) execPreview(ctx context.Context, stdout, stderr io.Writer, args ...string) error {
	cmd := exec.CommandContext(ctx, cfg.AtmosCommand, args...) // #nosec G204 -- fixed executable, registered preview verbs, and validated operands passed as separate arguments.
	cmd.Dir = r.workdir
	cmd.Stdout, cmd.Stderr = stdout, stderr
	return runPreviewCommand(cmd, os.Stderr)
}

func runPreviewCommand(cmd *exec.Cmd, diagnostics io.Writer) error {
	logfile, err := os.CreateTemp("", "atmos-preview-log-*")
	if err != nil {
		return errors.Join(errUtils.ErrOperatorPreviewFailed, err)
	}
	defer os.Remove(logfile.Name())
	defer logfile.Close()
	// The invocation timing summary is also written to stderr and varies per run.
	cmd.Env = append(cmd.Environ(), "ATMOS_LOGS_FILE="+logfile.Name(), "ATMOS_SETTINGS_METRICS_ENABLED=false")
	runErr := cmd.Run()
	// The child opens its own append handle. Our reader is still at offset zero.
	_, copyErr := io.Copy(diagnostics, logfile)
	if runErr != nil || copyErr != nil {
		return errors.Join(errUtils.ErrOperatorPreviewFailed, runErr, copyErr)
	}
	return nil
}

func (r *runner) checkout(ctx context.Context) error {
	env, err := gitEnvironment(ctx, r.client, r.namespace, r.repository, r.spec.RepositorySecret)
	if err != nil {
		return err
	}
	for _, args := range [][]string{{"init", "-q"}, {"fetch", "--depth=1", terraformArgsSeparator, r.repository, r.spec.Revision}, {"checkout", "--detach", "FETCH_HEAD"}} {
		if err := r.command(ctx, os.Stdout, env, "git", args...); err != nil {
			return err
		}
	}
	var refs bytes.Buffer
	if err := r.command(ctx, &refs, env, "git", "rev-parse", "HEAD", "HEAD^{tree}"); err != nil {
		return err
	}
	ids := strings.Fields(refs.String())
	if len(ids) != 2 || ids[0] != r.spec.Revision || !commitSHA.MatchString(ids[1]) {
		return errUtils.ErrOperatorCheckoutRevision
	}
	r.tree = ids[1]
	return nil
}

func (r *runner) terraform(ctx context.Context, stdout io.Writer, action string, args ...string) error {
	args = append([]string{"terraform", action, r.spec.Component, "-s", r.spec.Stack}, args...)
	return r.command(ctx, stdout, nil, "atmos", args...)
}

func (r *runner) awaitDependencies(ctx context.Context) error {
	if r.spec.PlanOnly || r.spec.ApprovePlan == "" {
		return nil
	}
	var graph bytes.Buffer
	if err := r.command(ctx, &graph, nil, "atmos", "list", "dependencies", r.spec.Component, "-s", r.spec.Stack, "--direction", "forward", "--format", "json", "--include-kind"); err != nil {
		return err
	}
	deps, err := directDependencies(graph.Bytes(), &r.spec)
	if err != nil {
		return err
	}
	return r.waitDependencies(ctx, deps)
}

func (r *runner) readPlan(ctx context.Context, path string) (string, *api.PlanSummary, error) {
	var show bytes.Buffer
	if err := r.terraform(ctx, &show, "show", terraformArgsSeparator, "-json", path); err != nil {
		return "", nil, err
	}
	return fingerprint(show.Bytes(), r.repository, r.tree, &r.spec)
}

// Address the PR artifact by the Git tree, which survives a merge or squash.
// Verify the downloaded content even if the store accepted an overwrite.
func (r *runner) storedPlan(ctx context.Context, action, flag, path string) error {
	env := append(os.Environ(), "ATMOS_CI_SHA="+r.tree)
	return r.command(ctx, os.Stdout, env, "atmos", "terraform", "planfile", action, r.spec.Component, "-s", r.spec.Stack,
		"--store", r.spec.PlanfileStore, flag, path)
}

func (r *runner) planAndDeploy(ctx context.Context, path string) error {
	if err := r.terraform(ctx, os.Stdout, "plan", terraformArgsSeparator, "-out="+path); err != nil {
		return err
	}
	plan, changes, err := r.readPlan(ctx, path)
	if err != nil {
		return err
	}
	fmt.Fprintln(os.Stdout, "Reviewed plan ID:", plan)
	if r.spec.PlanOnly && r.spec.PlanfileStore != "" {
		if err := r.storedPlan(ctx, "upload", "--planfile", path); err != nil {
			return fmt.Errorf("upload reviewed plan: %w", err)
		}
	}
	if r.spec.PlanOnly || r.spec.ApprovePlan == "" {
		return r.record(runResult{Reason: "PendingApproval", Plan: plan, Changes: changes})
	}
	approved, err := r.approved(ctx, plan)
	if err != nil {
		return err
	}
	if !approved {
		return r.record(runResult{Reason: "PlanMismatch", Plan: plan, Changes: changes})
	}
	return r.deploy(ctx, path, plan, changes)
}

func (r *runner) deploy(ctx context.Context, path, plan string, changes *api.PlanSummary) error {
	if err := r.record(runResult{DeployStarted: true}); err != nil {
		return err
	}
	// Approval covers this exact local plan, including the artifact and receipt
	// comparison in reviewed mode. Never let a deploy hook substitute a plan.
	if err := r.terraform(ctx, os.Stdout, "deploy", "--planfile", path, "--verify-plan=false"); err != nil {
		return err
	}
	if r.spec.Outputs != nil {
		if err := r.writeOutputs(ctx, r.spec.Outputs.Name); err != nil {
			return err
		}
	}
	return r.record(runResult{Reason: reasonApplied, Plan: plan, Changes: changes})
}

func (r *runner) approved(ctx context.Context, plan string) (bool, error) {
	if r.spec.ApprovePlan != "reviewed" {
		return r.spec.ApprovePlan == plan || r.spec.ApprovePlan == "auto", nil
	}
	hasReceipt, err := r.hasReviewReceipt(ctx, plan)
	if err != nil || !hasReceipt {
		return false, err
	}
	if r.spec.PlanfileStore == "" {
		return true, nil
	}
	dir, err := os.MkdirTemp("", "atmos-reviewed-")
	if err != nil {
		return false, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "reviewed.tfplan")
	if err := r.storedPlan(ctx, "download", "--output", path); err != nil {
		return false, fmt.Errorf("download reviewed plan: %w", err)
	}
	reviewed, _, err := r.readPlan(ctx, path)
	return reviewed == plan, err
}

func (r *runner) hasReviewReceipt(ctx context.Context, plan string) (bool, error) {
	var cm core.ConfigMap
	err := r.client.Get(ctx, client.ObjectKey{Namespace: r.namespace, Name: api.ReceiptName(plan)}, &cm)
	if err != nil {
		return false, client.IgnoreNotFound(err)
	}
	return api.ValidReceipt(&cm, plan), nil
}

func (r *runner) writeOutputs(ctx context.Context, name string) error {
	var out bytes.Buffer
	if err := r.terraform(ctx, &out, "output", terraformArgsSeparator, "-json"); err != nil {
		return err
	}
	var values map[string]struct {
		Value json.RawMessage `json:"value"`
	}
	if err := json.Unmarshal(out.Bytes(), &values); err != nil {
		return err
	}
	data := map[string][]byte{}
	for key, value := range values {
		var compact bytes.Buffer
		if err := json.Compact(&compact, value.Value); err != nil {
			return err
		}
		data[key] = compact.Bytes()
	}
	patch, err := json.Marshal([]map[string]any{{"op": "add", "path": "/data", "value": data}})
	if err != nil {
		return err
	}
	var secret core.Secret
	secret.Name, secret.Namespace = name, r.namespace
	return r.client.Patch(ctx, &secret, client.RawPatch(types.JSONPatchType, patch))
}
