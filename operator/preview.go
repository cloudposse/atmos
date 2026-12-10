package operator

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
)

var planID = regexp.MustCompile("^plan-[a-f0-9]{64}$")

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
	preview := object(Component)
	preview.SetNamespace(c.Namespace)
	preview.SetGenerateName("branch-plan-")
	preview.SetLabels(map[string]string{"atmos.tools/preview": "true"})
	preview.Object[specField] = map[string]any{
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
	if s.RunReason == reasonSkipped {
		_, err = fmt.Fprintf(out, "Skipped disabled component %s in stack %s.\n", args[3], args[2])
		return err
	}
	if s.RunReason != "PendingApproval" || !planID.MatchString(s.Plan) {
		return fmt.Errorf("%w: %s ended with %s", errUtils.ErrOperatorPreviewFailed, preview.GetName(), s.RunReason)
	}
	if err := c.storeReceipt(ctx, s.Plan); err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, s.Plan)
	return err
}

func (c Cluster) waitPreview(ctx context.Context, preview *unstructured.Unstructured) (status, error) {
	var s status
	err := wait.PollUntilContextTimeout(ctx, time.Second, 31*time.Minute, true, func(ctx context.Context) (bool, error) {
		if err := c.Client.Get(ctx, client.ObjectKeyFromObject(preview), preview); err != nil {
			return false, err
		}
		v, err := field[status](preview, "status")
		s = v
		if cond := meta.FindStatusCondition(s.Conditions, "Ready"); cond != nil && cond.ObservedGeneration == preview.GetGeneration() {
			switch cond.Reason {
			case "RepositoryMissing", "SourceStale", "ReconcileFailed", "StackSuspended", reasonPolicyDenied, reasonPolicyEvaluationFailed:
				return false, fmt.Errorf("%w: %s: %s", errUtils.ErrOperatorPreviewFailed, preview.GetName(), cond.Message)
			}
		}
		return s.FinishedRun != "" && s.FinishedGeneration == preview.GetGeneration(), err
	})
	return s, err
}

func (c Cluster) writeSummary(ctx context.Context, s *status, args []string, file string) error {
	if file == "" {
		file = podEnv.GetString("GITHUB_STEP_SUMMARY")
	}
	if file == "" {
		return nil
	}
	k, err := kubernetes.NewForConfig(c.Config)
	if err != nil {
		return err
	}
	logs, err := k.CoreV1().Pods(c.Namespace).GetLogs(s.FinishedRun, &core.PodLogOptions{Container: "runner"}).DoRaw(ctx)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(filepath.Dir(file))
	if err != nil {
		return err
	}
	defer root.Close()
	f, err := root.OpenFile(filepath.Base(file), os.O_APPEND|os.O_CREATE|os.O_WRONLY, privateFileMode)
	if err != nil {
		return err
	}
	clean := regexp.MustCompile("\x1b\\[[0-9;]*[mK]").ReplaceAllString(string(logs), "")
	plan := s.Plan
	if s.RunReason == reasonSkipped {
		plan = "Skipped (component disabled)"
	}
	_, err = fmt.Fprintf(f, "### Atmos branch plan\n\n    Revision: %s\n    Stack: %s\n    Component: %s\n    Plan: %s\n\n    %s\n", args[1], args[2], args[3], plan, strings.ReplaceAll(clean, "\n", "\n    "))
	closeErr := f.Close()
	if err != nil {
		return err
	}
	return closeErr
}

func (c Cluster) storeReceipt(ctx context.Context, plan string) error {
	cm := &core.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name: receiptName(plan), Namespace: c.Namespace,
			Labels: map[string]string{"atmos.tools/review": "true"},
		},
		Immutable: ptr.To(true), Data: map[string]string{"plan": plan},
	}
	if err := c.Client.Create(ctx, cm); apierrors.IsAlreadyExists(err) {
		if err = c.Client.Get(ctx, client.ObjectKeyFromObject(cm), cm); err != nil {
			return err
		}
		if !validReceipt(cm, plan) {
			return fmt.Errorf("%w: %s", errUtils.ErrOperatorReviewConflict, cm.Name)
		}
	} else if err != nil {
		return err
	}
	return nil
}
