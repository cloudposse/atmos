package operator

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	apps "k8s.io/api/apps/v1"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/wait"
	typedcore "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/operator/internal/api"
	"github.com/cloudposse/atmos/pkg/kube/podlogs"
	"github.com/cloudposse/atmos/pkg/perf"
)

const summaryFileMode = 0o600

type PreviewOptions struct {
	SummaryFile    string
	Kind           string
	ServiceAccount string
}

func (c Cluster) Preview(ctx context.Context, out io.Writer, args []string, account string) (err error) {
	defer perf.Track(nil, "operator.Cluster.Preview")()
	return c.PreviewComponent(ctx, out, args, PreviewOptions{Kind: "terraform", ServiceAccount: account})
}

func (c Cluster) PreviewComponent(ctx context.Context, out io.Writer, args []string, opts PreviewOptions) (err error) {
	defer perf.Track(nil, "operator.Cluster.PreviewComponent")()
	preview := api.Object(api.Component)
	preview.SetNamespace(c.Namespace)
	preview.SetGenerateName("plan-")
	preview.SetLabels(map[string]string{"atmos.tools/preview": "true"})
	preview.Object[api.SpecField] = map[string]any{
		"repositoryRef": map[string]any{"name": args[0]},
		"revision":      args[1], "stack": args[2], "component": args[3],
		"kind": opts.Kind, "serviceAccountName": opts.ServiceAccount, "planOnly": true,
	}
	if err = c.Client.Create(ctx, preview); err != nil {
		return err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		e := client.IgnoreNotFound(c.Client.Delete(cleanup, preview))
		if err == nil {
			err = e
		}
	}()
	s, err := c.waitPreview(ctx, preview)
	if err != nil {
		return err
	}
	if err := c.writeSummary(ctx, &s, args, opts.SummaryFile); err != nil {
		return err
	}
	if s.RunReason == api.ReasonSkipped {
		_, err = fmt.Fprintf(out, "Skipped disabled component %s in stack %s.\n", args[3], args[2])
		return err
	}
	if s.RunReason != "PendingApproval" || !api.ValidPlanID(s.Plan) {
		return fmt.Errorf("%w: %s ended with %s", errUtils.ErrOperatorPreviewFailed, preview.GetName(), s.RunReason)
	}
	if err := c.storeReceipt(ctx, s.Plan); err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, s.Plan)
	return err
}

func (c Cluster) waitPreview(ctx context.Context, preview *unstructured.Unstructured) (api.Status, error) {
	var s api.Status
	err := wait.PollUntilContextTimeout(ctx, time.Second, 31*time.Minute, true, func(ctx context.Context) (bool, error) {
		if err := c.Client.Get(ctx, client.ObjectKeyFromObject(preview), preview); err != nil {
			return false, err
		}
		v, err := api.Field[api.Status](preview, "status")
		s = v
		if cond := meta.FindStatusCondition(s.Conditions, "Ready"); cond != nil && cond.ObservedGeneration == preview.GetGeneration() {
			switch cond.Reason {
			case "RepositoryMissing", "SourceStale", "ReconcileFailed", "StackSuspended", api.ReasonPolicyDenied, api.ReasonPolicyEvaluationFailed:
				return false, fmt.Errorf("%w: %s: %s", errUtils.ErrOperatorPreviewFailed, preview.GetName(), cond.Message)
			}
		}
		return s.FinishedRun != "" && s.FinishedGeneration == preview.GetGeneration(), err
	})
	return s, err
}

func (c Cluster) writeSummary(ctx context.Context, s *api.Status, args []string, file string) error {
	if file == "" {
		return nil
	}
	var logs bytes.Buffer
	if err := c.streamRunnerLogs(ctx, s.FinishedRun, nil, false, &logs); err != nil {
		return err
	}
	root, err := os.OpenRoot(filepath.Dir(file))
	if err != nil {
		return err
	}
	defer root.Close()
	f, err := root.OpenFile(filepath.Base(file), os.O_APPEND|os.O_CREATE|os.O_WRONLY, summaryFileMode)
	if err != nil {
		return err
	}
	clean := regexp.MustCompile("\x1b\\[[0-9;]*[mK]").ReplaceAllString(logs.String(), "")
	plan := s.Plan
	if s.RunReason == api.ReasonSkipped {
		plan = "Skipped (component disabled)"
	}
	_, err = fmt.Fprintf(f, "### Atmos revision plan\n\n    Revision: %s\n    Stack: %s\n    Component: %s\n    Plan: %s\n\n    %s\n", args[1], args[2], args[3], plan, strings.ReplaceAll(clean, "\n", "\n    "))
	closeErr := f.Close()
	if err != nil {
		return err
	}
	return closeErr
}

func (c Cluster) storeReceipt(ctx context.Context, plan string) error {
	cm := &core.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name: api.ReceiptName(plan), Namespace: c.Namespace,
			Labels: map[string]string{"atmos.tools/review": "true"},
		},
		Immutable: ptr.To(true), Data: map[string]string{"plan": plan},
	}
	if err := c.Client.Create(ctx, cm); apierrors.IsAlreadyExists(err) {
		if err = c.Client.Get(ctx, client.ObjectKeyFromObject(cm), cm); err != nil {
			return err
		}
		if !api.ValidReceipt(cm, plan) {
			return fmt.Errorf("%w: %s", errUtils.ErrOperatorReviewConflict, cm.Name)
		}
	} else if err != nil {
		return err
	}
	return nil
}

