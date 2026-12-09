package tmloader

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/cloudposse/atmos/plugins/terramate/internal/tmloader/upstream/hcl"
)

func writeProject(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLoadMixedProject(t *testing.T) {
	root := t.TempDir()
	writeProject(t, root, map[string]string{
		"shared/defaults.hcl":      "globals { region = \"west\" }",
		"live/import.tm":           "import { source = \"/shared/defaults.hcl\" }",
		"live/stack.tm.hcl":        "stack { name = tm_upper(\"network\") }",
		"live/terragrunt.hcl":      "invalid HCL for a different tool",
		"archived/.tmskip":         "",
		"archived/nested/stack.tm": "invalid configuration",
	})
	stacks, err := LoadStacks(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	if len(stacks) != 1 || stacks[0].Name != "NETWORK" || stacks[0].Dir.String() != "/live" {
		t.Fatalf("unexpected stacks: %+v", stacks)
	}
	writeProject(t, root, map[string]string{"shared/defaults.hcl": "invalid import body"})
	if _, err := LoadStacks(t.Context(), root); err == nil {
		t.Fatal("accepted an invalid imported configuration")
	}
}

func TestDuplicateIDsAcrossDirectories(t *testing.T) {
	root := t.TempDir()
	writeProject(t, root, map[string]string{
		"a/stack.tm": "stack { id = \"Network\" }",
		"b/stack.tm": "stack { id = \"network\" }",
	})
	_, err := LoadStacks(t.Context(), root)
	if err == nil || !strings.Contains(err.Error(), "same ID") {
		t.Fatalf("wanted duplicate ID error, got %v", err)
	}
}

func TestRootExperimentsAndGroupedStackExpression(t *testing.T) {
	root := t.TempDir()
	writeProject(t, root, map[string]string{
		"root.tm": `terramate {
  config {
    experiments = ["outputs-sharing", "toml-functions"]
  }
}
sharing_backend "local" {
  type = terraform
  command = ["terraform"]
  filename = tm_tomldecode("name = 'outputs.json'").name
}`,
		"child/stack.tm": `stack {
  name = tm_tomldecode("name = 'network'").name
  tags = tm_ternary(true, { for v in ["a", "b"] : "group" => v... }, {})["group"]
}`,
	})
	stacks, err := LoadStacks(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	if len(stacks) != 1 || stacks[0].Name != "network" || !slices.Equal(stacks[0].Tags, []string{"a", "b"}) {
		t.Fatalf("unexpected inventory: %+v", stacks)
	}
}

func TestSiblingImportWithSharedDirectoryPrefix(t *testing.T) {
	root := t.TempDir()
	writeProject(t, root, map[string]string{
		"prod/common.hcl":  "globals { region = \"west\" }",
		"prod-app/main.tm": "import { source = \"../prod/common.hcl\" }",
	})
	if _, err := LoadStacks(t.Context(), root); err != nil {
		t.Fatal(err)
	}
}

func TestDiamondImport(t *testing.T) {
	root := t.TempDir()
	writeProject(t, root, map[string]string{
		"live/main.tm": `import { source = "/left/config.hcl" }
import { source = "/right/config.hcl" }
stack { name = "network" }`,
		"left/config.hcl":     `import { source = "/common/defaults.hcl" }`,
		"right/config.hcl":    `import { source = "/common/defaults.hcl" }`,
		"common/defaults.hcl": `globals { region = "west" }`,
	})
	cfg, err := hcl.ParseDir(root, filepath.Join(root, "live"))
	if err != nil {
		t.Fatal(err)
	}
	globals := cfg.Globals.AsList()
	if len(globals) != 1 || len(globals[0].RawOrigins) != 1 {
		t.Fatalf("expected one shared globals block, got %+v", globals)
	}
	if _, ok := globals[0].Attributes["region"]; !ok {
		t.Fatal("shared region attribute missing")
	}
}

func TestUngroupedDuplicateObjectKey(t *testing.T) {
	root := t.TempDir()
	writeProject(t, root, map[string]string{
		"stack.tm": `stack {
  name = tm_ternary(true, { for v in ["a", "b"] : "same" => v }, {})["same"]
}`,
	})
	_, err := LoadStacks(t.Context(), root)
	if err == nil || !strings.Contains(err.Error(), "Duplicate object key") || !strings.Contains(err.Error(), "same") {
		t.Fatalf("expected a diagnostic identifying duplicate key 'same', got %v", err)
	}
}

func TestConditionalDuplicateObjectKey(t *testing.T) {
	const valid = `{same = "network"}`
	const duplicate = `{for v in ["a", "b"] : "same" => v}`
	for _, tc := range []struct {
		name      string
		expr      string
		wantError bool
	}{
		{"select true", "true ? " + valid + " : " + duplicate, false},
		{"select false", "false ? " + duplicate + " : " + valid, false},
		{"invalid true", "true ? " + duplicate + " : " + valid, true},
		{"invalid false", "false ? " + valid + " : " + duplicate, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeProject(t, root, map[string]string{
				"stack.tm": `stack { name = tm_ternary(true, ` + tc.expr + `, {})["same"] }`,
			})
			stacks, err := LoadStacks(t.Context(), root)
			if tc.wantError {
				if err == nil || !strings.Contains(err.Error(), `Two different items produced the key "same"`) {
					t.Fatalf("expected duplicate key diagnostic, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(stacks) != 1 || stacks[0].Name != "network" {
				t.Fatalf("unexpected inventory: %+v", stacks)
			}
		})
	}
}

func TestInventoryWithBundleDefinitions(t *testing.T) {
	root := t.TempDir()
	writeProject(t, root, map[string]string{
		"catalog/types.tm": `define "schema" "service" {
  type = object
  attribute "name" { type = string }
}
define "component" {
  metadata {
    name = "web"
    class = "component"
    version = "1.0.0"
  }
  input "region" { type = string }
}
define "bundle" {
  metadata {
    name = "application"
    class = "bundle"
    version = "1.0.0"
  }
  input "region" {
    type = string
    default = "west"
  }
  export "deployment_region" { value = input.region }
  lets { prefix = "app" }
}`,
		"live/bundle.tm": `bundle "web" {
  source = "/catalog"
  inputs { region = "west" }
}`,
		"live/stack.tm": `stack { name = "production" }`,
	})
	stacks, err := LoadStacks(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	if len(stacks) != 1 || stacks[0].Name != "production" || stacks[0].Dir.String() != "/live" {
		t.Fatalf("unexpected inventory: %+v", stacks)
	}

	// Invalid definitions in the catalog must invalidate the inventory even
	// though the catalog itself has no stack.
	writeProject(t, root, map[string]string{
		"catalog/invalid.tm": `define "bundle" "input" "size" { unsupported = 1 }`,
	})
	_, err = LoadStacks(t.Context(), root)
	if err == nil || !strings.Contains(err.Error(), "unsupported") || !strings.Contains(err.Error(), "invalid.tm") {
		t.Fatalf("wanted a diagnostic identifying the invalid definition, got %v", err)
	}
}
