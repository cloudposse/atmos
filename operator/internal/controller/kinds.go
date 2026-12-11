package controller

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/operator/internal/api"
	nativehelm "github.com/cloudposse/atmos/pkg/component/helm/operation"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/dependency"
	"github.com/cloudposse/atmos/pkg/provisioner/target"
	"github.com/cloudposse/atmos/pkg/stack/lifecycle"
)

// A render verb opts a kind into approval by reviewed manifest and operational
// diff. Validation commands and Ansible check mode (which tasks may override)
// are insufficient evidence for this policy.
type nativeLifecycle struct {
	registered                      bool
	render                          string
	fallbackDeploy, fallbackDestroy string
}

var nativeLifecycles = map[string]nativeLifecycle{
	cfg.KubernetesComponentType:     {registered: true, render: "render"},
	cfg.HelmComponentType:           {registered: true, render: "plan"},
	cfg.HelmfileComponentType:       {registered: true, render: "template"},
	cfg.CloudFormationComponentType: {registered: true},
	cfg.PackerComponentType:         {fallbackDeploy: "build"},
	cfg.AnsibleComponentType:        {fallbackDeploy: "playbook"},
	cfg.ContainerComponentType:      {fallbackDeploy: "up", fallbackDestroy: "down"},
	cfg.EmulatorComponentType:       {fallbackDeploy: "up", fallbackDestroy: "down"},
}

func validateNative(spec *api.ComponentSpec) error {
	ops, ok := nativeLifecycles[spec.Kind]
	switch {
	case !ok:
		return fmt.Errorf("%w: operator component kind %q", errUtils.ErrProviderNotSupported, spec.Kind)
	case !nativeOperand(spec.Component) || !nativeOperand(spec.Stack):
		return fmt.Errorf("%w: a component name and stack name are required", errUtils.ErrInvalidConfig)
	case spec.Outputs != nil:
		return fmt.Errorf("%w: writeOutputsToSecret is only available for Terraform components", errUtils.ErrProviderNotSupported)
	case spec.Destroy && !ops.supportsDestroy():
		return fmt.Errorf("%w: %s has no destroy operation", errUtils.ErrProviderNotSupported, spec.Kind)
	case !ops.supportsApproval(spec):
		return fmt.Errorf("%w: %s requires approvePlan: auto because it has no comparable operator preview", errUtils.ErrProviderNotSupported, spec.Kind)
	default:
		return nil
	}
}

func (ops nativeLifecycle) supportsDestroy() bool { return ops.registered || ops.fallbackDestroy != "" }

func (ops nativeLifecycle) supportsApproval(spec *api.ComponentSpec) bool {
	return ops.render != "" || (!spec.PlanOnly && spec.ApprovePlan == "auto")
}

func nativeOperand(name string) bool { return name != "" && !strings.HasPrefix(name, "-") }

// runNative executes built-in Atmos verbs from the same checkout as the Terraform runner.
func (r *runner) runNative(ctx context.Context, destroying bool) error {
	if err := validateNative(&r.spec); err != nil {
		return err
	}
	err := r.runNativeLifecycle(ctx, destroying)
	if !destroying && errors.Is(err, errUtils.ErrNodeSkipped) {
		fmt.Fprintf(os.Stdout, "Skipped disabled %s component %s in stack %s.\n", r.spec.Kind, r.spec.Component, r.spec.Stack)
		return r.record(runResult{Reason: api.ReasonSkipped})
	}
	return err
}

func (r *runner) runNativeLifecycle(ctx context.Context, destroying bool) error {
	if err := r.checkNativeTarget(ctx); err != nil {
		return err
	}
	if destroying {
		if err := r.eventCommand(ctx, os.Stdout, nil, lifecycle.Destroy); err != nil {
			return err
		}
		return r.record(runResult{Reason: "Destroyed"})
	}
	if err := r.awaitDependencies(ctx); err != nil {
		return err
	}
	ops := nativeLifecycles[r.spec.Kind]
	if ops.render == "" || (r.spec.Kind == cfg.HelmComponentType && r.spec.ApprovePlan == "auto" && !r.spec.PlanOnly) {
		return r.applyNative(ctx, nativePreview{})
	}
	plan, err := r.nativePlan(ctx, ops.render)
	if err != nil {
		return err
	}
	return r.applyApprovedNative(ctx, plan)
}

func (r *runner) applyApprovedNative(ctx context.Context, plan nativePreview) error {
	if r.spec.PlanOnly || r.spec.ApprovePlan == "" {
		return r.record(runResult{Reason: "PendingApproval", Plan: plan.id})
	}
	ok, err := r.nativeApproved(ctx, plan.id)
	if err != nil {
		return err
	}
	if !ok {
		return r.record(runResult{Reason: "PlanMismatch", Plan: plan.id})
	}
	return r.applyNative(ctx, plan)
}

