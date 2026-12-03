package planfile

import (
	"github.com/cloudposse/atmos/pkg/auth"
	authtypes "github.com/cloudposse/atmos/pkg/auth/types"
	"github.com/cloudposse/atmos/pkg/ci"
	"github.com/cloudposse/atmos/pkg/ci/plugins/terraform/planfile"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

// newAuthManager builds the auth manager that authenticates planfile store
// identities. It does not log in: an identity is authenticated when the store first
// uses it. Indirected so tests can avoid the real credential store.
var newAuthManager = auth.NewDefaultManager

// createStore creates the planfile store for reading (download, show, list, delete).
func createStore(atmosConfig *schema.AtmosConfiguration, storeName string) (planfile.Store, error) {
	selected, err := selectStore(atmosConfig, storeName, false)
	return selected.Store, err
}

// createUploadStore creates the planfile store for an upload. `priority` entries
// that cannot upload (GitHub Artifacts without the Actions runtime API) are skipped.
func createUploadStore(atmosConfig *schema.AtmosConfiguration, storeName string) (planfile.Store, error) {
	selected, err := selectStore(atmosConfig, storeName, true)
	return selected.Store, err
}

// selectStore selects the planfile store with the same selection the CI hooks use
// (ci.SelectPlanfileStore), so the CLI and CI agree for the same configuration:
// `--store` > `planfiles.default` > `planfiles.priority` > environment > local.
func selectStore(atmosConfig *schema.AtmosConfiguration, storeName string, requireUpload bool) (ci.SelectedPlanfileStore, error) {
	defer perf.Track(atmosConfig, "planfile.selectStore")()

	return ci.SelectPlanfileStore(
		atmosConfig,
		ci.WithPlanfileStoreName(storeName),
		ci.WithPlanfileAuthManagerFactory(storeAuthManager),
		ci.WithPlanfileUpload(requireUpload),
	)
}

// storeAuthManager builds the auth manager for stores that set an `identity`.
// Without one, an identity-aware backend falls back to the default credential
// chain and ignores the identity.
func storeAuthManager(atmosConfig *schema.AtmosConfiguration) (authtypes.AuthManager, error) {
	return newAuthManager(&atmosConfig.Auth, atmosConfig.CliConfigPath)
}
