package planfile

import (
	"fmt"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth"
	authtypes "github.com/cloudposse/atmos/pkg/auth/types"
	_ "github.com/cloudposse/atmos/pkg/ci/artifact/github" // Register github artifact store.
	_ "github.com/cloudposse/atmos/pkg/ci/artifact/local"  // Register local artifact store.
	_ "github.com/cloudposse/atmos/pkg/ci/artifact/s3"     // Register s3 artifact store.
	"github.com/cloudposse/atmos/pkg/ci/plugins/terraform/planfile"
	"github.com/cloudposse/atmos/pkg/ci/plugins/terraform/planfile/adapter"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/store"
	"github.com/cloudposse/atmos/pkg/store/authbridge"
)

// newAuthManager builds the auth manager used to authenticate store identities. It does
// not log in: identities are authenticated when the backend first uses them. Indirected
// so tests can avoid touching the credential store.
var newAuthManager = auth.NewDefaultManager

// newIdentityResolver bridges an auth manager into identity-aware artifact backends.
// Indirected so tests can capture the identity a backend resolves with.
var newIdentityResolver = func(manager authtypes.AuthManager, identity string) store.AuthContextResolver {
	return authbridge.NewResolver(manager, &schema.ConfigAndStacksInfo{Identity: identity})
}

// createStore creates a planfile store from configuration.
// Precedence: explicit --store flag > `planfiles.default` > `planfiles.priority` >
// a single named store > environment detection > local storage.
func createStore(atmosConfig *schema.AtmosConfiguration, storeName string) (planfile.Store, error) {
	store, _, err := resolveStore(atmosConfig, storeName, false)
	return store, err
}

// createUploadStore creates a planfile store for an upload. Uploads have stricter
// credential requirements for some backends (GitHub Artifacts needs the Actions
// runtime API), so `priority` entries that cannot upload are skipped.
func createUploadStore(atmosConfig *schema.AtmosConfiguration, storeName string) (planfile.Store, error) {
	store, _, err := resolveStore(atmosConfig, storeName, true)
	return store, err
}

// resolveStore constructs the planfile store and also returns the candidate it was
// built from, so callers that need the resolved backend options (e.g. `list`, which
// reads owner/repo for its GitHub columns) see the store actually in use rather than
// re-deriving the selection.
//
// `priority` entries whose credentials are missing are skipped with the same check
// the CI hooks use, so the CLI and CI select the same store.
func resolveStore(atmosConfig *schema.AtmosConfiguration, storeName string, requireUpload bool) (planfile.Store, planfile.StoreCandidate, error) {
	defer perf.Track(atmosConfig, "planfile.resolveStore")()

	candidates, err := planfile.ResolveStoreCandidates(atmosConfig, storeName)
	if err != nil {
		return nil, planfile.StoreCandidate{}, err
	}

	if err := adapter.ValidateStoreIdentities(atmosConfig); err != nil {
		return nil, planfile.StoreCandidate{}, err
	}

	return adapter.NewStoreFromCandidates(candidates, cliStoreDecorator(atmosConfig, requireUpload))
}

// cliStoreDecorator authenticates a store's configured identity and applies the
// credential checks the CI hooks use. Without a resolver, an identity-aware backend
// silently falls back to the default AWS credential chain and ignores the identity.
func cliStoreDecorator(atmosConfig *schema.AtmosConfiguration, requireUpload bool) adapter.StoreDecorator {
	var manager authtypes.AuthManager

	return func(source planfile.StoreSource, opts *planfile.StoreOptions) error {
		if opts.Identity != "" {
			// Build the manager once, and only when a candidate needs it.
			if manager == nil {
				var err error
				manager, err = newAuthManager(&atmosConfig.Auth, atmosConfig.CliConfigPath)
				if err != nil {
					return fmt.Errorf(errUtils.ErrWrapFormat, errUtils.ErrFailedToInitializeAuthManager, err)
				}
			}
			opts.Resolver = newIdentityResolver(manager, opts.Identity)
		}

		return adapter.CheckPriorityAvailability(source, opts, requireUpload)
	}
}
