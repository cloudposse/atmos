package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/cloudposse/atmos/sdk/component"
	pb "github.com/cloudposse/atmos/sdk/proto/atmos/plugin/v1"
	"github.com/zclconf/go-cty/cty"
)

// File watches and io/fs both use slash-separated project-relative names.
func providerLockPath(dir string) string {
	return filepath.ToSlash(filepath.Join(dir, providerLockFile))
}

func engine(env map[string]string) string {
	if strings.Contains(strings.ToLower(filepath.Base(env["ATMOS_TERRAFORM_BINARY"])), "tofu") {
		return "opentofu"
	}
	return "terraform"
}

// Owners explicitly assign a local state directory to each final Atmos stack.
func state(r *pb.ComponentRequest) (*pb.ComponentStateIdentity, error) {
	cfg, err := component.Decode(r.ProviderConfiguration)
	if err != nil {
		return nil, err
	}
	stack, name := r.GetAddress().GetStack(), r.GetAddress().GetComponent()
	if cfg.IsNull() || !cfg.Type().IsObjectType() || !cfg.Type().HasAttribute("managed_stacks") {
		return nil, fmt.Errorf("stack %q is discovery-only; configure managed_stacks only for Atmos-owned infrastructure", stack)
	}
	owners := cfg.GetAttr("managed_stacks").AsValueMap()
	dest, ok := owners[stack]
	if !ok || dest.IsNull() || !filepath.IsLocal(stack) || !filepath.IsLocal(name) {
		return nil, fmt.Errorf("missing state destination for %s/%s", stack, name)
	}
	backendType := "local"
	var backendConfig cty.Value
	switch {
	case dest.Type() == cty.String && filepath.IsLocal(dest.AsString()):
		directory := filepath.Join(r.RootDirectory, dest.AsString(), stack, name)
		backendConfig = cty.ObjectVal(map[string]cty.Value{"path": cty.StringVal(filepath.Join(directory, "terraform.tfstate")), "workspace_dir": cty.StringVal(filepath.Join(directory, "workspaces"))})
	case dest.Type().IsObjectType() && dest.Type().HasAttribute(name):
		entry := dest.GetAttr(name)
		if entry.IsNull() || !entry.Type().IsObjectType() || !entry.Type().HasAttribute("backend_type") || !entry.Type().HasAttribute("backend") {
			return nil, fmt.Errorf("invalid backend for %s/%s", stack, name)
		}
		kind := entry.GetAttr("backend_type")
		if kind.IsNull() || kind.Type() != cty.String || kind.AsString() == "" {
			return nil, fmt.Errorf("missing backend type for %s/%s", stack, name)
		}
		backendType = kind.AsString()
		backendConfig = entry.GetAttr("backend")
		if backendConfig.IsNull() || !backendConfig.Type().IsObjectType() {
			return nil, fmt.Errorf("expected backend configuration for %s/%s", stack, name)
		}
	default:
		return nil, fmt.Errorf("missing state destination for %s/%s", stack, name)
	}
	backend, err := component.Encode(backendConfig)
	if err != nil {
		return nil, err
	}
	workspace := r.GetInvocation().GetEnvironment()["TF_WORKSPACE"]
	if workspace == "" {
		workspace = stack
	}
	return &pb.ComponentStateIdentity{BackendType: backendType, Backend: backend, WorkingDirectory: r.RootDirectory, Workspace: workspace}, nil
}

func (p *provider) Resolve(ctx context.Context, r *pb.ComponentRequest) (*pb.ResolveComponentStateResponse, error) {
	s, err := state(r)
	if err != nil {
		return nil, operationError(err, "resolve state", r.Address)
	}
	return &pb.ResolveComponentStateResponse{State: s}, nil
}

func (p *provider) Prepare(ctx context.Context, r *pb.ComponentRequest) (*pb.PrepareComponentResponse, error) {
	result, err := prepare(r)
	return result, operationError(err, "prepare", r.Address)
}

func prepare(r *pb.ComponentRequest) (*pb.PrepareComponentResponse, error) {
	s, err := state(r)
	if err != nil {
		return nil, err
	}
	config, err := component.Decode(r.Configuration)
	if err != nil {
		return nil, err
	}
	settings := config.GetAttr("settings").GetAttr("configuration")
	if settings.Type().HasAttribute("execution_restriction") {
		return nil, fmt.Errorf("cannot execute %s/%s: %s", r.Address.Stack, r.Address.Component, settings.GetAttr("execution_restriction").AsString())
	}
	modulePath := config.GetAttr("source").AsString()
	module := filepath.Join(r.RootDirectory, modulePath)
	sources := []*pb.ComponentSource{{Kind: pb.ComponentSource_DIRECTORY, Path: filepath.Clean(modulePath)}}
	for _, file := range settings.GetAttr("source_files").AsValueSlice() {
		sources = append(sources, &pb.ComponentSource{Kind: pb.ComponentSource_FILE, Path: file.AsString()})
	}

	root, err := os.OpenRoot(r.RootDirectory)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	stack, err := loadStack(root.FS(), settings.GetAttr("hcl_root").AsString(), r.Provider == "tfcomponent")
	if err != nil {
		return nil, err
	}
	if settings.GetAttr("hcl_digest").AsString() != stack.digest {
		return nil, fmt.Errorf("Stack configuration changed after discovery; rerun for %s/%s", r.Address.Stack, r.Address.Component)
	}
	block := stack.components[r.Address.Component]
	if block == nil {
		return nil, fmt.Errorf("missing component %s", r.Address.Component)
	}
	_, overrides, err := importBindings(r.Operation)
	if err != nil {
		return nil, err
	}
	vars, err := stack.bind(settings.GetAttr("hcl_deployment").AsString(), overrides)
	if err != nil {
		return nil, err
	}
	stack.engine = engine(r.GetInvocation().GetEnvironment())
	content, err := stack.providerFile(root.FS(), filepath.ToSlash(filepath.Clean(modulePath)), block, vars, nil)
	if err != nil {
		return nil, err
	}
	var files []*pb.ComponentGeneratedFile
	lockPath := providerLockPath(settings.GetAttr("hcl_root").AsString())
	lock, lockErr := fs.ReadFile(root.FS(), lockPath)
	if lockErr == nil {
		sources = append(sources, &pb.ComponentSource{Kind: pb.ComponentSource_FILE, Path: lockPath})
		moduleLock, e := fs.ReadFile(root.FS(), providerLockPath(modulePath))
		switch {
		case errors.Is(e, fs.ErrNotExist):
			files = append(files, &pb.ComponentGeneratedFile{Path: providerLockFile, Content: lock, IfExists: "overwrite", Mode: 0o644, UnitFileCopy: true})
		case e != nil:
			return nil, e
		case !bytes.Equal(moduleLock, lock):
			return nil, fmt.Errorf("Stack and module provider lock files differ for %s", r.Address.Component)
		}
	} else if !errors.Is(lockErr, fs.ErrNotExist) {
		return nil, lockErr
	}

	if len(content) > 0 {
		files = append(files, &pb.ComponentGeneratedFile{Path: "atmos-stack-providers.tf", Content: content, IfExists: "error", Sensitive: true, Mode: 0o600})
	}
	// Discovery supplies the base vars. Atmos merges the evaluated stack vars after preparation.
	inputs, err := component.Encode(cty.EmptyObjectVal)
	if err != nil {
		return nil, err
	}
	return &pb.PrepareComponentResponse{Engine: engine(r.GetInvocation().GetEnvironment()), ModuleSource: module, WorkingDirectory: module, State: s, Inputs: inputs, Sources: sources, Files: files}, nil
}
