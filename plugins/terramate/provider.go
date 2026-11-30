package main

import (
	"context"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
	"github.com/cloudposse/atmos/sdk/component"
	pb "github.com/cloudposse/atmos/sdk/proto/atmos/plugin/v1"
	"github.com/terramate-io/terramate/config"
	"github.com/zclconf/go-cty/cty"
	"google.golang.org/grpc/codes"
)

type provider struct {
	pb.UnimplementedComponentDiscoveryServer
	pb.UnimplementedComponentPreparationServer
	pb.UnimplementedComponentStateServer
}

func (*provider) Discover(ctx context.Context, r *pb.DiscoverComponentsRequest) (*pb.DiscoverComponentsResponse, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	requested := map[string]bool{}
	for _, uri := range r.Imports {
		dir, ok := strings.CutPrefix(uri, "terramate://")
		if !ok || !fs.ValidPath(dir) {
			return nil, fmt.Errorf("invalid Terramate stack import %q", uri)
		}
		requested[dir] = false
	}
	root, err := config.LoadRoot(r.RootDirectory, false)
	if err != nil {
		return nil, fmt.Errorf("load Terramate project: %w", err)
	}
	stacks, err := config.LoadAllStacks(root, root.Tree())
	if err != nil {
		return nil, fmt.Errorf("load Terramate stacks: %w", err)
	}
	result := &pb.DiscoverComponentsResponse{}
	seen := map[[2]string]string{}
	for _, stack := range stacks {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		dir := path.Clean(stack.RelPath())
		if len(requested) > 0 {
			if _, ok := requested[dir]; !ok {
				continue
			}
			requested[dir] = true
		} else {
			include, err := matches(r.IncludePaths, dir, len(r.IncludePaths) == 0)
			if err != nil {
				return nil, err
			}
			exclude, err := matches(r.ExcludePaths, dir, false)
			if err != nil {
				return nil, err
			}
			if !include || exclude {
				continue
			}
		}
		unit, err := instance(stack.Stack, dir, r.GetInvocation().GetEnvironment()["ATMOS_TERRAFORM_BINARY"])
		if err != nil {
			return nil, err
		}
		key := [2]string{unit.Address.Stack, unit.Address.Component}
		if prev, ok := seen[key]; ok {
			return nil, fmt.Errorf("duplicate Atmos address %s/%s for %s and %s", key[0], key[1], prev, dir)
		}
		seen[key] = dir
		result.Components = append(result.Components, unit)
	}
	for dir, found := range requested {
		if !found {
			return nil, fmt.Errorf("no Terramate stack in %s", dir)
		}
	}
	return result, nil
}

func matches(patterns []string, dir string, fallback bool) (bool, error) {
	for _, pattern := range patterns {
		for p := dir; ; p = path.Dir(p) {
			ok, err := doublestar.Match(pattern, p)
			if err != nil || ok {
				return ok, err
			}
			if p == "." {
				break
			}
		}
	}
	return fallback, nil
}

func instance(stack *config.Stack, dir, binary string) (*pb.DiscoveredComponent, error) {
	parent := strings.ReplaceAll(path.Dir(dir), "/", "-")
	if parent == "." {
		parent = "terramate"
	}
	name := path.Base(dir)
	if name == "." {
		name = "root"
	}
	tags := make([]cty.Value, 0, len(stack.Tags))
	for _, tag := range stack.Tags {
		tags = append(tags, cty.StringVal(tag))
	}
	settings := map[string]cty.Value{"directory": cty.StringVal(dir), "name": cty.StringVal(stack.Name), "tags": cty.TupleVal(tags)}
	if stack.ID != "" {
		settings["id"] = cty.StringVal(stack.ID)
	}
	if stack.Description != "" {
		settings["description"] = cty.StringVal(stack.Description)
	}
	configuration, err := component.Encode(cty.ObjectVal(map[string]cty.Value{
		"source":   cty.StringVal("./" + dir),
		"metadata": cty.ObjectVal(map[string]cty.Value{"tags": cty.TupleVal(tags)}),
		"settings": cty.ObjectVal(map[string]cty.Value{"terramate": cty.ObjectVal(settings)}),
	}))
	if err != nil {
		return nil, err
	}
	engine := "terraform"
	if strings.Contains(strings.ToLower(filepath.Base(binary)), "tofu") {
		engine = "opentofu"
	}
	// Terramate has resolved each watch entry to a slash-prefixed project path.
	sources := []*pb.ComponentSource{{Kind: pb.ComponentSource_DIRECTORY, Path: dir}}
	for _, watched := range stack.Watch {
		sources = append(sources, &pb.ComponentSource{
			Kind: pb.ComponentSource_FILE,
			Path: strings.TrimPrefix(watched.String(), "/"),
		})
	}
	return &pb.DiscoveredComponent{
		Provider: "terramate", Engine: engine, Source: dir,
		Address:       &pb.ComponentAddress{Stack: parent, Component: name, ComponentType: "terraform"},
		Configuration: configuration, Sources: sources,
	}, nil
}

func inventoryOnlyError(request *pb.ComponentRequest, operation string) error {
	address := request.GetAddress()
	return component.NewFailure("inventory_only", "Terramate components support inventory only").
		Unit(address.GetStack(), address.GetComponent()).
		Operation(operation).
		Hint("Use your Terramate workflow to run Terraform or OpenTofu and read its state.").
		Err(codes.FailedPrecondition)
}

func (*provider) Prepare(_ context.Context, request *pb.ComponentRequest) (*pb.PrepareComponentResponse, error) {
	return nil, inventoryOnlyError(request, "prepare")
}

func (*provider) Resolve(_ context.Context, request *pb.ComponentRequest) (*pb.ResolveComponentStateResponse, error) {
	return nil, inventoryOnlyError(request, "resolve state")
}
