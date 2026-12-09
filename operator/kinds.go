package operator

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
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
	cfg.HelmComponentType:           {registered: true, render: "template"},
	cfg.HelmfileComponentType:       {registered: true, render: "template"},
	cfg.CloudFormationComponentType: {registered: true},
	cfg.PackerComponentType:         {fallbackDeploy: "build"},
	cfg.AnsibleComponentType:        {fallbackDeploy: "playbook"},
	cfg.ContainerComponentType:      {fallbackDeploy: "up", fallbackDestroy: "down"},
	cfg.EmulatorComponentType:       {fallbackDeploy: "up", fallbackDestroy: "down"},
}

func validateNative(spec *componentSpec) error {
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

func (ops nativeLifecycle) supportsApproval(spec *componentSpec) bool {
	return ops.render != "" || (!spec.PlanOnly && spec.ApprovePlan == "auto")
}

func nativeOperand(name string) bool { return name != "" && !strings.HasPrefix(name, "-") }

// runNative executes built-in Atmos verbs from the same checkout as the Terraform runner.
func (r *runner) runNative(ctx context.Context, destroying bool) error {
	if err := validateNative(&r.spec); err != nil {
		return err
	}
	ops := nativeLifecycles[r.spec.Kind]
	if err := r.checkNativeTarget(ctx); err != nil {
		return err
	}
	if destroying {
		if err := r.eventCommand(ctx, os.Stdout, lifecycle.Destroy); err != nil {
			return err
		}
		return r.record(runResult{Reason: "Destroyed"})
	}
	if ops.render == "" {
		return r.applyNative(ctx, "")
	}
	plan, err := r.nativePlan(ctx, ops.render)
	if err != nil {
		return err
	}
	return r.applyApprovedNative(ctx, plan)
}

func (r *runner) applyApprovedNative(ctx context.Context, plan string) error {
	if r.spec.PlanOnly || r.spec.ApprovePlan == "" {
		return r.record(runResult{Reason: "PendingApproval", Plan: plan})
	}
	ok, err := r.nativeApproved(ctx, plan)
	if err != nil {
		return err
	}
	if !ok {
		return r.record(runResult{Reason: "PlanMismatch", Plan: plan})
	}
	return r.applyNative(ctx, plan)
}

func (r *runner) applyNative(ctx context.Context, plan string) error {
	if err := r.record(runResult{DeployStarted: true}); err != nil {
		return err
	}
	if err := r.eventCommand(ctx, os.Stdout, lifecycle.Deploy); err != nil {
		return err
	}
	return r.record(runResult{Reason: reasonApplied, Plan: plan})
}

func (r *runner) eventCommand(ctx context.Context, out io.Writer, event lifecycle.Event) error {
	ops := nativeLifecycles[r.spec.Kind]
	h, ok := lifecycle.DefaultRegistry.Lookup(r.spec.Kind, event)
	if !ok && !ops.registered {
		h = ops.fallbackHandler(r.spec.Kind, event)
	}
	if h == nil {
		return fmt.Errorf("%w: %s has no %s handler", errUtils.ErrProviderNotSupported, r.spec.Kind, event)
	}
	args, err := h.Arguments(&dependency.Node{Component: r.spec.Component, Stack: r.spec.Stack})
	if err != nil {
		return err
	}
	if event != lifecycle.PlanEvent {
		args = append(args, h.ApprovalArgs...)
	}
	if event == lifecycle.PlanEvent {
		// UI-only actions (for example a redacted Kubernetes Secret change)
		// are written to stderr. Compare the same combined preview we show.
		return r.previewCommand(ctx, out, nil, cfg.AtmosCommand, args...)
	}
	return r.command(ctx, out, nil, cfg.AtmosCommand, args...)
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
		"--components", r.spec.Component, "--component-types", r.spec.Kind, "--sections", "component,provision", "--format", "json")
	if err != nil {
		return err
	}
	var stacks map[string]struct {
		Components map[string]map[string]struct{ Provision map[string]any }
	}
	if err := json.Unmarshal(buf.Bytes(), &stacks); err != nil {
		return err
	}
	entry, ok := stacks[r.spec.Stack].Components[r.spec.Kind][r.spec.Component]
	if !ok {
		return fmt.Errorf("%w: missing %s component %s in stack %s", errUtils.ErrInvalidConfig, r.spec.Kind, r.spec.Component, r.spec.Stack)
	}
	selected, err := target.SelectTargetWithDefault(entry.Provision, "", defaultName, directKind)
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

func (r *runner) nativePlan(ctx context.Context, render string) (string, error) {
	// Some native diffs redact Secret values. Bind the complete desired
	// manifests as well, without copying their raw content to Pod or PR logs.
	desired, err := r.nativeManifestDigest(ctx, render)
	if err != nil {
		return "", err
	}
	diff := sha256.New()
	if err := r.eventCommand(ctx, io.MultiWriter(os.Stdout, diff), lifecycle.PlanEvent); err != nil {
		return "", err
	}
	identity, err := json.Marshal([]string{r.repository, r.tree, r.spec.Kind, r.spec.Stack, r.spec.Component, desired, fmt.Sprintf("%x", diff.Sum(nil))})
	if err != nil {
		return "", err
	}
	plan := "plan-" + sha256Hex(identity)
	fmt.Fprintln(os.Stdout, "Reviewed plan ID:", plan)
	return plan, nil
}

func (r *runner) nativeManifestDigest(ctx context.Context, verb string) (string, error) {
	h := sha256.New()
	if r.spec.Kind == cfg.HelmfileComponentType {
		if err := r.command(ctx, h, nil, cfg.AtmosCommand, r.spec.Kind, verb, r.spec.Component, "-s", r.spec.Stack); err != nil {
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
