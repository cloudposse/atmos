package autherrors

import (
	"errors"
	"net/http"

	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
)

// accessDeniedCodes are the AWS API error codes that mean the request was understood and
// refused because the caller's credentials are not allowed to perform it.
var accessDeniedCodes = map[string]struct{}{
	"AccessDenied":          {},
	"AccessDeniedException": {},
	"Forbidden":             {},
	"AllAccessDisabled":     {},
}

// IsAccessFailure reports whether an AWS call failed because the current environment cannot
// use its credentials for the request, as opposed to a defect in the request itself. It is an
// allow-list:
//
//   - access denied (an access-denied API error code, or any HTTP 403 response), including an
//     `sts:AssumeRole` refused while resolving a role;
//   - credentials Normalize marks with ErrAuthenticationUnavailable (expired, invalid, empty);
//   - a named shared-config profile that is not configured on this machine.
//
// A credential chain that finds nothing at all, throttling, network errors, and service or
// request errors are not access failures. Callers decide whether an access failure is fatal.
func IsAccessFailure(err error) bool {
	defer perf.Track(nil, "autherrors.IsAccessFailure")()

	if err == nil {
		return false
	}
	if errors.Is(Normalize(err), errUtils.ErrAuthenticationUnavailable) {
		return true
	}
	var missingProfile config.SharedConfigProfileNotExistError
	if errors.As(err, &missingProfile) {
		return true
	}
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		if _, denied := accessDeniedCodes[apiErr.ErrorCode()]; denied {
			return true
		}
	}
	var respErr *smithyhttp.ResponseError
	return errors.As(err, &respErr) && respErr.HTTPStatusCode() == http.StatusForbidden
}
