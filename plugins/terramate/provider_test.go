package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/cloudposse/atmos/sdk/component"
	pb "github.com/cloudposse/atmos/sdk/proto/atmos/plugin/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestInventory(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for file, contents := range map[string]string{
		"live/prod/vpc/custom.tm":   "stack {\n name = \"Production network\"\n tags = [\"network\"]\n}\n",
		"live/dev/vpc/stack.tm.hcl": "stack {}",
		"live/empty/config.tm.hcl":  "globals { region = \"west\" }",
	} {
		p := filepath.Join(root, file)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	p := &provider{}
	req := &pb.DiscoverComponentsRequest{RootDirectory: root, IncludePaths: []string{"live/**"}, ExcludePaths: []string{"live/dev"}}
	r, err := p.Discover(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Components) != 1 {
		t.Fatalf("discovery returned %v", r.Components)
	}
	unit := r.Components[0]
	if unit.Address.Stack != "live-prod" || unit.Address.Component != "vpc" || unit.Source != "live/prod/vpc" {
		t.Fatal(unit)
	}
	v, err := component.Decode(unit.Configuration)
	if err != nil {
		t.Fatal(err)
	}
	if v.GetAttr("settings").GetAttr("terramate").GetAttr("name").AsString() != "Production network" || v.GetAttr("metadata").GetAttr("tags").LengthInt() != 1 {
		t.Fatal(v)
	}
	req.Imports = []string{"terramate://live/dev/vpc"}
	r, err = p.Discover(context.Background(), req)
	if err != nil || len(r.GetComponents()) != 1 || r.Components[0].Source != "live/dev/vpc" {
		t.Fatalf("import: %v %v", r, err)
	}
	for _, uri := range []string{"terramate://live/empty", "terramate://../outside"} {
		req.Imports = []string{uri}
		if _, err = p.Discover(context.Background(), req); err == nil {
			t.Fatalf("accepted %s", uri)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "live/dev/vpc/duplicate.tm"), []byte("stack {}"), 0o600); err != nil {
		t.Fatal(err)
	}
	req.Imports = nil
	if _, err = p.Discover(context.Background(), req); err == nil {
		t.Fatal("accepted duplicate stack block")
	}
}

func TestWatchedFiles(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	dir := filepath.Join(root, "live", "vpc")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	const manifest = `stack { watch = ["../defaults.json", "/shared/network.yaml"] }`
	if err := os.WriteFile(filepath.Join(dir, "stack.tm.hcl"), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, imports := range [][]string{nil, {"terramate://live/vpc"}} {
		result, err := (&provider{}).Discover(t.Context(), &pb.DiscoverComponentsRequest{RootDirectory: root, Imports: imports})
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Components) != 1 {
			t.Fatal(result)
		}
		sources := result.Components[0].Sources
		want := map[string]pb.ComponentSource_Kind{
			"live/vpc":            pb.ComponentSource_DIRECTORY,
			"live/defaults.json":  pb.ComponentSource_FILE,
			"shared/network.yaml": pb.ComponentSource_FILE,
		}
		for _, source := range sources {
			if kind, ok := want[source.Path]; !ok || source.Kind != kind {
				t.Fatalf("unexpected source %v", source)
			}
			delete(want, source.Path)
		}
		if len(want) != 0 {
			t.Fatalf("missing sources %v", want)
		}
	}
}

func TestInventoryOnly(t *testing.T) {
	t.Parallel()
	p := &provider{}
	_, prepare := p.Prepare(context.Background(), &pb.ComponentRequest{})
	_, state := p.Resolve(context.Background(), &pb.ComponentRequest{})
	if status.Code(prepare) != codes.FailedPrecondition || status.Code(state) != codes.FailedPrecondition {
		t.Fatalf("prepare %v, state %v", prepare, state)
	}
}
