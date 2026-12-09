package operator

import "errors"

var (
	errOperatorConfig      = errors.New("operator requires a namespace and runner image")
	errRepositoryURL       = errors.New("repository requires an HTTP(S) or Git URL without embedded credentials")
	errGitHTTPS            = errors.New("basic authentication for Git requires HTTPS")
	errSourceCommit        = errors.New("invalid source commit")
	errGitResponse         = errors.New("invalid Git reference response")
	errGitCredentials      = errors.New("repository Secret requires kubernetes.io/basic-auth username and password")
	errMissingRef          = errors.New("remote did not advertise Git ref")
	errSourceRevision      = errors.New("invalid source revision")
	errCheckoutRevision    = errors.New("checkout revision mismatch")
	errPreviewFailed       = errors.New("preview failed")
	errReviewConflict      = errors.New("conflicting review receipt")
	errEmbeddedDeployment  = errors.New("invalid embedded operator deployment")
	errPlanID              = errors.New("invalid plan ID")
	errAmbiguousComponent  = errors.New("multiple components match, use the Kubernetes object name")
	errComponentMissing    = errors.New("component not found")
	errPendingPlan         = errors.New("component has no current pending plan")
	errGraphComponent      = errors.New("component absent from Atmos graph")
	errAmbiguousDependency = errors.New("ambiguous dependency")
	errFailedDependency    = errors.New("dependency failed")
)
