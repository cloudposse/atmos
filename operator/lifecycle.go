// Package operator provides the Kubernetes client used to manage Atmos components and their controller.
package operator

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	apps "k8s.io/api/apps/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/operator/internal/api"
	cluster "github.com/cloudposse/atmos/pkg/kube/manifest"
	"github.com/cloudposse/atmos/pkg/perf"
)

// Cluster runs operator lifecycle operations using the caller’s Kubernetes client and namespace.
type Cluster struct {
	Client    client.Client
	Config    *rest.Config
	Namespace string
}

func (c Cluster) key(name string) client.ObjectKey {
	return client.ObjectKey{Namespace: c.Namespace, Name: name}
}

// Install reports whether a preview found differences.
func (c Cluster) Install(ctx context.Context, out io.Writer, image string, upgrade, diff bool) (bool, error) {
	defer perf.Track(nil, "operator.Cluster.Install")()
	if !upgrade && !diff {
		found, err := c.reportInstalled(ctx, out)
		if found || err != nil {
			return false, err
		}
	}
	objs, err := installation(image, c.Namespace, false)
	if err != nil {
		return false, err
	}
	if diff {
		return c.diffInstallation(ctx, out, objs)
	}
	sdk, err := cluster.NewManifestClient(c.Config, c.Namespace)
	if err != nil {
		return false, err
	}
	if _, err := sdk.Apply(ctx, objs); err != nil {
		return false, err
	}
	return false, c.waitInstalled(ctx, out)
}

// Uninstall removes the installation owned by this namespace.
func (c Cluster) Uninstall(ctx context.Context) error {
	defer perf.Track(nil, "operator.Cluster.Uninstall")()
	sdk, err := cluster.NewManifestClient(c.Config, c.Namespace)
	if err != nil {
		return err
	}
	objs, err := installation("", c.Namespace, true)
	if err != nil {
		return err
	}
	_, err = sdk.Delete(ctx, objs)
	return err
}

// List prints component status, observed revision and plan identifiers.
func (c Cluster) List(ctx context.Context, out io.Writer, args []string) error {
	defer perf.Track(nil, "operator.Cluster.List")()
	return c.list(ctx, out, args, false)
}

// ListStatus reports component readiness without machine identifiers.
func (c Cluster) ListStatus(ctx context.Context, out io.Writer, args []string) error {
	defer perf.Track(nil, "operator.Cluster.ListStatus")()
	return c.list(ctx, out, args, true)
}

