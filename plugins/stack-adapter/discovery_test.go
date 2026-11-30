package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cloudposse/atmos/sdk/component"
	pb "github.com/cloudposse/atmos/sdk/proto/atmos/plugin/v1"
	"github.com/zclconf/go-cty/cty"
)

func fixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"src/network.tfcomponent.hcl": `variable "range" {type = string}
 component "network" {
 source="./network"
 inputs={cidr=var.range}
 }`,
		"src/app.tfcomponent.hcl": `component "app" {
 source="./app"
 inputs={cidr=component.network.cidr}
 depends_on=[component.network]
 }`,
		"src/env.tfdeploy.hcl": `deployment "dev" {inputs={range="dev-range"}}
 deployment "prod" {inputs={range="prod-range"}}`,
	}
	for path, content := range files {
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestDiscoveryAndImports(t *testing.T) {
	r := &pb.DiscoverComponentsRequest{RootDirectory: fixture(t), Provider: "tfdeploy", IncludePaths: []string{"src/**"}}
	// Other HCL dialects can live beside the Stack without contributing instances.
	for name, body := range map[string]string{
		"production.hcl":    `stack "production" {}`,
		"actions.atmos.hcl": `command "refresh" {}`,
		"main.tf":           `resource "terraform_data" "marker" {}`,
	} {
		if err := os.WriteFile(filepath.Join(r.RootDirectory, "src", name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	p := &provider{}
	found, err := p.Discover(t.Context(), r)
	if err != nil || len(found.GetComponents()) != 4 {
		t.Fatalf("discover: %v %v", found, err)
	}
	for _, u := range found.Components {
		if u.Address.Component == "app" && (len(u.Dependencies) != 1 || u.Dependencies[0].Kind != pb.ComponentDependency_OUTPUT || u.Dependencies[0].Target.Stack != u.Address.Stack) {
			t.Fatal(u)
		}
	}
	r.Imports = []string{"tfdeploy://src"}
	r.ExcludePaths = []string{"**"}
	if _, err := p.Discover(t.Context(), r); err == nil || !strings.Contains(err.Error(), "dev prod") {
		t.Fatal(err)
	}
	b, err := component.Encode(cty.ObjectVal(map[string]cty.Value{"deployment": cty.StringVal("prod")}))
	if err != nil {
		t.Fatal(err)
	}
	r.Operation = &pb.ComponentOperation{Options: map[string]*pb.ComponentValue{"import_bindings": b}}
	found, err = p.Discover(t.Context(), r)
	if err != nil || len(found.GetComponents()) != 2 || found.Components[0].Address.Stack != "prod" {
		t.Fatalf("import: %v %v", found, err)
	}
	r.Operation = nil
	r.Provider = "tfcomponent"
	r.Imports = []string{"tfcomponent://src"}
	found, err = p.Discover(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	config, err := component.Decode(found.Components[1].Configuration)
	if err != nil {
		t.Fatal(err)
	}
	binding := config.GetAttr("settings").GetAttr("configuration").GetAttr("stack_variable_inputs").GetAttr("cidr")
	if binding.GetAttr("name").AsString() != "range" {
		t.Fatal(binding)
	}
}

func TestCycleFailsWithoutState(t *testing.T) {
	root := fixture(t)
	file := filepath.Join(root, "src/network.tfcomponent.hcl")
	content := "variable \"range\" {type=string}\ncomponent \"network\" {\nsource=\"./network\"\ndepends_on=[component.app]\n}"
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := (&provider{}).Discover(t.Context(), &pb.DiscoverComponentsRequest{RootDirectory: root, Provider: "tfdeploy"})
	if err == nil || !strings.Contains(err.Error(), "app -> network -> app") {
		t.Fatal(err)
	}
}

func TestStateOwnership(t *testing.T) {
	cfg, err := component.Encode(cty.EmptyObjectVal)
	if err != nil {
		t.Fatal(err)
	}
	r := &pb.ComponentRequest{ProviderConfiguration: cfg, RootDirectory: t.TempDir(), Address: &pb.ComponentAddress{Stack: "prod", Component: "app"}}
	if _, err := state(r); err == nil || err.Error() != `stack "prod" is discovery-only; configure managed_stacks only for Atmos-owned infrastructure` {
		t.Fatalf("unexpected ownership diagnostic: %v", err)
	}
	cfg, err = component.Encode(cty.ObjectVal(map[string]cty.Value{"managed_stacks": cty.ObjectVal(map[string]cty.Value{"prod": cty.StringVal("state")})}))
	if err != nil {
		t.Fatal(err)
	}
	r.ProviderConfiguration = cfg
	s, err := state(r)
	if err != nil {
		t.Fatal(err)
	}
	value, err := component.Decode(s.Backend)
	if err != nil {
		t.Fatal(err)
	}
	if got := value.GetAttr("path").AsString(); got != filepath.Join(r.RootDirectory, "state/prod/app/terraform.tfstate") {
		t.Fatal(got)
	}
}

func TestProviderBinding(t *testing.T) {
	root := fixture(t)
	extra := `required_providers {
 random={source="hashicorp/random",version="~> 3.7"}
 }
 provider "random" "primary" {
 config {}
}
 component "rng" {
 source="./rng"
 providers={random=provider.random.primary}
 inputs={}
 }`
	if err := os.WriteFile(filepath.Join(root, "src/providers.tfcomponent.hcl"), []byte(extra), 0o600); err != nil {
		t.Fatal(err)
	}
	module := filepath.Join(root, "src/rng")
	if err := os.MkdirAll(module, 0o755); err != nil {
		t.Fatal(err)
	}
	requirement := "terraform {\n required_providers {\n random={source=\"hashicorp/random\",version=\"~> 3.7\"}\n }\n}"
	if err := os.WriteFile(filepath.Join(module, "main.tf"), []byte(requirement), 0o600); err != nil {
		t.Fatal(err)
	}
	project := os.DirFS(root)
	stack, err := loadStack(project, "src", false)
	if err != nil {
		t.Fatal(err)
	}
	file, err := stack.providerFile(project, "src/rng", stack.components["rng"], cty.EmptyObjectVal, nil)
	if err != nil || !strings.Contains(string(file), `provider "random"`) {
		t.Fatalf("provider file: %s %v", file, err)
	}
	if err := os.WriteFile(filepath.Join(module, "main.tf"), []byte(strings.ReplaceAll(requirement, "3.7", "4.0")), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err = stack.providerFile(project, "src/rng", stack.components["rng"], cty.EmptyObjectVal, nil); err == nil || !strings.Contains(err.Error(), "module must enforce the Stack version constraint for random") {
		t.Fatalf("unexpected version diagnostic: %v", err)
	}
}

func TestHCPInputRemainsUnknownDuringDiscovery(t *testing.T) {
	root := fixture(t)
	config := `identity_token "cloud" {audience=["cloud"]}
deployment "prod" {inputs={range=identity_token.cloud.jwt}}
`
	if err := os.WriteFile(filepath.Join(root, "src/env.tfdeploy.hcl"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	found, err := discover(t.Context(), &pb.DiscoverComponentsRequest{RootDirectory: root, Provider: "tfdeploy"})
	if err != nil || len(found.GetComponents()) != 2 {
		t.Fatalf("inventory: %v, %v", found, err)
	}
	cfg, err := component.Decode(found.Components[1].Configuration)
	if err != nil {
		t.Fatal(err)
	}
	settings := cfg.GetAttr("settings").GetAttr("configuration")
	if !settings.Type().HasAttribute("execution_restriction") || cfg.GetAttr("vars").Type().HasAttribute("cidr") {
		t.Fatal("HCP token was exposed or execution was enabled")
	}
}

func TestExplicitRemoteStateIdentity(t *testing.T) {
	backend := cty.ObjectVal(map[string]cty.Value{"key": cty.StringVal("production/app")})
	componentState := cty.ObjectVal(map[string]cty.Value{"backend_type": cty.StringVal("s3"), "backend": backend})
	owners := cty.ObjectVal(map[string]cty.Value{"production": cty.ObjectVal(map[string]cty.Value{"app": componentState})})
	settings, err := component.Encode(cty.ObjectVal(map[string]cty.Value{"managed_stacks": owners}))
	if err != nil {
		t.Fatal(err)
	}
	identity, err := state(&pb.ComponentRequest{RootDirectory: t.TempDir(), Address: &pb.ComponentAddress{Stack: "production", Component: "app"}, ProviderConfiguration: settings})
	if err != nil {
		t.Fatal(err)
	}
	config, err := component.Decode(identity.Backend)
	if err != nil {
		t.Fatal(err)
	}
	if identity.BackendType != "s3" || identity.Workspace != "production" || !config.RawEquals(backend) {
		t.Fatal(identity)
	}
}
