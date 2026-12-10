package helm

import (
	"context"
	"fmt"
	"path/filepath"
	"time"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/component/output"
	"github.com/cloudposse/atmos/pkg/component/output/sourceauth"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/perf"
)

// Output keys of a Helm component (FR-002).
const (
	OutputKeyRelease   = "release"
	OutputKeyNamespace = "namespace"
	OutputKeyRevision  = "revision"
)

// releaseLookup asks the cluster for a deployed release. It returns found=false when the release does
// not exist. It is a function type so tests need no cluster.
type releaseLookup func(name, namespace string) (revision int, found bool, err error)

// outputReader reads the outputs of a Helm component from its cluster (FR-007).
type outputReader struct {
	lookup releaseLookup
}

// NewOutputReader returns the Helm output reader that asks the given lookup.
func NewOutputReader(lookup releaseLookup) output.Reader {
	return &outputReader{lookup: lookup}
}

func init() {
	output.Register(cfg.HelmComponentType, NewOutputReader(clusterReleaseLookup))
}

// clusterReleaseLookup reads the deployed release from the cluster that the Kubernetes configuration
// in the environment selects.
func clusterReleaseLookup(name, namespace string) (int, bool, error) {
	deployed, err := getDeployedRelease(name, namespace)
	if err != nil {
		return 0, false, err
	}
	if deployed == nil {
		return 0, false, nil
	}
	return deployed.Version, true, nil
}

// ReleaseRevision reads the revision of a deployed release from the cluster that the Kubernetes
// configuration selects. found is false when the release does not exist. Helmfile releases are Helm
// releases, so the Helmfile reader uses it too.
func ReleaseRevision(name, namespace string) (revision int, found bool, err error) {
	defer perf.Track(nil, "helm.ReleaseRevision")()

	return clusterReleaseLookup(name, namespace)
}

// Contract returns the keys of a Helm component. All three identify the deployed release.
func (r *outputReader) Contract() output.Contract {
	return output.Contract{
		Type:        cfg.HelmComponentType,
		Identifying: []string{OutputKeyRelease, OutputKeyNamespace, OutputKeyRevision},
	}
}

// Read asks the cluster for the release that the component declares. A release that is not deployed
// is reported as ErrOutputNotFound; any other failure, such as an unreachable cluster, is returned as is.
func (r *outputReader) Read(ctx context.Context, req *output.Request) (output.Set, error) {
	defer perf.Track(req.AtmosConfig, "helm.outputReader.Read")()

	releaseName := stringField(req.Section, "name")
	if releaseName == "" {
		releaseName = filepath.Base(req.Ref.Component)
	}
	namespace := resolveNamespace(req.Section)

	// The cluster is reached with the identity of the source component (FR-007d).
	var (
		revision int
		found    bool
	)
	err := sourceauth.Run(ctx, req, func() error {
		var lookupErr error
		revision, found, lookupErr = r.lookup(releaseName, namespace)
		return lookupErr
	})
	if err != nil {
		return output.Set{}, fmt.Errorf("read release %q in namespace %q of component %q in stack %q: %w",
			releaseName, namespace, req.Ref.Component, req.Ref.Stack, err)
	}
	if !found {
		return output.Set{}, fmt.Errorf("%w: release %q is not deployed in namespace %q (component %q in stack %q)",
			errUtils.ErrOutputNotFound, releaseName, namespace, req.Ref.Component, req.Ref.Stack)
	}

	return output.Set{
		Component: req.Ref.Component,
		Stack:     req.Ref.Stack,
		Type:      cfg.HelmComponentType,
		Values: map[string]output.Value{
			OutputKeyRelease:   {Value: releaseName, Kind: output.KeyIdentifying},
			OutputKeyNamespace: {Value: namespace, Kind: output.KeyIdentifying},
			OutputKeyRevision:  {Value: revision, Kind: output.KeyIdentifying},
		},
		ReadAt: time.Now(),
	}, nil
}
