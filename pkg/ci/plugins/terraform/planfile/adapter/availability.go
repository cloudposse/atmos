package adapter

import (
	"context"
	"fmt"
	"os"
	"time"

	errUtils "github.com/cloudposse/atmos/errors"
	awsauth "github.com/cloudposse/atmos/pkg/auth/cloud/aws"
	"github.com/cloudposse/atmos/pkg/ci/plugins/terraform/planfile"
	"github.com/cloudposse/atmos/pkg/perf"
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
// requireUpload marks an upload: GitHub Artifacts uploads need the Actions runtime
// API, while downloads from completed runs can use the REST API token alone.
func CredentialsAvailable(ctx context.Context, opts *planfile.StoreOptions, requireUpload bool) bool {
	defer perf.Track(nil, "adapter.CredentialsAvailable")()

	switch opts.Type {
	case planfile.GitHubStoreType:
		hasToken := os.Getenv("ATMOS_CI_GITHUB_TOKEN") != "" || os.Getenv("GITHUB_TOKEN") != "" || os.Getenv("GH_TOKEN") != ""
		return hasToken && (!requireUpload ||
			(os.Getenv("ACTIONS_RUNTIME_TOKEN") != "" && os.Getenv("ACTIONS_RESULTS_URL") != ""))
	case planfile.S3StoreType:
		// Atmos resolves an explicitly selected identity when the backend is used.
		// Ambient credentials must not override or exclude that identity.
		if opts.Identity != "" {
			return true
		}
		return ambientAWSCredentials(ctx)
	default:
		return true
	}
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
	return func(source planfile.StoreSource, opts *planfile.StoreOptions) error {
		return CheckPriorityAvailability(source, opts, requireUpload)
	}
}
