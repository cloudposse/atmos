package ci

import (
	"context"
	"os"
	"strings"
	"time"

	awsauth "github.com/cloudposse/atmos/pkg/auth/cloud/aws"
	authtypes "github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/ci/artifact"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

const planfileCredentialLookupTimeout = 2 * time.Second

// planfileEnvironmentChecker checks credential availability before selecting a
// priority entry. Explicit defaults bypass these checks in artifact.SelectStore.
// This does not probe bucket permissions or retry uploads in another store.
type planfileEnvironmentChecker struct {
	options       artifact.StoreOptions
	requireUpload bool
}

func (c planfileEnvironmentChecker) IsAvailable(ctx context.Context) bool {
	defer perf.Track(nil, "ci.planfileEnvironmentChecker.IsAvailable")()
	switch c.options.Type {
	case "github/artifacts":
		hasToken := os.Getenv("ATMOS_CI_GITHUB_TOKEN") != "" || os.Getenv("GITHUB_TOKEN") != "" || os.Getenv("GH_TOKEN") != ""
		// Uploads need the Actions runtime API; completed-run downloads can use REST.
		return hasToken && (!c.requireUpload ||
			(os.Getenv("ACTIONS_RUNTIME_TOKEN") != "" && os.Getenv("ACTIONS_RESULTS_URL") != ""))
	case "aws/s3":
		// Atmos resolves an explicitly selected identity when the backend is used.
		// Ambient credentials must not override or exclude that identity. The identity
		// only helps if it can produce AWS credentials and a resolver is attached to
		// authenticate it; otherwise S3 would be selected and then fail on its first
		// request instead of letting selection continue to the next priority entry.
		if c.options.Identity != "" {
			if c.options.Resolver == nil {
				return false
			}
			// A generic `ambient` identity passes the runner's environment through, so it yields
			// AWS credentials exactly when the default AWS credential chain does.
			if isGenericAmbientIdentity(c.options.AtmosConfig, c.options.Identity) {
				return ambientAWSCredentialsAvailable(ctx)
			}
			return isAWSIdentity(c.options.AtmosConfig, c.options.Identity)
		}
		return ambientAWSCredentialsAvailable(ctx)
	default:
		return true
	}
}

func ambientAWSCredentialsAvailable(ctx context.Context) bool {
	// Bound SDK credential-process/metadata lookups during priority selection.
	ctx, cancel := context.WithTimeout(ctx, planfileCredentialLookupTimeout)
	defer cancel()
	_, err := awsauth.LoadDefaultAWSCredentials(ctx)
	return err == nil
}

// isGenericAmbientIdentity reports whether identity is defined in auth.identities with the
// cloud-agnostic `ambient` kind.
func isGenericAmbientIdentity(atmosConfig *schema.AtmosConfiguration, identity string) bool {
	if atmosConfig == nil {
		return false
	}
	spec, ok := atmosConfig.Auth.Identities[identity]
	return ok && spec.Kind == authtypes.IdentityKindAmbient
}

// isAWSIdentity reports whether identity is defined in auth.identities with an AWS
// kind (e.g. `aws/permission-set`, `aws/assume-role`), i.e. one that yields AWS
// credentials.
func isAWSIdentity(atmosConfig *schema.AtmosConfiguration, identity string) bool {
	if atmosConfig == nil {
		return false
	}
	spec, ok := atmosConfig.Auth.Identities[identity]
	return ok && strings.HasPrefix(spec.Kind, "aws/")
}