func (r *runner) applyNative(ctx context.Context, plan nativePreview) error {
	if err := r.record(runResult{DeployStarted: true}); err != nil {
		return err
	}
	var guard []string
	if plan.helmDigest != "" {
		guard = []string{"--" + nativehelm.RequireReviewDigestFlag, plan.helmDigest}
	}
	if err := r.eventCommand(ctx, os.Stdout, nil, lifecycle.Deploy, guard...); err != nil {
		return err
	}
	return r.record(runResult{Reason: reasonApplied, Plan: plan.id})
}

func (r *runner) eventCommand(ctx context.Context, stdout, stderr io.Writer, event lifecycle.Event, extra ...string) error {
	args, err := r.eventArgs(event)
	if err != nil {
		return err
	}
	args = append(args, extra...)
	run := func(argv []string) error {
		if event == lifecycle.PlanEvent {
			return r.previewCommand(ctx, stdout, stderr, argv...)
		}
		return r.command(ctx, stdout, nil, cfg.AtmosCommand, argv...)
	}
	if r.spec.Kind == cfg.HelmComponentType {
		return r.helmOperation(func(path string) error {
			return run(append(args, "--"+nativehelm.OperationResultFileFlag, path))
		})
	}
	return run(args)
}

// Only the executing Helm command knows whether the fully resolved component
// was enabled. Require its outcome before recording an apply or confirming teardown.
func (r *runner) helmOperation(run func(string) error) error {
	dir, err := os.MkdirTemp("", "atmos-helm-operation-")
	if err != nil {
		return fmt.Errorf("%w: create operation result directory: %w", errUtils.ErrHelmReleaseOperation, err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "result")
	if err := run(path); err != nil {
		return err
	}
	result, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("%w: read operation result: %w", errUtils.ErrHelmReleaseOperation, err)
	}
	switch string(result) {
	case nativehelm.OperationCompleted:
		return nil
	case nativehelm.OperationSkipped:
		return r.helmDisabled()
	default:
		return fmt.Errorf("%w: unrecognized Helm operation result", errUtils.ErrHelmReleaseOperation)
	}
}

func (r *runner) helmDisabled() error {
	return fmt.Errorf("%w: Helm component %s in stack %s is disabled", errUtils.ErrNodeSkipped, r.spec.Component, r.spec.Stack)
}

func (r *runner) eventArgs(event lifecycle.Event) ([]string, error) {
	ops := nativeLifecycles[r.spec.Kind]
	h, ok := lifecycle.DefaultRegistry.Lookup(r.spec.Kind, event)
	if !ok && !ops.registered {
		h = ops.fallbackHandler(r.spec.Kind, event)
	}
	if h == nil {
		return nil, fmt.Errorf("%w: %s has no %s handler", errUtils.ErrProviderNotSupported, r.spec.Kind, event)
	}
	args, err := h.Arguments(&dependency.Node{Component: r.spec.Component, Stack: r.spec.Stack})
	if err != nil {
		return nil, err
	}
	if event != lifecycle.PlanEvent {
		args = append(args, h.ApprovalArgs...)
	}
	return args, nil
}

func (ops nativeLifecycle) fallbackHandler(kind string, event lifecycle.Event) *lifecycle.Handler {
	switch {
	case event == lifecycle.Deploy && ops.fallbackDeploy != "":
		return lifecycle.NativeHandler(kind, ops.fallbackDeploy)
	case event == lifecycle.Destroy && ops.fallbackDestroy != "":
		return lifecycle.NativeHandler(kind, ops.fallbackDestroy)
	default:
		return nil
	}
}

// Native plans and deletes target the live destination. A component configured
// to publish templates to a different provision target cannot use those verbs
// to review or reverse that delivery.
func (r *runner) checkNativeTarget(ctx context.Context) error {
	defaultName, directKind := target.DefaultClusterTargetName, target.KindKubernetes
	switch r.spec.Kind {
	case cfg.CloudFormationComponentType:
		defaultName, directKind = "default", cfg.CloudFormationComponentType
	case cfg.KubernetesComponentType, cfg.HelmComponentType:
	default:
		return nil
	}
	var buf bytes.Buffer
	err := r.command(ctx, &buf, nil, cfg.AtmosCommand, "describe", "stacks", "-s", r.spec.Stack,
		"--components", r.spec.Component, "--component-types", r.spec.Kind, "--sections", "component,metadata,provision", "--format", "json")
	if err != nil {
		return err
	}
	var stacks map[string]struct {
		Components map[string]map[string]struct {
			Metadata  map[string]any
			Provision map[string]any
		}
	}
	if err := json.Unmarshal(buf.Bytes(), &stacks); err != nil {
		return err
	}
	entry, ok := stacks[r.spec.Stack].Components[r.spec.Kind][r.spec.Component]
	if !ok {
		return fmt.Errorf("%w: missing %s component %s in stack %s", errUtils.ErrInvalidConfig, r.spec.Kind, r.spec.Component, r.spec.Stack)
	}
	// The dependency graph excludes disabled components. Honor literal or
	// resolved false here; Helm also reports the outcome of its own resolution.
	if enabled, ok := entry.Metadata["enabled"].(bool); r.spec.Kind == cfg.HelmComponentType && ok && !enabled {
		return r.helmDisabled()
	}
	return requireDirectTarget(entry.Provision, defaultName, directKind)
}

