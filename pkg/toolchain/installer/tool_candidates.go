package installer

import (
	"strings"

	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/toolchain/registry"
)

// ToolCandidate is a canonical native recipe that may provide versions of a declaration.
type ToolCandidate struct {
	Owner, Repo string
	cfg         *schema.AtmosConfiguration
	source      *schema.ToolchainRegistry
	spec        string
	accept      func(string) bool
}

// AcceptsVersion reports whether the declaration selects this recipe at the concrete version.
func (c ToolCandidate) AcceptsVersion(version string) bool {
	defer perf.Track(nil, "installer.ToolCandidate.AcceptsVersion")()
	return c.accept == nil || c.accept(version)
}

// ToolCandidates enumerates native identities before a range has been resolved to a release.
func (d *DefaultToolResolver) ToolCandidates(name string, offline bool) ([]ToolCandidate, error) {
	defer perf.Track(nil, "installer.DefaultToolResolver.ToolCandidates")()
	selected, err := d.selectTool(name, "", offline)
	if err != nil {
		return nil, err
	}
	base := ToolCandidate{Owner: selected.owner, Repo: selected.repo, source: selected.source, cfg: d.AtmosConfig, spec: name}
	if selected.source == nil || selected.source.Type != "mise" {
		return []ToolCandidate{base}, nil
	}
	short, err := d.resolveAlias(name)
	if err != nil {
		return nil, err
	}
	backends, err := registry.MiseCandidates(selected.source, short, offline)
	if err != nil {
		return nil, err
	}
	var candidates []ToolCandidate
	for _, backend := range backends {
		candidate := base
		candidate.Owner, candidate.Repo, _ = strings.Cut(backend.ID, "/")
		candidate.accept = backend.AcceptsVersion
		candidates = append(candidates, candidate)
	}
	return candidates, nil
}

// ToolCandidates enumerates candidates from the installer's configured resolver.
func (i *Installer) ToolCandidates(name string, offline bool) ([]ToolCandidate, error) {
	defer perf.Track(nil, "installer.Installer.ToolCandidates")()
	if resolver, ok := i.resolver.(*DefaultToolResolver); ok {
		return resolver.ToolCandidates(name, offline)
	}
	if offline {
		return nil, registry.ErrCatalogUnavailableOffline
	}
	owner, repo, err := i.ParseToolSpec(name)
	if err != nil {
		return nil, err
	}
	return []ToolCandidate{{Owner: owner, Repo: repo}}, nil
}

// BindCandidate retains the selected recipe source for version enumeration or installation.
func (i *Installer) BindCandidate(candidate ToolCandidate) (*Installer, error) {
	defer perf.Track(nil, "installer.Installer.BindCandidate")()
	source := candidate.source
	if source == nil {
		return i, nil
	}
	var backend registry.ToolRegistry
	var err error
	if source.Type == "aqua" && source != unscopedAqua {
		backend, err = registry.ConfiguredAqua(source)
	} else {
		backend, err = registry.AquaBackend(candidate.cfg)
	}
	if err != nil {
		return nil, err
	}
	clone := *i
	clone.selectedSpec = candidate.spec
	clone.selectedID = candidate.Owner + "/" + candidate.Repo
	clone.selectedRegistry = source.Name
	clone.selectedBackend = backend
	return &clone, nil
}
