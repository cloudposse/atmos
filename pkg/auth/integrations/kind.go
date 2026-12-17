package integrations

import (
	"fmt"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

// RequireKind returns the integration named name from configured, and an error when it is not
// configured or is not of the given kind. Commands that run one kind of integration (for example
// `atmos aws eks update-kubeconfig --integration`) call it before executing, so a name that
// refers to another kind (an aws/ecr login, say) is rejected instead of being run.
func RequireKind(configured map[string]schema.Integration, name, kind string) (*schema.Integration, error) {
	integration, ok := configured[name]
	if !ok {
		return nil, fmt.Errorf(errUtils.ErrWrapWithNameFormat, errUtils.ErrIntegrationNotFound, name)
	}
	if integration.Kind != kind {
		return nil, errUtils.Build(errUtils.ErrIntegrationWrongKind).
			WithExplanationf("Integration '%s' is of kind %q, but this command only runs %s integrations", name, integration.Kind, kind).
			WithHintf("Pass the name of a `kind: %s` integration from `auth.integrations`", kind).
			WithContext("integration", name).
			WithContext("kind", integration.Kind).
			WithExitCode(2).
			Err()
	}
	return &integration, nil
}