// Runner selects a Pod through its AtmosComponent owner in the caller's namespace.
// Pod names are the same run IDs reported in component status.
func (c Cluster) Runner(ctx context.Context, target, run string) (*core.Pod, error) {
	defer perf.Track(nil, "operator.Cluster.Runner")()
	component, err := c.resolveComponent(ctx, target)
	if err != nil {
		return nil, err
	}
	var pods core.PodList
	if err := c.Client.List(ctx, &pods, client.InNamespace(c.Namespace), client.MatchingLabels{"atmos.tools/component-uid": string(component.GetUID())}); err != nil {
		return nil, err
	}
	active, finished := matchingRuns(pods.Items, component, run)
	if len(active) == 0 {
		active = latestFinishedRunners(finished)
	}
	switch len(active) {
	case 0:
		return nil, fmt.Errorf("%w for %s/%s: no matching active or retained run", errUtils.ErrOperatorRunnerMissing, c.Namespace, target)
	case 1:
		return active[0], nil
	default:
		var names []string
		for _, p := range active {
			names = append(names, p.Name)
		}
		slices.Sort(names)
		return nil, fmt.Errorf("%w: select --run from %s", errUtils.ErrInvalidArguments, strings.Join(names, ", "))
	}
}

func matchingRuns(pods []core.Pod, component *unstructured.Unstructured, run string) (active, finished []*core.Pod) {
	for i := range pods {
		p := &pods[i]
		if !isComponentRunner(p, component) || (run != "" && run != p.Name) {
			continue
		}
		switch p.Status.Phase {
		case core.PodSucceeded, core.PodFailed:
			finished = append(finished, p)
		default:
			active = append(active, p)
		}
	}
	return active, finished
}

func isComponentRunner(p *core.Pod, component *unstructured.Unstructured) bool {
	owner := metav1.GetControllerOf(p)
	return owner != nil && owner.APIVersion == api.GroupVersion.String() && owner.Kind == api.Component &&
		owner.Name == component.GetName() && owner.UID == component.GetUID() && p.Namespace == component.GetNamespace()
}

func latestFinishedRunners(finished []*core.Pod) []*core.Pod {
	if len(finished) < 2 {
		return finished
	}
	slices.SortFunc(finished, func(a, b *core.Pod) int { return runnerFinishedAt(b).Compare(runnerFinishedAt(a)) })
	latest := runnerFinishedAt(finished[0])
	for i, p := range finished {
		if !runnerFinishedAt(p).Equal(latest) {
			return finished[:i]
		}
	}
	return finished
}

func runnerFinishedAt(p *core.Pod) time.Time {
	for i := range p.Status.ContainerStatuses {
		s := &p.Status.ContainerStatuses[i]
		if s.Name == "runner" && s.State.Terminated != nil && !s.State.Terminated.FinishedAt.IsZero() {
			return s.State.Terminated.FinishedAt.Time
		}
	}
	return p.CreationTimestamp.Time
}

func (c Cluster) streamRunnerLogs(ctx context.Context, name string, tail *int64, follow bool, stdout io.Writer) error {
	k, err := typedcore.NewForConfig(c.Config)
	if err != nil {
		return err
	}
	return podlogs.Copy(ctx, k.Pods(c.Namespace), name, &core.PodLogOptions{Container: "runner", TailLines: tail, Follow: follow}, stdout)
}

// Logs reads the controller containers owned by this installation across Deployment rollouts.
func (c Cluster) Logs(ctx context.Context, tail *int64, follow bool, out io.Writer) error {
	defer perf.Track(nil, "operator.Cluster.Logs")()
	var deployment apps.Deployment
	if err := c.Client.Get(ctx, c.key(api.OperatorName), &deployment); err != nil {
		return err
	}
	selector, err := metav1.LabelSelectorAsSelector(deployment.Spec.Selector)
	if err != nil {
		return err
	}
	k, err := typedcore.NewForConfig(c.Config)
	if err != nil {
		return err
	}
	selection := podlogs.Selection{LabelSelector: selector.String(), Containers: func(ctx context.Context, p *core.Pod) ([]string, error) {
		return c.controllerContainers(ctx, p, &deployment)
	}}

	return podlogs.Stream(ctx, k.Pods(c.Namespace), selection, podlogs.Options{TailLines: tail, Follow: follow}, out)
}

func (c Cluster) controllerContainers(ctx context.Context, p *core.Pod, deployment *apps.Deployment) ([]string, error) {
	owner := metav1.GetControllerOf(p)
	if p.Namespace != c.Namespace || owner == nil || owner.APIVersion != apps.SchemeGroupVersion.String() || owner.Kind != "ReplicaSet" {
		return nil, nil
	}
	var rs apps.ReplicaSet
	if err := c.Client.Get(ctx, c.key(owner.Name), &rs); err != nil {
		return nil, client.IgnoreNotFound(err)
	}
	if rs.UID != owner.UID || !metav1.IsControlledBy(&rs, deployment) {
		return nil, nil
	}
	for i := range p.Spec.Containers {
		container := &p.Spec.Containers[i]
		if container.Name == "controller" {
			return []string{container.Name}, nil
		}
	}
	return nil, nil
}

// TargetNames returns registered targets in the installation selected by the caller.
func (c Cluster) TargetNames(ctx context.Context, kind string) ([]string, error) {
	defer perf.Track(nil, "operator.Cluster.TargetNames")()
	objects := api.Objects(kind)
	if err := c.Client.List(ctx, objects, client.InNamespace(c.Namespace)); err != nil {
		return nil, err
	}
	names := make([]string, 0, len(objects.Items))
	for _, obj := range objects.Items {
		names = append(names, obj.GetName())
	}
	slices.Sort(names)
	return names, nil
}
