package ci

import (
	"context"
	"fmt"
	"maps"

	errUtils "github.com/cloudposse/atmos/errors"
	authtypes "github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/ci/artifact"
	"github.com/cloudposse/atmos/pkg/ci/plugins/terraform/planfile"
	"github.com/cloudposse/atmos/pkg/ci/plugins/terraform/planfile/adapter"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

// defaultPlanfilePath is where the built-in local store keeps planfiles.
const defaultPlanfilePath = ".atmos/planfiles"

// planfileStoreSelectedMsg is the debug message logged when a store is selected.
const planfileStoreSelectedMsg = "Planfile store selected"

// Log keys for the planfile store selection messages.
const (
	logKeyStoreType   = "type"
	logKeyStoreSource = "source"
)

// PlanfileAuthManagerFactory builds the auth manager that authenticates planfile
// store identities when the caller has none (for example, a component run without
// an identity). It must not log in: identities are authenticated on first use.
type PlanfileAuthManagerFactory func(atmosConfig *schema.AtmosConfiguration) (authtypes.AuthManager, error)

// PlanfileStoreOption configures SelectPlanfileStore.
type PlanfileStoreOption func(*planfileStoreSelection)

// planfileStoreSelection holds the inputs to planfile store selection.
type planfileStoreSelection struct {
	storeName     string
	info          *schema.ConfigAndStacksInfo
	requireUpload bool
	authFactory   PlanfileAuthManagerFactory

	// identityInfo caches the result of storeIdentityInfo, so the auth manager is
	// built at most once per selection.
	identityInfo      *schema.ConfigAndStacksInfo
	identityInfoErr   error
	identityInfoBuilt bool
}

// WithPlanfileStoreName selects a store explicitly (the `--store` flag): a key of
// `components.terraform.planfiles.stores`, or a store type such as `aws/s3`. It
// overrides `default` and `priority`.
func WithPlanfileStoreName(name string) PlanfileStoreOption {
	defer perf.Track(nil, "ci.WithPlanfileStoreName")()

	return func(s *planfileStoreSelection) { s.storeName = name }
}

// WithPlanfileStoreInfo supplies the component's identity and auth manager. A store
// without its own `identity` authenticates with the component's identity, and the
// auth manager authenticates whichever identity applies.
func WithPlanfileStoreInfo(info *schema.ConfigAndStacksInfo) PlanfileStoreOption {
	defer perf.Track(nil, "ci.WithPlanfileStoreInfo")()

	return func(s *planfileStoreSelection) { s.info = info }
}

// WithPlanfileUpload marks the selection as being for an upload. `priority` entries
// then also require upload credentials (GitHub Artifacts needs the Actions runtime
// API; downloads from completed runs can use the API token alone).
func WithPlanfileUpload(requireUpload bool) PlanfileStoreOption {
	defer perf.Track(nil, "ci.WithPlanfileUpload")()

	return func(s *planfileStoreSelection) { s.requireUpload = requireUpload }
}

// WithPlanfileAuthManagerFactory supplies a factory for the auth manager used by
// stores that set their own `identity`. It is used only when a configured store
// has an identity and WithPlanfileStoreInfo supplied no auth manager, so a store
// identity is authenticated even when the component has none.
func WithPlanfileAuthManagerFactory(factory PlanfileAuthManagerFactory) PlanfileStoreOption {
	defer perf.Track(nil, "ci.WithPlanfileAuthManagerFactory")()

	return func(s *planfileStoreSelection) { s.authFactory = factory }
}

// SelectedPlanfileStore is the planfile store SelectPlanfileStore chose, along with
// the options its backend was built from (e.g. `owner`/`repo` for GitHub Artifacts).
type SelectedPlanfileStore struct {
	Store   planfile.Store
	Options artifact.StoreOptions
}

// SelectPlanfileStore selects and constructs the planfile store. It is the single
// selection used by both the CI hooks and the `atmos terraform planfile` commands,
// so both use the same store for the same configuration and environment.
//
// Precedence:
//
//  1. An explicit store (WithPlanfileStoreName): a configured store name, or a store type.
//  2. `components.terraform.planfiles.default`.
//  3. `components.terraform.planfiles.priority`: the first configured entry whose
//     credentials are available (see planfileEnvironmentChecker).
//  4. Environment detection (`ATMOS_PLANFILE_BUCKET`, then GitHub Actions).
//  5. The built-in local store.
//
// Once `default` or `priority` is configured, selection errors are returned rather
// than silently redirecting planfiles to an environment-derived store.
func SelectPlanfileStore(atmosConfig *schema.AtmosConfiguration, opts ...PlanfileStoreOption) (SelectedPlanfileStore, error) {
	defer perf.Track(atmosConfig, "ci.SelectPlanfileStore")()

	sel := planfileStoreSelection{}
	for _, opt := range opts {
		opt(&sel)
	}

	storeOpts, err := selectPlanfileStoreOptions(atmosConfig, &sel)
	if err != nil {
		return SelectedPlanfileStore{}, err
	}

	backend, err := artifact.NewStore(storeOpts)
	if err != nil {
		return SelectedPlanfileStore{}, err
	}

	return SelectedPlanfileStore{Store: adapter.NewStore(backend), Options: storeOpts}, nil
}

// storeIdentityInfo returns the info to authenticate a store's own `identity` with.
// When the caller's info has no auth manager, it adds one built by the auth manager
// factory. Without it, the store identity would have no resolver: a `priority` S3
// store would be treated as unavailable, and an identity-aware backend would fall
// back to the default credential chain.
//
// It is called only for stores that set an identity and can be selected, so a
// failure to build the auth manager never blocks selecting an unrelated store (such
// as an explicit `local/dir`). The result is cached for the selection.
func storeIdentityInfo(atmosConfig *schema.AtmosConfiguration, sel *planfileStoreSelection) (*schema.ConfigAndStacksInfo, error) {
	if sel.identityInfoBuilt {
		return sel.identityInfo, sel.identityInfoErr
	}
	sel.identityInfoBuilt = true
	sel.identityInfo, sel.identityInfoErr = buildStoreIdentityInfo(atmosConfig, sel)
	return sel.identityInfo, sel.identityInfoErr
}

// buildStoreIdentityInfo builds the info for storeIdentityInfo.
func buildStoreIdentityInfo(atmosConfig *schema.AtmosConfiguration, sel *planfileStoreSelection) (*schema.ConfigAndStacksInfo, error) {
	if sel.authFactory == nil || atmosConfig == nil {
		return sel.info, nil
	}
	if sel.info != nil {
		if _, ok := sel.info.AuthManager.(authtypes.AuthManager); ok {
			return sel.info, nil
		}
	}

	manager, err := sel.authFactory(atmosConfig)
	if err != nil {
		return nil, fmt.Errorf(errUtils.ErrWrapFormat, errUtils.ErrFailedToInitializeAuthManager, err)
	}

	// Copy the caller's info so the component's identity still applies to stores
	// without their own identity, without changing the caller's info.
	info := &schema.ConfigAndStacksInfo{}
	if sel.info != nil {
		copied := *sel.info
		info = &copied
	}
	info.AuthManager = manager
	return info, nil
}

// selectableStores returns the configured stores that selection can choose: the
// named store when one is given (an explicit store or `default`), otherwise the
// `priority` entries.
func selectableStores(config *schema.PlanfilesConfig, storeName string) map[string]bool {
	if storeName != "" {
		return map[string]bool{storeName: true}
	}
	selectable := make(map[string]bool, len(config.Priority))
	for _, name := range config.Priority {
		selectable[name] = true
	}
	return selectable
}

// selectPlanfileStoreOptions returns the options of the store to construct.
func selectPlanfileStoreOptions(atmosConfig *schema.AtmosConfiguration, sel *planfileStoreSelection) (artifact.StoreOptions, error) {
	var config schema.PlanfilesConfig
	if atmosConfig != nil {
		config = atmosConfig.Components.Terraform.Planfiles
	}

	// An explicit store overrides configuration.
	if sel.storeName != "" {
		if _, ok := config.Stores[sel.storeName]; ok {
			return configuredStoreOptions(atmosConfig, &config, sel, sel.storeName)
		}
		// Not a configured name: treat it as a store type.
		log.Debug(planfileStoreSelectedMsg, logKeyStoreType, sel.storeName, logKeyStoreSource, "--store")
		storeOpts := artifact.StoreOptions{Type: sel.storeName, Options: map[string]any{}, AtmosConfig: atmosConfig}
		attachIdentity(&storeOpts, sel.info)
		return storeOpts, nil
	}

	// Explicit configuration takes precedence over environment-based detection.
	if config.Default != "" || len(config.Priority) > 0 {
		return configuredStoreOptions(atmosConfig, &config, sel, config.Default)
	}

	// Fall back to environment-based detection.
	if envOpts := detectStoreFromEnv(); envOpts != nil {
		log.Debug(planfileStoreSelectedMsg, logKeyStoreType, envOpts.Type, logKeyStoreSource, "environment")
		envOpts.AtmosConfig = atmosConfig
		attachIdentity(envOpts, sel.info)
		return *envOpts, nil
	}

	// Default to local storage.
	log.Debug(planfileStoreSelectedMsg, logKeyStoreType, "local/dir", logKeyStoreSource, "default")
	return artifact.StoreOptions{
		Type:        "local/dir",
		Options:     map[string]any{"path": defaultPlanfilePath},
		AtmosConfig: atmosConfig,
	}, nil
}

// configuredStoreOptions uses the artifact selector's default/priority contract.
// The store to use directly (an explicit store or `default`) is given by storeName.
// When it is empty, the first available `priority` entry is used. Selection errors must not
// silently redirect plans to an environment-derived store.
func configuredStoreOptions(atmosConfig *schema.AtmosConfiguration, config *schema.PlanfilesConfig, sel *planfileStoreSelection, storeName string) (artifact.StoreOptions, error) {
	stores := make(map[string]artifact.StoreOptions, len(config.Stores))
	checkers := make(map[string]artifact.EnvironmentChecker, len(config.Stores))
	selectable := selectableStores(config, storeName)
	for name, spec := range config.Stores {
		if err := validateStoreIdentity(atmosConfig, name, spec.Identity); err != nil {
			return artifact.StoreOptions{}, err
		}
		// Clone the options so a backend cannot write through into the loaded Atmos
		// configuration, which is shared across every component in a run.
		storeOpts := artifact.StoreOptions{Type: spec.Type, Options: maps.Clone(spec.Options), AtmosConfig: atmosConfig}
		info := sel.info
		// Only a store that can be selected needs its own identity authenticated.
		if spec.Identity != "" && selectable[name] {
			var err error
			if info, err = storeIdentityInfo(atmosConfig, sel); err != nil {
				return artifact.StoreOptions{}, fmt.Errorf("planfile store %q: %w", name, err)
			}
		}
		attachStoreIdentity(&storeOpts, info, spec.Identity)
		stores[name] = storeOpts
		checkers[name] = planfileEnvironmentChecker{options: storeOpts, requireUpload: sel.requireUpload}
	}

	name, err := artifact.SelectStoreName(context.Background(), config.Priority, stores, checkers, storeName)
	if err != nil {
		return artifact.StoreOptions{}, err
	}

	selected := stores[name]
	useDefaultCredentialChain(&selected)
	log.Debug(planfileStoreSelectedMsg, "store", name, logKeyStoreType, selected.Type)
	return selected, nil
}

// useDefaultCredentialChain drops a generic `ambient` identity from an S3 store so the backend
// uses the default AWS credential chain. The generic ambient identity authenticates without an
// AWS auth context, so resolving it through the auth resolver would fail the upload even though
// the runner's own credentials are available.
func useDefaultCredentialChain(opts *artifact.StoreOptions) {
	if opts.Type == "aws/s3" && opts.Identity != "" && isGenericAmbientIdentity(opts.AtmosConfig, opts.Identity) {
		opts.Identity = ""
		opts.Resolver = nil
	}
}
