package terraform_backend

import (
	"errors"
	"net/http"

	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth/cloud/aws/autherrors"
)

// s3AccessDeniedCodes are the S3/STS API error codes that mean the request was understood and
// refused because the caller's credentials are not allowed to perform it.
var s3AccessDeniedCodes = map[string]struct{}{
	"AccessDenied":          {},
	"AccessDeniedException": {},
	"Forbidden":             {},
	"AllAccessDisabled":     {},
}

// classifyS3StateAccessError marks an S3 state-read failure with ErrTerraformStateInaccessible
// when, and only when, it is on the allow-list of failures that are expected in a multi-account
// layout:
//
//   - access denied (an `AccessDenied` API error code, or any HTTP 403 response), including
//     an `sts:AssumeRole` that is refused while resolving the backend's role;
//   - credentials that are missing, expired, or invalid (anything autherrors.Normalize marks
//     with ErrAuthenticationUnavailable);
//   - an AWS profile the backend or component names that is not configured on this machine.
//
// Everything else — throttling, network errors, a wrong region, an SSE-C mismatch — is
// returned with its chain unchanged, so it stays fatal in every error mode. The original
// cause is always preserved for errors.Is/As.
func classifyS3StateAccessError(err error) error {
	if err == nil || errors.Is(err, errUtils.ErrTerraformStateInaccessible) {
		return err
	}
	normalized := autherrors.Normalize(err)
	if isS3StateAccessFailure(normalized) {
		return errUtils.JoinPreservingHints(errUtils.ErrTerraformStateInaccessible, normalized)
	}
	return normalized
}

func isS3StateAccessFailure(err error) bool {
	if errors.Is(err, errUtils.ErrAuthenticationUnavailable) {
		return true
	}
	var missingProfile config.SharedConfigProfileNotExistError
	if errors.As(err, &missingProfile) {
		return true
	}
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		if _, denied := s3AccessDeniedCodes[apiErr.ErrorCode()]; denied {
			return true
		}
	}
	var respErr *smithyhttp.ResponseError
	return errors.As(err, &respErr) && respErr.HTTPStatusCode() == http.StatusForbidden
}
