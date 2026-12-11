package kubernetes

import "github.com/cloudposse/atmos/pkg/kube/manifest"

const (
	dirPerm      = 0o755
	filePerm     = 0o600
	fieldManager = manifest.FieldManager
)

type (
	sdkClient    = manifest.Client
	objectResult = manifest.Result
)

func newSDKClient() (*sdkClient, error) { return manifest.NewDefaultClient() }
