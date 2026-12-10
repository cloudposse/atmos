package terraform_backend

import (
	"errors"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth/cloud/aws/autherrors"
)

// classifyS3StateAccessError marks an S3 state-read failure with ErrTerraformStateInaccessible
// when, and only when, it is on the allow-list of failures that are expected in a multi-account
// layout. autherrors.IsAccessFailure owns the AWS-specific matching:
//
//   - access denied (an `AccessDenied` API error code, or any HTTP 403 response), including
//     an `sts:AssumeRole` that is refused while resolving the backend's role;
//   - credentials that are expired, invalid, or empty (anything autherrors.Normalize marks
//     with ErrAuthenticationUnavailable);
//   - an AWS profile the backend or component names that is not configured on this machine.
//
// Everything else — throttling, network errors, a wrong region, an SSE-C mismatch, a
// credential chain that finds nothing — is returned with its chain unchanged, so it stays
// fatal in every error mode. The original cause is always preserved for errors.Is/As.
func classifyS3StateAccessError(err error) error {
	if err == nil || errors.Is(err, errUtils.ErrTerraformStateInaccessible) {
		return err
	}
	normalized := autherrors.Normalize(err)
	if autherrors.IsAccessFailure(normalized) {
		return errUtils.JoinPreservingHints(errUtils.ErrTerraformStateInaccessible, normalized)
	}
	return normalized
}
