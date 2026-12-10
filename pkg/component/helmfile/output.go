// Package helmfile reads the outputs of a Helmfile component for the output contract.
package helmfile

import (
	"context"
	"fmt"
	"path/filepath"
	"time"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/component/helm"
	"github.com/cloudposse/atmos/pkg/component/output"
	"github.com/cloudposse/atmos/pkg/component/output/sourceauth"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/perf"
)

// Output keys of a Helmfile component (FR-002). They are the keys of a Helm component.
const (
	OutputKeyRelease   = "release"
	OutputKeyNamespace = "namespace"
	OutputKeyRevision  = "revision"
)

// Names of the keys that declare which release of the helmfile the component publishes. Atmos does
// not parse the user's helmfile, so the component names the release it exposes.
const (
	outputSectionName = "output"
	releaseKey        = "release"
	namespaceKey      = "namespace"
	defaultNamespace  = "default"
)

// releaseLookup asks the cluster for a deployed release. It is a function type so tests need no cluster.
type releaseLookup func(name, namespace string) (revision int, found bool, err error)

// outputReader reads the outputs of a Helmfile component from its cluster (FR-007).
type outputReader struct {
	lookup releaseLookup
}

// NewOutputReader returns the Helmfile output reader that asks the given lookup.
func NewOutputReader(lookup releaseLookup) output.Reader {
	return &outputReader{lookup: lookup}
}

func init() {
	output.Register(cfg.HelmfileComponentType, NewOutputReader(helm.ReleaseRevision))
}

// Contract returns the keys of a Helmfile component. All three identify the deployed release.
func (r *outputReader) Contract() output.Contract {
	return output.Contract{
		Type:        cfg.HelmfileComponentType,
		Identifying: []string{OutputKeyRelease, OutputKeyNamespace, OutputKeyRevision},
	}
}

// Read asks the cluster for the release that the component declares in `output.release`. The release
// name defaults to the last path segment of the component, and the namespace to `output.namespace`,
// then `vars.namespace`, then "default".
func (r *outputReader) Read(ctx context.Context, req *output.Request) (output.Set, error) {
	defer perf.Track(req.AtmosConfig, "helmfile.outputReader.Read")()

	declared, _ := req.Section[outputSectionName].(map[string]any)
	release, _ := declared[releaseKey].(string)
	if release == "" {
		release = filepath.Base(req.Ref.Component)
	}
	namespace := resolveNamespace(req.Section, declared)

	// The cluster is reached with the identity of the source component (FR-007d).
	var (
		revision int
		found    bool
	)
	err := sourceauth.Run(ctx, req, func() error {
		var lookupErr error
		revision, found, lookupErr = r.lookup(release, namespace)
		return lookupErr
	})
	if err != nil {
		return output.Set{}, fmt.Errorf("read release %q in namespace %q of component %q in stack %q: %w",
			release, namespace, req.Ref.Component, req.Ref.Stack, err)
	}
	if !found {
		return output.Set{}, fmt.Errorf("%w: release %q is not deployed in namespace %q (component %q in stack %q); declare the release with `output.release` on the component if its name differs",
			errUtils.ErrOutputNotFound, release, namespace, req.Ref.Component, req.Ref.Stack)
	}

	return output.Set{
		Component: req.Ref.Component,
		Stack:     req.Ref.Stack,
		Type:      cfg.HelmfileComponentType,
		Values: map[string]output.Value{
			OutputKeyRelease:   {Value: release, Kind: output.KeyIdentifying},
			OutputKeyNamespace: {Value: namespace, Kind: output.KeyIdentifying},
			OutputKeyRevision:  {Value: revision, Kind: output.KeyIdentifying},
		},
		ReadAt: time.Now(),
	}, nil
}

func resolveNamespace(section, declared map[string]any) string {
	if namespace, _ := declared[namespaceKey].(string); namespace != "" {
		return namespace
	}
	vars, _ := section[cfg.VarsSectionName].(map[string]any)
	if namespace, _ := vars[namespaceKey].(string); namespace != "" {
		return namespace
	}
	return defaultNamespace
}
