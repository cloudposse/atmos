package toolchain

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/cloudposse/atmos/pkg/data"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/toolchain/internal/systempackages"
	"github.com/cloudposse/atmos/pkg/toolchain/registry"
	"github.com/cloudposse/atmos/pkg/ui"
	"github.com/cloudposse/atmos/pkg/utils"
)

var errSystemUnavailable = errors.New("no eligible package provider")

// IsSystemRecipeInstalled reports whether the selected registry recipe is satisfied locally.
func IsSystemRecipeInstalled(ctx context.Context, recipe *registry.Tool) (bool, error) {
	defer perf.Track(nil, "toolchain.IsSystemRecipeInstalled")()
	resolver := systemResolver{cfg: GetAtmosConfig(), offline: true, probes: map[string]systempackages.Evidence{}}
	s, err := resolver.resolveRecipe(ctx, systemRecipeID(recipe), "", recipe)
	if errors.Is(err, errSystemUnavailable) {
		return false, nil
	}
	return s != nil && s.Ready, err
}

// inspectSystem retains a known missing requirement for read-only views.
func inspectSystem(name, version string) (*SystemSelection, error) {
	if external, err := ResolvePathRequest(GetAtmosConfig(), name, version); external != nil || err != nil {
		return external, err
	}
	s, err := ResolveSystem(context.Background(), GetAtmosConfig(), name, version, true)
	if errors.Is(err, errSystemUnavailable) {
		return s, nil
	}
	return s, err
}

func (s *SystemSelection) state() string {
	if s.Ready {
		return "installed"
	}
	if s.Manager == "" || s.Manager == managerPath {
		return "unavailable"
	}
	return "pending"
}

func (s *SystemSelection) display(format string) error {
	switch format {
	case "json":
		return data.WriteJSON(s)
	case "yaml":
		return data.WriteYAML(s)
	default:
		ui.Writef("%s %s (%s)\n", s.Name, s.Request, s.state())
		if s.Alias != "" {
			ui.Writef("Alias target %s\n", s.Alias)
		}
		if s.Registry != "" {
			ui.Writef("Registry %s\n", s.Registry)
		}
		if s.Backend != "" {
			ui.Writef("Backend %s\n", s.Backend)
		}
		if s.Manager != "" {
			ui.Writef("Selected %s:%s %s\n", s.Manager, s.Package, s.Pin)
		}
		if s.Binary != "" {
			ui.Writef("Executable %s\n", s.Binary)
		}
		for _, why := range s.Reasons {
			ui.Writeln(why)
		}
		return nil
	}
}

func (s *SystemSelection) versionList(all bool, limit int) (ToolVersionList, error) {
	source := s.Manager
	if source == "" {
		source = s.CandidateManager
	}
	list := ToolVersionList{Tool: s.Name, DefaultVersion: s.Request, Source: source, Backend: s.Backend}
	if !all || source == managerPath {
		list.Versions = []ToolVersionListEntry{{Version: s.Request, Default: true, Installed: s.Ready}}
		return list, nil
	}
	versions, err := s.enumerateVersions(&list, source, limit)
	if err != nil {
		return ToolVersionList{}, err
	}
	installed := s.inspectedInstalledVersion()
	if source != managerAtmos && installed != "" {
		versions = utils.UniqueStrings(append([]string{installed}, versions...))
	}
	if limit > 0 && len(versions) > limit {
		versions = versions[:limit]
	}
	list.Versions = make([]ToolVersionListEntry, 0, len(versions))
	for _, v := range versions {
		list.Versions = append(list.Versions, ToolVersionListEntry{Version: v, Default: v == s.Request, Installed: v == installed && installed != ""})
	}
	return list, nil
}

func (s *SystemSelection) inspectedInstalledVersion() string {
	if s.Ready {
		return s.Installed
	}
	if s.Manager == "" {
		return s.CandidateInstalled
	}
	return ""
}

func (s *SystemSelection) enumerateVersions(list *ToolVersionList, source string, limit int) ([]string, error) {
	switch source {
	case "atmos":
		if err := s.LoadNativeMetadata(GetAtmosConfig()); err != nil {
			return nil, err
		}
		list.Backend = s.Backend
		owner, repo, _ := strings.Cut(s.Package, "/")

		versions, err := nativeRecipeVersions(context.Background(), owner, repo, versionSource{s.VersionSource, s.VersionPrefix}, limit)
		if errors.Is(err, errUnsupportedVersionSource) {
			list.Enumeration = err.Error()
			return nil, nil
		}
		return versions, err
	case "brew", "nix":
		list.Enumeration = "current candidate only"
	case "":
		list.Enumeration = "no provider available"
	}
	return s.Versions, nil
}

func systemRows(manifest *ToolVersions) ([]toolRow, error) {
	var rows []toolRow
	for name, pins := range manifest.Tools {
		if len(pins) == 0 {
			continue
		}
		if slices.Contains(pins, VersionSystem) {
			externalRows, err := pathVersionRows(name, pins)
			if err != nil {
				return nil, err
			}
			rows = append(rows, externalRows...)
			delete(manifest.Tools, name)
			continue
		}
		s, err := inspectSystem(name, pins[0])
		if err != nil {
			return nil, err
		}
		if s == nil {
			continue
		}
		if len(pins) != 1 {
			return nil, fmt.Errorf("%w: expected one version for %s", ErrInvalidToolSpec, name)
		}
		row := toolRow{registry: name, version: s.Request, isDefault: true, isInstalled: s.Ready}
		if s.Binary != "" {
			row.binary = filepath.Base(s.Binary)
		}
		if s.Ready {
			row.status = " " + installedIndicatorChar
		}
		rows = append(rows, row)
		delete(manifest.Tools, name)
	}
	return rows, nil
}

func pathVersionRows(name string, pins []string) ([]toolRow, error) {
	s, err := ResolvePathRequest(GetAtmosConfig(), name, VersionSystem)
	if err != nil {
		return nil, err
	}
	row := toolRow{registry: managerPath, binary: s.Package, alias: name, version: VersionSystem, isInstalled: s.Ready, isDefault: pins[0] == VersionSystem}
	if s.Ready {
		row.status = " " + installedIndicatorChar
	}
	native := slices.DeleteFunc(slices.Clone(pins), func(pin string) bool { return pin == VersionSystem })
	rows := buildToolRows(&ToolVersions{Tools: map[string][]string{name: native}}, NewInstaller())
	if row.isDefault {
		for i := range rows {
			rows[i].isDefault = false
		}
	}
	return append(rows, row), nil
}
