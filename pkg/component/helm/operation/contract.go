// Package operation defines the flags and results shared by the Helm CLI and its callers.
package operation

const (
	ReviewDigestFileFlag    = "review-digest-file"
	RequireReviewDigestFlag = "require-review-digest"
	OperationResultFileFlag = "operation-result-file"
	OperationCompleted      = "completed"
	OperationSkipped        = "skipped"
)
