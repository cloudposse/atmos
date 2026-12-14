package user

import (
	"github.com/spf13/cobra"

	"github.com/cloudposse/atmos/cmd/internal"
	"github.com/cloudposse/atmos/pkg/perf"
)

// AuthUserCmd groups user-related auth commands.
var AuthUserCmd = &cobra.Command{
	Use:   "user",
	Short: "Manage cloud provider credentials in the configured keyring",
	Long: `Store and manage user credentials in the keyring backend configured by auth.keyring
(or ATMOS_KEYRING_TYPE). With the default system type, that is the OS keychain; the file
type uses an encrypted keyring file, and the memory type does not persist credentials.
These credentials are used by Atmos to authenticate with cloud providers
(e.g. AWS IAM). Currently, only AWS IAM user credentials are supported.`,
	FParseErrWhitelist: struct{ UnknownFlags bool }{UnknownFlags: false},
}

func init() {
	defer perf.Track(nil, "auth.user.init")()

	// Subcommands are added in their respective init() functions.
	internal.RegisterCommandMetadata(
		AuthUserCmd,
		internal.WithDocumentationURL("https://atmos.tools/cli/commands/auth/user"),
	)
}