func requireDirectTarget(provision map[string]any, defaultName, directKind string) error {
	selected, err := target.SelectTargetWithDefault(provision, "", defaultName, directKind)
	if err != nil {
		return err
	}
	if selected.Kind != directKind {
		return fmt.Errorf("%w: operator requires a direct %s target, component selects %s", errUtils.ErrProviderNotSupported, directKind, selected.Kind)
	}
	return nil
}

func (r *runner) nativeApproved(ctx context.Context, plan string) (bool, error) {
	if r.spec.ApprovePlan == "reviewed" {
		return r.hasReviewReceipt(ctx, plan)
	}
	return r.spec.ApprovePlan == "auto" || r.spec.ApprovePlan == plan, nil
}

type nativePreview struct {
	id, helmDigest string
}

func (r *runner) nativePlan(ctx context.Context, render string) (nativePreview, error) {
	// Bind the complete desired state privately alongside the human-readable
	// diff, which can redact Secret values.
	// Subprocesses can flush stdout and stderr in either order. Hash each
	// stream independently so action lines remain binding across runners.
	diff, actions := sha256.New(), sha256.New()
	stdout, stderr := io.MultiWriter(os.Stdout, diff), io.MultiWriter(os.Stderr, actions)
	var plan nativePreview
	var desired string
	var err error
	if r.spec.Kind == cfg.HelmComponentType {
		desired, err = r.helmPreview(ctx, stdout, stderr)
		plan.helmDigest = desired
	} else {
		desired, err = r.nativeManifestDigest(ctx, render)
		if err == nil {
			err = r.eventCommand(ctx, stdout, stderr, lifecycle.PlanEvent)
		}
	}
	if err != nil {
		return nativePreview{}, err
	}
	identity, err := json.Marshal([]string{r.repository, r.tree, r.spec.Kind, r.spec.Stack, r.spec.Component, desired, fmt.Sprintf("%x", diff.Sum(nil)), fmt.Sprintf("%x", actions.Sum(nil))})
	if err != nil {
		return nativePreview{}, err
	}
	plan.id = "plan-" + sha256Hex(identity)
	fmt.Fprintln(os.Stdout, "Reviewed plan ID:", plan.id)
	return plan, nil
}

func (r *runner) helmPreview(ctx context.Context, stdout, stderr io.Writer) (string, error) {
	dir, err := os.MkdirTemp("", "atmos-helm-review-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "digest")
	if err := r.eventCommand(ctx, stdout, stderr, lifecycle.PlanEvent, "--"+nativehelm.ReviewDigestFileFlag, path); err != nil {
		return "", err
	}
	digest, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if !api.ValidPlanID("plan-" + string(digest)) {
		return "", fmt.Errorf("%w: invalid Helm render digest", errUtils.ErrOperatorPlanID)
	}
	return string(digest), nil
}

func (r *runner) nativeManifestDigest(ctx context.Context, verb string) (string, error) {
	h := sha256.New()
	if r.spec.Kind == cfg.HelmfileComponentType {
		if err := r.command(ctx, h, append(os.Environ(), "ATMOS_LOGS_FILE=/dev/stderr"), cfg.AtmosCommand, r.spec.Kind, verb, r.spec.Component, "-s", r.spec.Stack); err != nil {
			return "", err
		}
		return fmt.Sprintf("%x", h.Sum(nil)), nil
	}
	// File output avoids terminal formatting, UI masking and a component's
	// configured render destination. Only this runner can enter the directory.
	dir, err := os.MkdirTemp("", "atmos-manifest-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "manifest.yaml")
	if err := r.command(ctx, io.Discard, nil, cfg.AtmosCommand, r.spec.Kind, verb, r.spec.Component, "-s", r.spec.Stack, "--output", path); err != nil {
		return "", err
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}
