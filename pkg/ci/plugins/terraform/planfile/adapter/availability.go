package adapter

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	errUtils "github.com/cloudposse/atmos/errors"
	awsauth "github.com/cloudposse/atmos/pkg/auth/cloud/aws"
	"github.com/cloudposse/atmos/pkg/ci/plugins/terraform/planfile"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

const credentialLookupTimeout = 2 * time.Second

// ambientAWSCredentials reports whether the default AWS credential chain yields
// credentials. It is indirected so tests can avoid real credential lookups.
var ambientAWSCredentials = func(ctx context.Context) bool {
	// Bound SDK credential-process/metadata lookups during priority selection.
	ctx, cancel := context.WithTimeout(ctx, credentialLookupTimeout)
	defer cancel()
	_, err := awsauth.LoadDefaultAWSCredentials(ctx)
	return err == nil
}

// CredentialsAvailable reports whether the credentials a store needs are present in
// this environment. It does not probe remote permissions (e.g. bucket access).
//
// Set requireUpload for an upload: GitHub Artifacts uploads need the Actions runtime
// API, while downloads from completed runs can use the REST API token alone.
func CredentialsAvailable(ctx context.Context, opts *planfile.StoreOptions, requireUpload bool) bool {
	defer perf.Track(nil, "adapter.CredentialsAvailable")()

	switch opts.Type {
	case planfile.GitHubStoreType:
		hasToken := os.Getenv("ATMOS_CI_GITHUB_TOKEN") != "" || os.Getenv("GITHUB_TOKEN") != "" || os.Getenv("GH_TOKEN") != ""
		return hasToken && (!requireUpload ||
			(os.Getenv("ACTIONS_RUNTIME_TOKEN") != "" && os.Getenv("ACTIONS_RESULTS_URL") != ""))
	case planfile.S3StoreType:
		// Atmos resolves an attached identity when the backend is used, so ambient
		// credentials must not override or exclude it. The identity only helps if it
		// can produce AWS credentials and a resolver is attached to authenticate it;
		// otherwise S3 would be selected and then fail on its first request.
		if opts.Identity != "" {
			return opts.Resolver != nil && isAWSIdentity(opts.AtmosConfig, opts.Identity)
		}
		return ambientAWSCredentials(ctx)
	default:
		return true
	}
}

// isAWSIdentity reports whether identity is defined in auth.identities with an AWS kind
// (e.g. `aws/permission-set`, `aws/assume-role`), i.e. one that yields AWS credentials.
func isAWSIdentity(atmosConfig *schema.AtmosConfiguration, identity string) bool {
	if atmosConfig == nil {
		return false
	}
	spec, ok := atmosConfig.Auth.Identities[identity]
	return ok && strings.HasPrefix(spec.Kind, "aws/")
}

// ValidateStoreIdentities rejects any configured planfile store whose identity is not
// defined in auth.identities. Without this, a typo'd identity would still create the
// store and only fail during a later upload or download - after the plan work has run.
// Validating at store creation surfaces the mistake immediately with a message that
// names the store and the identity.
func ValidateStoreIdentities(atmosConfig *schema.AtmosConfiguration) error {
	defer perf.Track(atmosConfig, "adapter.ValidateStoreIdentities")()

	if atmosConfig == nil {
		return nil
	}
	for name, spec := range atmosConfig.Components.Terraform.Planfiles.Stores {
		if spec.Identity == "" {
			continue
		}
		if _, ok := atmosConfig.Auth.Identities[spec.Identity]; !ok {
			return fmt.Errorf("%w: planfile store %q references identity %q, which is not defined in auth.identities",
				errUtils.ErrIdentityNotInConfig, name, spec.Identity)
		}
	}
	return nil
}

// CheckPriorityAvailability rejects a `priority` candidate whose credentials are not
// available, so selection moves on to the next entry. Other candidates pass: a store
// named by `--store`, `default`, or as the only configured store is used as-is, so a
// missing credential surfaces as an error instead of a silent switch.
func CheckPriorityAvailability(source planfile.StoreSource, opts *planfile.StoreOptions, requireUpload bool) error {
	defer perf.Track(nil, "adapter.CheckPriorityAvailability")()

	if source != planfile.StoreSourcePriority {
		return nil
	}
	if !CredentialsAvailable(context.Background(), opts, requireUpload) {
		return fmt.Errorf("%w: credentials for %s are not available in this environment",
			errUtils.ErrPlanfileStoreUnavailable, opts.Type)
	}
	return nil
}

// AvailabilityDecorator returns a StoreDecorator that applies CheckPriorityAvailability.
// The CI hooks and the `atmos terraform planfile` commands share it so both select the
// same store for the same configuration and environment.
func AvailabilityDecorator(requireUpload bool) StoreDecorator {
	defer perf.Track(nil, "adapter.AvailabilityDecorator")()

	return func(source planfile.StoreSource, opts *planfile.StoreOptions) error {
		return CheckPriorityAvailability(source, opts, requireUpload)
	}
}
