package operator

import (
	"cmp"
	"context"
	"encoding/json"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/cloudposse/atmos/pkg/policy"
	"github.com/cloudposse/atmos/pkg/policy/admission"
)

const (
	maxConditionMessageBytes     = 32768 // Kubernetes Condition.Message limit.
	reasonPolicyDenied           = "PolicyDenied"
	reasonPolicyEvaluationFailed = "PolicyEvaluationFailed"
)

// runPolicyCondition checks the controller's policy bundle before creating a runner.
// During deletion r.spec is the recorded checkout selected for teardown.
func (r *componentReconciliation) runPolicyCondition(ctx context.Context, deleting bool) *metav1.Condition {
	spec := &r.spec
	action := "apply"
	switch {
	case deleting:
		action = "destroy"
	case spec.PlanOnly || spec.ApprovePlan == "":
		action = "preview"
	}
	input, err := json.Marshal(policy.OperatorRunInput{
		Namespace: r.object.GetNamespace(), Name: r.object.GetName(), Repository: spec.RepositoryRef.Name,
		Stack: spec.Stack, Component: spec.Component, ComponentType: spec.Kind, Revision: spec.Revision,
		ServiceAccount: cmp.Or(spec.ServiceAccountName, "default"), Action: action, ApprovalMode: requestedApprovalMode(spec.ApprovePlan),
	})
	if err == nil {
		err = admission.Check(ctx, &policy.Request{Kind: policy.OperatorRun, Input: input})
	}
	if err == nil {
		return nil
	}
	if violations := policy.Violations(err); len(violations) > 0 {
		// Only publish static policy text. Evaluator diagnostics may contain sensitive values.
		v := violations[0]
		message := strings.TrimSpace("Denied by " + v.RuleID + ". " + v.Reason)
		if len(message) > maxConditionMessageBytes {
			message = strings.ToValidUTF8(message[:maxConditionMessageBytes], "")
		}
		return &metav1.Condition{Status: metav1.ConditionFalse, Reason: reasonPolicyDenied, Message: message}
	}
	return &metav1.Condition{Status: metav1.ConditionFalse, Reason: reasonPolicyEvaluationFailed, Message: "The controller could not evaluate its operator.run policies."}
}

// The CRD accepts an empty value, auto, reviewed, or an explicit plan ID.
func requestedApprovalMode(approvePlan string) string {
	switch approvePlan {
	case "":
		return "pending"
	case "auto", "reviewed":
		return approvePlan
	default:
		return "explicit"
	}
}
