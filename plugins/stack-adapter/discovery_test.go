package main

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/cloudposse/atmos/sdk/component"
	pb "github.com/cloudposse/atmos/sdk/proto/atmos/plugin/v1"
	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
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
	if err := os.Mkdir(filepath.Join(r.RootDirectory, "src/archive.tfcomponent.hcl"), 0o700); err != nil {
		t.Fatal(err)
	}
	p := &provider{}
	found, err := p.Discover(t.Context(), r)
	if err != nil || len(found.GetComponents()) != 4 {
		t.Fatalf("discover: %v %v", found, err)
	}
	for _, u := range found.Components {
		if u.Address.Component != "app" {
			continue
		}
		if len(u.Dependencies) != 1 {
			t.Fatalf("%v: expected one dependency, got %v", u.Address, u.Dependencies)
		}
		edge := u.Dependencies[0]
		if edge.Kind != pb.ComponentDependency_OUTPUT || !edge.HostReadsOutput || edge.Target.Stack != u.Address.Stack {
			t.Fatalf("%v: expected a host-read output from the same stack, got %v", u.Address, edge)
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
	if err == nil || !strings.Contains(err.Error(), "app -> network -> app") || !strings.Contains(err.Error(), "src/network.tfcomponent.hcl:4,") {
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
 providers={random.replica=provider.random.primary}
 inputs={}
 }`
	if err := os.WriteFile(filepath.Join(root, "src/providers.tfcomponent.hcl"), []byte(extra), 0o600); err != nil {
		t.Fatal(err)
	}
	module := filepath.Join(root, "src/rng")
	if err := os.MkdirAll(module, 0o755); err != nil {
		t.Fatal(err)
	}
	requirement := "terraform {\n required_providers {\n random={source=\"registry.terraform.io/hashicorp/random\",version=\"= 3.7.2\"}\n }\n}"
	if err := os.WriteFile(filepath.Join(module, "main.tf"), []byte(requirement), 0o600); err != nil {
		t.Fatal(err)
	}
	project := os.DirFS(root)
	stack, err := loadStack(project, "src", false)
	if err != nil {
		t.Fatal(err)
	}
	file, err := stack.providerFile(project, "src/rng", stack.components["rng"], cty.EmptyObjectVal, nil)
	if err != nil || !strings.Contains(string(file), `provider "random"`) || !strings.Contains(string(file), `alias = "replica"`) {
		t.Fatalf("provider file: %s %v", file, err)
	}
	if err := os.WriteFile(filepath.Join(module, "existing.tf"), []byte(`provider "random" { alias = "replica" }`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := stack.providerFile(project, "src/rng", stack.components["rng"], cty.EmptyObjectVal, nil); err == nil || !strings.Contains(err.Error(), "module already configures random.replica") {
		t.Fatalf("unexpected duplicate slot result: %v", err)
	}
	// A dependency on the failed component remains an edge for the host to
	// diagnose. It must not abort discovery of independent units.
	if err := os.WriteFile(filepath.Join(root, "src/dependent.tfcomponent.hcl"), []byte(`component "dependent" {
 source="./dependent"
 depends_on=[component.rng]
}`), 0o600); err != nil {
		t.Fatal(err)
	}
	req := &pb.DiscoverComponentsRequest{RootDirectory: root, Provider: "tfdeploy", IncludePaths: []string{"src/**"}}
	found, err := (&provider{}).Discover(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	for _, deployment := range []string{"dev", "prod"} {
		names := map[string]bool{}
		for _, unit := range found.Components {
			if unit.Address.Stack == deployment {
				names[unit.Address.Component] = true
			}
		}
		if len(names) != 3 || !names["network"] || !names["app"] || !names["dependent"] {
			t.Fatalf("unexpected %s inventory: %v", deployment, names)
		}
	}
	if len(found.Diagnostics) != 2 {
		t.Fatalf("unexpected diagnostics: %v", found.Diagnostics)
	}
	for i, diag := range found.Diagnostics {
		loc := diag.Detail.GetLocation()
		if loc.GetFile() != "src/providers.tfcomponent.hcl" || loc.GetLine() != 7 || loc.GetColumn() != 2 {
			t.Fatalf("unexpected rng declaration location: %v", loc)
		}
		if diag.Detail.GetUnit() != "rng" || diag.Detail.GetStack() != []string{"dev", "prod"}[i] || !strings.Contains(diag.Message, "module already configures random.replica") {
			t.Fatalf("unexpected diagnostic: %v", diag)
		}
	}
	if err := os.Remove(filepath.Join(module, "existing.tf")); err != nil {
		t.Fatal(err)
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

func TestProviderSlotNames(t *testing.T) {
	for _, tc := range []struct{ key, want string }{
		{"random", "random"},
		{"random.replica", "random.replica"},
		{`"random.replica"`, "random.replica"},
		{"random.replica.extra", ""},
		{`random["replica"]`, ""},
		{`"random."`, ""},
	} {
		expr, diags := hclsyntax.ParseExpression([]byte("{"+tc.key+"=1}"), "test.tfcomponent.hcl", hcl.InitialPos)
		if diags.HasErrors() {
			t.Fatal(diags)
		}
		pairs, diags := hcl.ExprMap(expr)
		if diags.HasErrors() {
			t.Fatal(diags)
		}
		got, err := providerSlot(pairs[0].Key)
		if got != tc.want || (err != nil) != (tc.want == "") {
			t.Errorf("slot %s = %q, %v", tc.key, got, err)
		}
	}
}

func TestProviderRequirements(t *testing.T) {
	for _, tc := range []struct {
		module, stack string
		want          bool
	}{
		{"= 3.7.2", "~> 3.7", true},
		{"~> 3.7", "= 3.7.2", false},
		{">= 3.8, < 3.9", "~> 3.7", true},
		{">= 3.8, <= 4", "~> 3.7", false},
		{">= 3.8, < 3.9", "~> 3.7, != 3.8.2", false},
		{"= 3.8.2-alpha", "~> 3.7", false},
		{"= 3.8.2-alpha", "= 3.8.2-alpha", true},
		{"= 3.7.2, != 3.7.2", "~> 3.7", false},
	} {
		if got := enforcesVersion([]string{tc.module}, tc.stack); got != tc.want {
			t.Errorf("%q enforces %q = %v", tc.module, tc.stack, got)
		}
	}
	for _, tc := range []struct {
		engine, address string
		want            bool
	}{
		{"terraform", "registry.terraform.io/hashicorp/random", true},
		{"opentofu", "registry.terraform.io/hashicorp/random", false},
		{"opentofu", "registry.opentofu.org/hashicorp/random", true},
		{"terraform", "registry.example.org/hashicorp/random", false},
	} {
		if got := sameProvider("hashicorp/random", tc.address, tc.engine); got != tc.want {
			t.Errorf("%s %s = %v", tc.engine, tc.address, got)
		}
	}
}

type discoveryTestFS struct{ fs.FS }

func (f discoveryTestFS) Open(name string) (fs.File, error) {
	if name == "node_modules" {
		return nil, fs.ErrPermission
	}
	return f.FS.Open(name)
}

func TestScopedDiscoverySkipsUnrelatedTrees(t *testing.T) {
	project := discoveryTestFS{fstest.MapFS{
		"infrastructure/stacks/prod.tfdeploy.hcl": {},
		"node_modules/other/test.tfdeploy.hcl":    {},
	}}
	r := &pb.DiscoverComponentsRequest{IncludePaths: []string{"infrastructure/**"}}
	dirs, err := discoverDirectories(t.Context(), project, r, ".tfdeploy.hcl")
	if err != nil || len(dirs) != 1 || !dirs["infrastructure/stacks"] {
		t.Fatalf("dirs %v, error %v", dirs, err)
	}
}

func TestDeploymentRestrictionsStayLocal(t *testing.T) {
	root := fixture(t)
	content := "deployment \"dev\" {destroy=true}\ndeployment \"prod\" {}\n"
	if err := os.WriteFile(filepath.Join(root, "src", "env.tfdeploy.hcl"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	found, err := discover(t.Context(), &pb.DiscoverComponentsRequest{RootDirectory: root, Provider: "tfdeploy"})
	if err != nil || len(found.GetComponents()) != 4 {
		t.Fatalf("inventory: %v, %v", found, err)
	}
	for _, u := range found.Components {
		cfg, err := component.Decode(u.Configuration)
		if err != nil {
			t.Fatal(err)
		}
		restricted := cfg.GetAttr("settings").GetAttr("configuration").Type().HasAttribute("execution_restriction")
		if restricted != (u.Address.Stack == "dev") {
			t.Errorf("%s/%s restricted = %v", u.Address.Stack, u.Address.Component, restricted)
		}
	}
}

func TestOptionalObjectDefaults(t *testing.T) {
	root := fixture(t)
	content := `variable "config" {
 type=object({region=optional(string,"us-east-1")})
 default={}
}
component "network" {
 source="./network"
 inputs={config=var.config}
}`
	if err := os.WriteFile(filepath.Join(root, "src", "network.tfcomponent.hcl"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	r := &pb.DiscoverComponentsRequest{RootDirectory: root, Provider: "tfcomponent", Imports: []string{"tfcomponent://src"}}
	found, err := discover(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := component.Decode(found.Components[1].Configuration)
	if err != nil {
		t.Fatal(err)
	}
	binding := cfg.GetAttr("settings").GetAttr("configuration").GetAttr("stack_variable_inputs").GetAttr("config")
	if binding.GetAttr("default").GetAttr("region").AsString() != "us-east-1" || !strings.Contains(binding.GetAttr("type_constraint").AsString(), "us-east-1") {
		t.Fatal(binding)
	}
	for _, region := range []string{"", "us-west-2"} {
		input := cty.EmptyObjectVal
		expected := "us-east-1"
		if region != "" {
			input = cty.ObjectVal(map[string]cty.Value{"region": cty.StringVal(region)})
			expected = region
		}
		encoded, err := component.Encode(cty.ObjectVal(map[string]cty.Value{"inputs": cty.ObjectVal(map[string]cty.Value{"config": input})}))
		if err != nil {
			t.Fatal(err)
		}
		r.Operation = &pb.ComponentOperation{Options: map[string]*pb.ComponentValue{"import_bindings": encoded}}
		found, err := discover(t.Context(), r)
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := component.Decode(found.Components[1].Configuration)
		if err != nil {
			t.Fatal(err)
		}
		if got := cfg.GetAttr("vars").GetAttr("config").GetAttr("region").AsString(); got != expected {
			t.Errorf("region = %q, want %q", got, expected)
		}
	}
}

func TestRootLockFileDependency(t *testing.T) {
	root := fixture(t)
	const lock = "src/.terraform.lock.hcl"
	for _, withLock := range []bool{false, true} {
		if withLock {
			if err := os.WriteFile(filepath.Join(root, lock), []byte("# pinned"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		for _, providerName := range []string{"tfdeploy", "tfcomponent"} {
			r := &pb.DiscoverComponentsRequest{RootDirectory: root, Provider: providerName}
			if providerName == "tfcomponent" {
				r.Imports = []string{"tfcomponent://src"}
			}
			found, err := discover(t.Context(), r)
			if err != nil || len(found.GetComponents()) == 0 {
				t.Fatalf("%s with lock=%t: %v, %v", providerName, withLock, found, err)
			}
			for _, unit := range found.Components {
				var locks []string
				for _, source := range unit.Sources {
					if source.Kind == pb.ComponentSource_FILE && filepath.Base(source.Path) == ".terraform.lock.hcl" {
						locks = append(locks, source.Path)
					}
				}
				if len(locks) != 1 || locks[0] != lock {
					t.Errorf("%s with lock=%t, %v: got %v, want [%s]", providerName, withLock, unit.Address, locks, lock)
				}
				checkPreparedLock(t, r, unit, withLock)
			}
		}
	}
}

func checkPreparedLock(t *testing.T, discovery *pb.DiscoverComponentsRequest, unit *pb.DiscoveredComponent, withLock bool) {
	t.Helper()
	owner, err := component.Encode(cty.ObjectVal(map[string]cty.Value{
		"managed_stacks": cty.ObjectVal(map[string]cty.Value{unit.Address.Stack: cty.StringVal("state")}),
	}))
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := prepare(&pb.ComponentRequest{
		RootDirectory: discovery.RootDirectory, Provider: discovery.Provider,
		Address: unit.Address, Configuration: unit.Configuration, ProviderConfiguration: owner,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range prepared.Files {
		if file.Path == ".terraform.lock.hcl" {
			if !withLock || string(file.Content) != "# pinned" {
				t.Errorf("with lock=%t: unexpected prepared lock %q", withLock, file.Content)
			}
			return
		}
	}
	if withLock {
		t.Error("preparation omitted the root lock file")
	}
}

func TestImportBindingIdentityIncludesType(t *testing.T) {
	number, err := cty.ParseNumberVal("0.1")
	if err != nil {
		t.Fatal(err)
	}
	encode := func(v cty.Value) *pb.ComponentValue {
		t.Helper()
		b, err := component.Encode(cty.ObjectVal(map[string]cty.Value{"inputs": cty.ObjectVal(map[string]cty.Value{"range": v})}))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	n, s := encode(number), encode(cty.StringVal("0.1"))
	if !bytes.Equal(n.Msgpack, s.Msgpack) {
		t.Fatal("fixture must exercise equal value encodings")
	}
	root := fixture(t)
	req := &pb.DiscoverComponentsRequest{RootDirectory: root, Provider: "tfcomponent", Imports: []string{"tfcomponent://src"}}
	source := func(binding *pb.ComponentValue) string {
		t.Helper()
		req.Operation = &pb.ComponentOperation{Options: map[string]*pb.ComponentValue{"import_bindings": binding}}
		result, err := (&provider{}).Discover(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range result.Components {
			if c.Address.Component == "network" {
				return c.Source
			}
		}
		t.Fatal("network component missing")
		return ""
	}
	a := source(n)
	if a == source(s) || a != source(encode(number)) {
		t.Fatal("binding identity must distinguish import types and remain stable")
	}
}
