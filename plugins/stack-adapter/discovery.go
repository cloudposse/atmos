package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
	"github.com/cloudposse/atmos/sdk/component"
	pb "github.com/cloudposse/atmos/sdk/proto/atmos/plugin/v1"
	"github.com/zclconf/go-cty/cty"
)

type provider struct {
	pb.UnimplementedComponentDiscoveryServer
	pb.UnimplementedComponentStateServer
	pb.UnimplementedComponentPreparationServer
}

func matches(patterns []string, dir string) (bool, error) {
	for _, pattern := range patterns {
		for current := dir; ; current = path.Dir(current) {
			ok, err := doublestar.Match(pattern, current)
			if ok || err != nil {
				return ok, err
			}
			if current == "." {
				break
			}
		}
	}
	return false, nil
}

func (p *provider) Discover(ctx context.Context, r *pb.DiscoverComponentsRequest) (*pb.DiscoverComponentsResponse, error) {
	result, err := discover(ctx, r)
	return result, operationError(err, "discover", nil)
}

func discover(ctx context.Context, r *pb.DiscoverComponentsRequest) (*pb.DiscoverComponentsResponse, error) {
	root, err := os.OpenRoot(r.RootDirectory)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	project := root.FS()
	out := &pb.DiscoverComponentsResponse{}
	origins := dependencyOrigins{}
	catalog := r.Provider == "tfcomponent"
	if !catalog && r.Provider != "tfdeploy" {
		return nil, fmt.Errorf("unknown provider %q", r.Provider)
	}
	suffix := ".tfdeploy.hcl"
	if catalog {
		suffix = ""
	}
	dirs, err := discoverDirectories(ctx, project, r, suffix)
	if err != nil {
		return nil, err
	}
	selector, overrides, err := importBindings(r.GetOperation())
	if err != nil {
		return nil, err
	}
	for _, dir := range slices.Sorted(maps.Keys(dirs)) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		s, err := loadStack(project, dir, catalog)
		if err != nil {
			return nil, err
		}
		s.engine = engine(r.GetInvocation().GetEnvironment())
		s.origins = origins
		names := slices.Sorted(maps.Keys(s.deployments))
		if catalog {
			names = []string{"catalog"}
		} else if selector != "" {
			if s.deployments[selector] == nil {
				return nil, fmt.Errorf("%s: unknown deployment %s (available: %v)", dir, selector, names)
			}
			names = []string{selector}
		} else if len(r.Imports) > 0 && len(names) != 1 {
			return nil, fmt.Errorf("%s: expected one deployment, found %v", dir, names)
		}
		for _, deployment := range names {
			vars, err := s.bind(deployment, overrides)
			if err != nil {
				return nil, err
			}
			for _, name := range slices.Sorted(maps.Keys(s.components)) {
				unit, err := s.instance(project, r.Provider, dir, deployment, name, vars)
				if errors.Is(err, errOccupiedProviderSlot) {
					loc := s.components[name].TypeRange
					failure := component.NewFailure("stack_adapter_configuration", err.Error()).
						Unit(deployment, name).Operation("discover").At(loc.Filename, uint32(loc.Start.Line), uint32(loc.Start.Column))
					out.Diagnostics = append(out.Diagnostics, failure.Diagnostic())
					continue
				}
				if err != nil {
					return nil, err
				}
				if encoded := r.GetOperation().GetOptions()["import_bindings"]; encoded != nil && len(overrides) > 0 {
					unit.Source += fmt.Sprintf("#%x", bindingDigest(encoded))
				}
				unit.Engine = s.engine
				out.Components = append(out.Components, unit)
			}
		}
	}
	if err := validateGraph(out.Components, origins); err != nil {
		return nil, err
	}
	return out, nil
}

// TypeJson is a complete JSON value. The NUL separator cannot occur in its text.
func bindingDigest(binding *pb.ComponentValue) []byte {
	digest := sha256.New()
	digest.Write(binding.TypeJson)
	digest.Write([]byte{0})
	digest.Write(binding.Msgpack)
	return digest.Sum(nil)
}

func importBindings(operation *pb.ComponentOperation) (string, map[string]cty.Value, error) {
	var selector string
	overrides := map[string]cty.Value{}
	if encoded := operation.GetOptions()["import_bindings"]; encoded != nil {
		bindings, err := component.Decode(encoded)
		if err != nil {
			return "", nil, err
		}
		if bindings.IsNull() || !bindings.Type().IsObjectType() {
			return "", nil, fmt.Errorf("invalid import bindings")
		}
		for key, value := range bindings.AsValueMap() {
			switch key {
			case "deployment":
				if value.IsNull() || value.Type() != cty.String {
					return "", nil, fmt.Errorf("invalid deployment selector")
				}
				selector = value.AsString()
			case "inputs":
				if value.IsNull() || !value.Type().IsObjectType() {
					return "", nil, fmt.Errorf("invalid input bindings")
				}
				overrides = value.AsValueMap()
			}
		}
	}
	return selector, overrides, nil
}

func discoverDirectories(ctx context.Context, project fs.FS, r *pb.DiscoverComponentsRequest, suffix string) (map[string]bool, error) {
	dirs := map[string]bool{}
	if len(r.Imports) > 0 {
		for _, uri := range r.Imports {
			scheme, dir, ok := strings.Cut(uri, "://")
			if !ok || scheme != r.Provider || !fs.ValidPath(dir) {
				return nil, fmt.Errorf("invalid %s import %q", r.Provider, uri)
			}
			dirs[dir] = true
		}
	} else if suffix != "" {
		prefixes := discoveryPrefixes(r.IncludePaths)
		err := fs.WalkDir(project, ".", func(file string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if d.IsDir() {
				if file != "." && (strings.HasPrefix(d.Name(), ".") || !withinDiscoveryPrefixes(file, prefixes)) {
					return fs.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(file, suffix) {
				return nil
			}
			selected, err := discoveryFileSelected(r, file)
			if selected {
				dirs[path.Dir(file)] = true
			}
			return err
		})
		if err != nil {
			return nil, err
		}
	}
	return dirs, nil
}

func discoveryFileSelected(r *pb.DiscoverComponentsRequest, file string) (bool, error) {
	excluded, err := matches(r.ExcludePaths, file)
	if err != nil || excluded {
		return false, err
	}
	if len(r.IncludePaths) == 0 {
		return true, nil
	}
	return matches(r.IncludePaths, file)
}

// A literal prefix lets WalkDir skip unrelated subtrees before opening them.
// Keeping WalkDir rooted at "." preserves its hidden-directory and symlink rules.
func discoveryPrefixes(patterns []string) []string {
	var prefixes []string
	for _, pattern := range patterns {
		base, _ := doublestar.SplitPattern(pattern)
		if !strings.ContainsAny(pattern, "*?[{\\") {
			base = pattern
		}
		if base == "." || !fs.ValidPath(base) || !doublestar.ValidatePattern(pattern) {
			return nil
		}
		prefixes = append(prefixes, base)
	}
	return prefixes
}

func withinDiscoveryPrefixes(dir string, prefixes []string) bool {
	for _, p := range prefixes {
		if p == dir || strings.HasPrefix(p, dir+"/") || strings.HasPrefix(dir, p+"/") {
			return true
		}
	}
	return len(prefixes) == 0
}