func (c Cluster) list(ctx context.Context, out io.Writer, args []string, statusOnly bool) error {
	list := api.Objects(api.Component)
	if len(args) == 1 {
		o, err := c.resolveComponent(ctx, args[0])
		if err != nil {
			return err
		}
		list.Items = append(list.Items, *o)
	} else if err := c.Client.List(ctx, list, client.InNamespace(c.Namespace)); err != nil {
		return err
	}
	w := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
	if statusOnly {
		fmt.Fprintln(w, "NAME\tSTATUS")
	} else {
		fmt.Fprintln(w, "NAME\tSTATUS\tREVISION\tPLAN")
	}
	for i := range list.Items {
		o := &list.Items[i]
		s, err := api.Field[api.Status](o, "status")
		if err != nil {
			return err
		}
		reason := ""
		if cond := meta.FindStatusCondition(s.Conditions, "Ready"); cond != nil {
			reason = cond.Reason
		}
		if statusOnly {
			fmt.Fprintf(w, "%s\t%s\n", o.GetName(), reason)
			continue
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", o.GetName(), reason, s.ObservedRevision, s.Plan)
	}
	return w.Flush()
}

// Change patches the selected component with an optimistic resource version.
func (c Cluster) Change(ctx context.Context, name string, spec map[string]any) error {
	defer perf.Track(nil, "operator.Cluster.Change")()
	o, err := c.resolveComponent(ctx, name)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(map[string]any{"metadata": map[string]any{"resourceVersion": o.GetResourceVersion()}, api.SpecField: spec})
	if err != nil {
		return err
	}
	return c.Client.Patch(ctx, o, client.RawPatch(types.MergePatchType, raw))
}

// Delete deletes the selected component and waits for its UID to disappear.
func (c Cluster) Delete(ctx context.Context, name string) error {
	defer perf.Track(nil, "operator.Cluster.Delete")()
	o, err := c.resolveComponent(ctx, name)
	if err != nil {
		return err
	}
	key := client.ObjectKeyFromObject(o)
	uid := o.GetUID()
	if err := c.Client.Delete(ctx, o, client.Preconditions{UID: &uid}); err != nil {
		return err
	}
	return wait.PollUntilContextCancel(ctx, time.Second, true, func(ctx context.Context) (bool, error) {
		err := c.Client.Get(ctx, key, o)
		if apierrors.IsNotFound(err) {
			return true, nil
		}
		return o.GetUID() != uid, err
	})
}

func (c Cluster) resolveComponent(ctx context.Context, name string) (*unstructured.Unstructured, error) {
	stack, component, qualified := strings.Cut(name, "/")
	if !qualified {
		o := api.Object(api.Component)
		err := c.Client.Get(ctx, c.key(name), o)
		return o, err
	}
	list := api.Objects(api.Component)
	if err := c.Client.List(ctx, list, client.InNamespace(c.Namespace)); err != nil {
		return nil, err
	}
	var match *unstructured.Unstructured
	for i := range list.Items {
		o := &list.Items[i]
		spec, err := api.Field[api.ComponentSpec](o, api.SpecField)
		if err != nil {
			return nil, err
		}
		if spec.PlanOnly || spec.Stack != stack || spec.Component != component {
			continue
		}
		if match != nil {
			return nil, fmt.Errorf("%w: %s", errUtils.ErrOperatorAmbiguousComponent, name)
		}
		match = o
	}
	if match == nil {
		return nil, fmt.Errorf("%w: %s in namespace %s", errUtils.ErrOperatorComponentMissing, name, c.Namespace)
	}
	return match, nil
}

// Approve approves a specific plan or the current pending plan.
func (c Cluster) Approve(ctx context.Context, name, plan string) error {
	defer perf.Track(nil, "operator.Cluster.Approve")()
	o, err := c.resolveComponent(ctx, name)
	if err != nil {
		return err
	}
	if plan == "" {
		plan, err = c.pendingPlan(ctx, o, name)
		if err != nil {
			return err
		}
	}
	if !api.ValidPlanID(plan) {
		return errUtils.ErrOperatorPlanID
	}
	base := o.DeepCopy()
	if err := unstructured.SetNestedField(o.Object, plan, api.SpecField, "approvePlan"); err != nil {
		return err
	}
	return c.Client.Patch(ctx, o, client.MergeFromWithOptions(base, client.MergeFromWithOptimisticLock{}))
}

func (c Cluster) pendingPlan(ctx context.Context, o *unstructured.Unstructured, name string) (string, error) {
	st, err := api.Field[api.Status](o, "status")
	if err != nil {
		return "", err
	}
	if st.RunReason != "PendingApproval" || st.FinishedGeneration != o.GetGeneration() || st.FinishedSync != o.GetAnnotations()[api.SyncRevision] {
		return "", fmt.Errorf("%w: %s", errUtils.ErrOperatorPendingPlan, name)
	}
	spec, err := api.Field[api.ComponentSpec](o, api.SpecField)
	if err != nil {
		return "", err
	}
	revision, err := api.CurrentRevision(ctx, c.Client, o, &spec)
	if err != nil {
		return "", err
	}
	if revision == "" || st.FinishedRevision != revision {
		return "", fmt.Errorf("%w: %s needs a current plan", errUtils.ErrOperatorPendingPlan, name)
	}
	return st.Plan, nil
}

// SuspendStack sets the suspend flag on a namespaced stack.
func (c Cluster) SuspendStack(ctx context.Context, name string, suspend bool) error {
	defer perf.Track(nil, "operator.Cluster.SuspendStack")()
	o := api.Object(api.Stack)
	if err := c.Client.Get(ctx, c.key(name), o); err != nil {
		return err
	}
	base := o.DeepCopy()
	if err := unstructured.SetNestedField(o.Object, suspend, api.SpecField, "suspend"); err != nil {
		return err
	}
	return c.Client.Patch(ctx, o, client.MergeFromWithOptions(base, client.MergeFromWithOptimisticLock{}))
}

func (c Cluster) reportInstalled(ctx context.Context, out io.Writer) (bool, error) {
	var deployment apps.Deployment
	err := c.Client.Get(ctx, c.key(api.OperatorName), &deployment)
	if err == nil {
		version := deployment.Labels["app.kubernetes.io/version"]
		if version == "" {
			version = "unknown (unversioned installation)"
		}
		_, err = fmt.Fprintf(out, "Atmos operator already installed in namespace %s, version %s. Use --upgrade to update it.\n", c.Namespace, version)
		return true, err
	}
	if !apierrors.IsNotFound(err) {
		return false, err
	}
	return false, nil
}

func (c Cluster) diffInstallation(ctx context.Context, out io.Writer, objs []*unstructured.Unstructured) (bool, error) {
	sdk, err := cluster.NewManifestClient(c.Config, c.Namespace)
	if err != nil {
		return false, err
	}
	results, err := sdk.Diff(ctx, objs)
	if err != nil {
		return false, err
	}
	changed := false
	for _, v := range results {
		if v.Action != "no-change" {
			changed = true
			if _, err := fmt.Fprintln(out, v.Diff); err != nil {
				return false, err
			}
		}
	}
	return changed, nil
}

func (c Cluster) waitInstalled(ctx context.Context, out io.Writer) error {
	var deployment apps.Deployment
	err := wait.PollUntilContextTimeout(ctx, time.Second, 3*time.Minute, true, func(ctx context.Context) (bool, error) {
		if err := c.Client.Get(ctx, c.key(api.OperatorName), &deployment); err != nil {
			return false, err
		}
		s := deployment.Status
		return s.ObservedGeneration >= deployment.Generation && s.UpdatedReplicas == 1 && s.AvailableReplicas == 1 && s.Replicas == 1, nil
	})
	if err == nil {
		_, err = fmt.Fprintf(out, "Atmos operator %s is ready in namespace %s.\n", deployment.Labels["app.kubernetes.io/version"], c.Namespace)
	}
	return err
}

const (
	Component    = api.Component
	Repository   = api.Repository
	Stack        = api.Stack
	OperatorName = api.OperatorName

	Version = "0.1.0"
	Image   = "ghcr.io/cloudposse/atmos-operator:" + Version
)

//go:embed config/crds.yaml config/controller.yaml
var manifests embed.FS

func installation(image, namespace string, uninstall bool) ([]*unstructured.Unstructured, error) {
	var result []*unstructured.Unstructured
	for _, file := range []string{"config/crds.yaml", "config/controller.yaml"} {
		if uninstall && file == "config/crds.yaml" {
			continue
		}
		raw, err := manifests.ReadFile(file)
		if err != nil {
			return nil, err
		}
		objs, err := cluster.Decode(raw)
		if err != nil {
			return nil, err
		}
		for _, o := range objs {
			if err := configureObject(o, image, namespace); err != nil {
				return nil, err
			}
		}
		result = append(result, objs...)
	}
	if uninstall {
		slices.Reverse(result)
	}
	return result, nil
}

func configureObject(o *unstructured.Unstructured, image, namespace string) error {
	switch o.GetKind() {
	case "RoleBinding":
		subjects, _, err := unstructured.NestedSlice(o.Object, "subjects")
		if err != nil {
			return err
		}
		for _, s := range subjects {
			s.(map[string]any)["namespace"] = namespace
		}
		if err := unstructured.SetNestedSlice(o.Object, subjects, "subjects"); err != nil {
			return err
		}
	case "Deployment":
		return configureDeployment(o, image)
	}
	return nil
}

func configureDeployment(o *unstructured.Unstructured, image string) error {
	containers, _, err := unstructured.NestedSlice(o.Object, api.SpecField, "template", api.SpecField, "containers")
	if err != nil || len(containers) != 1 {
		return errUtils.ErrOperatorEmbeddedDeployment
	}
	c := containers[0].(map[string]any)
	c["image"] = image
	for _, v := range c["env"].([]any) {
		env := v.(map[string]any)
		if env["name"] == "ATMOS_OPERATOR_IMAGE" {
			env["value"] = image
		}
	}
	return unstructured.SetNestedSlice(o.Object, containers, api.SpecField, "template", api.SpecField, "containers")
}
