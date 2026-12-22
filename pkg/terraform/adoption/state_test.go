package adoption

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/terraform/backend"
)

func TestSharedNativeTarget(t *testing.T) {
	r := registration(t)
	r.Explicit = terraform
	require.NoError(t, r.Save(t.Context()))
	r.Stack = "prod"
	for _, dry := range []bool{true, false} {
		r.DryRun = dry
		err := r.Save(t.Context())
		require.ErrorContains(t, err, "component net in Atmos stack dev (workspace default)")
		require.ErrorContains(t, err, "--share-state")
		require.NoFileExists(t, filepath.Join(r.Project, "stacks", "prod.yaml"))
	}
	r.ShareState = true
	require.NoError(t, r.Save(t.Context()))
	r.ShareState = false
	require.NoError(t, r.Save(t.Context()))
	r.Stack = "next"
	r.Workspace = "blue"
	require.ErrorContains(t, r.Save(t.Context()), "does not exist")
	require.NoError(t, os.MkdirAll(filepath.Join(r.Dir, "terraform.tfstate.d", "blue"), 0o755))
	require.NoError(t, r.Save(t.Context()))
	// Retrying a previously bound instance uses its saved workspace.
	t.Setenv("TF_WORKSPACE", "missing")
	r.Workspace = ""
	require.NoError(t, r.Save(t.Context()))
}

func TestStateTargetChoice(t *testing.T) {
	r := registration(t)
	r.Explicit = terraform
	require.NoError(t, r.Save(t.Context()))
	r.Stack = "new"
	r.Interactive = true
	require.NoError(t, os.MkdirAll(filepath.Join(r.Dir, "terraform.tfstate.d", "blue"), 0o755))
	prev := promptStateTarget
	t.Cleanup(func() { promptStateTarget = prev })
	promptStateTarget = func(_, title string, options []string) (string, error) {
		require.Contains(t, title, "Atmos stack dev")
		require.Contains(t, title, "terraform.tfstate")
		require.Contains(t, options, "blue")
		return "blue", nil
	}
	require.NoError(t, r.Save(t.Context()))
	r.Stack = "shared"
	promptStateTarget = func(_, _ string, options []string) (string, error) { return options[len(options)-1], nil }
	require.NoError(t, r.Save(t.Context()))
	r.Stack = "cancel"
	promptStateTarget = func(_, _ string, _ []string) (string, error) { return "", errUtils.ErrUserAborted }
	require.ErrorIs(t, r.Save(t.Context()), errUtils.ErrUserAborted)
	require.NoFileExists(t, filepath.Join(r.Project, "stacks", "cancel.yaml"))
}

func TestSharedBackendAcrossRoots(t *testing.T) {
	r := registration(t)
	r.Explicit = tofu
	shared := filepath.Join(r.Project, "shared")
	require.NoError(t, os.Mkdir(shared, 0o755))
	alias := filepath.Join(r.Project, "alias")
	if err := os.Symlink(shared, alias); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	config := func(dir, path string) {
		write(t, filepath.Join(dir, "main.tf"), fmt.Sprintf("terraform {\n backend \"local\" { path = %q }\n}", filepath.ToSlash(filepath.Join(path, "missing", "state"))))
	}
	config(r.Dir, alias)
	require.NoError(t, r.Save(t.Context()))
	r.Dir = filepath.Join(r.Project, "other")
	config(r.Dir, shared)
	r.Explicit = terraform
	r.Stack = "other"
	require.ErrorContains(t, r.Save(t.Context()), "same local state")
}

func TestStateIndexErrors(t *testing.T) {
	r := registration(t)
	base := r.Project
	file := filepath.Join(base, "manifest.yaml")
	owners := map[string]string{}
	write(t, file, "name: renamed\ncomponents:\n  terraform:\n    skipped: {metadata: {type: abstract}}\n    sample:\n      metadata: {component: infra/net, terraform_workspace: default}\n")
	require.NoError(t, indexManifestStates(file, base, nil, owners))
	require.Len(t, owners, 1)
	for _, v := range owners {
		require.Contains(t, v, "stack renamed")
	}
	write(t, filepath.Join(r.Dir, "main.tf"), "terraform {\n backend \"s3\" {}\n}")
	require.NoError(t, indexManifestStates(file, base, nil, map[string]string{}))
	write(t, filepath.Join(r.Dir, "main.tf"), "terraform {")
	require.Error(t, indexManifestStates(file, base, nil, owners))
	write(t, filepath.Join(base, "shared.yaml"), "vars: {region: west}")
	write(t, file, "import: [shared]")
	require.NoError(t, indexManifestStates(file, base, nil, owners))
	write(t, file, "[")
	require.Error(t, indexManifestStates(file, base, nil, owners))
	require.Error(t, indexManifestStates(r.Dir, base, nil, owners))
	write(t, filepath.Join(base, "file"), "")
	r.Interactive = true
	_, err := r.chooseStateTarget(backend.LocalState{Workspaces: filepath.Join(base, "file", "dir")}, "default", "owner", filepath.Join(base, "state"))
	require.Error(t, err)
}

func TestConcurrentSharedTarget(t *testing.T) {
	r := registration(t)
	r.Explicit = terraform
	second := r
	second.Stack = "prod"
	ctx := context.Background()
	var group sync.WaitGroup
	results := make(chan error, 2)
	for _, req := range []request{r, second} {
		group.Go(func() { results <- req.Save(ctx) })
	}
	group.Wait()
	first, other := <-results, <-results
	if first == nil {
		first, other = other, first
	}
	require.NoError(t, other)
	require.ErrorContains(t, first, "--share-state")
}

func TestBrokenStateRegistrationPreservesProject(t *testing.T) {
	r := registration(t)
	r.Explicit = terraform
	state := filepath.Join(r.Dir, "terraform.tfstate")
	write(t, state, `{"version":4,"serial":9}`)

	stacks := filepath.Join(r.Project, "stacks")
	write(t, filepath.Join(stacks, "README.md"), "documentation")
	write(t, filepath.Join(stacks, "catalog", "ignored.yaml"), "invalid [")
	other := filepath.Join(stacks, "staging.yaml")
	const manifest = "components:\n  terraform:\n    app:\n      metadata: {component: missing-dir, terraform_workspace: default}\n"
	write(t, other, manifest)
	err := r.Save(t.Context())
	require.ErrorContains(t, err, "staging.yaml")
	require.ErrorContains(t, err, "component app in Atmos stack staging")
	require.ErrorIs(t, err, os.ErrNotExist)
	for path, expected := range map[string]string{other: manifest, state: `{"version":4,"serial":9}`} {
		actual, err := os.ReadFile(path)
		require.NoError(t, err)
		require.Equal(t, expected, string(actual))
	}
	require.NoFileExists(t, filepath.Join(stacks, "dev.yaml"))
	require.NoFileExists(t, filepath.Join(r.Project, "atmos.yaml"))
}

func TestDanglingStatePathPreventsRegistration(t *testing.T) {
	r := registration(t)
	r.Explicit = terraform
	state := filepath.Join(r.Dir, "terraform.tfstate")
	if err := os.Symlink(filepath.Join(r.Dir, "deleted.tfstate"), state); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	require.ErrorIs(t, r.Save(t.Context()), os.ErrNotExist)

	r.ShareState = true
	require.ErrorIs(t, r.Save(t.Context()), os.ErrNotExist)
	r.ShareState = false

	// A different root must also refuse registration when Atmos cannot resolve
	// the state path of an existing instance.
	write(t, filepath.Join(r.Project, "stacks", "staging.yaml"),
		"components:\n  terraform:\n    db:\n      metadata: {component: infra/net, terraform_workspace: default}\n")
	r.Dir = filepath.Join(r.Project, "infra", "other")
	write(t, filepath.Join(r.Dir, "main.tf"), "")
	err := r.Save(t.Context())
	require.ErrorContains(t, err, "component db in Atmos stack staging")
	require.ErrorIs(t, err, os.ErrNotExist)
	require.NoFileExists(t, filepath.Join(r.Project, "stacks", "dev.yaml"))
	require.NoFileExists(t, filepath.Join(r.Project, "atmos.yaml"))
}

func TestMixedTerragruntManifestKeepsNativeStateOwner(t *testing.T) {
	r := registration(t)
	project, err := filepath.EvalSymlinks(r.Project)
	require.NoError(t, err)
	r.Project = project
	r.Dir = filepath.Join(project, "infra", "net")
	r.Explicit = terraform
	require.NoError(t, r.Save(t.Context()))

	unit := filepath.Join(r.Project, "live", "database", unitFile)
	write(t, unit, "")
	u, err := r.unitDestination(unit)
	require.NoError(t, err)
	require.NoError(t, u.addImport(r.Stack))
	require.NoError(t, u.componentValue("env.TF_WORKSPACE", "blue"))
	require.NoError(t, u.manifest.Write())

	native := r.Dir
	r.Dir = filepath.Join(r.Project, "other")
	write(t, filepath.Join(r.Dir, "main.tf"), "")
	r.Stack = "staging"
	require.NoError(t, r.Save(t.Context()))

	r.Dir, r.Stack = native, "prod"
	for _, dryRun := range []bool{true, false} {
		r.DryRun = dryRun
		err := r.Save(t.Context())
		require.ErrorContains(t, err, "component net in Atmos stack dev (workspace default)")
		require.ErrorContains(t, err, "--share-state")
		require.NoFileExists(t, filepath.Join(r.Project, "stacks", "prod.yaml"))
	}
	r.ShareState = true
	require.NoError(t, r.Save(t.Context()))
}

func TestStateOwnersFromLocalImports(t *testing.T) {
	r := registration(t)
	r.Explicit = terraform
	stacks := filepath.Join(r.Project, "stacks")
	write(t, filepath.Join(stacks, "catalog", "region.yaml"), "vars: {region: west}")
	write(t, filepath.Join(stacks, "catalog", "net.yaml"), `components:
  terraform:
    vpc:
      command: terraform
      metadata: {component: infra/net, terraform_workspace: default}
`)
	write(t, filepath.Join(stacks, "mixins", "common.yaml"), "import: [../catalog/region, ../catalog/net]")
	write(t, filepath.Join(stacks, "prod.yaml"), "import: [{path: mixins/common}]")
	require.ErrorContains(t, r.Save(t.Context()), "component vpc in Atmos stack prod (workspace default)")
	require.NoFileExists(t, filepath.Join(stacks, "dev.yaml"))
	r.Dir = filepath.Join(r.Project, "other")
	write(t, filepath.Join(r.Dir, "main.tf"), "")
	require.NoError(t, r.Save(t.Context()))
}

func TestSharedStateImportPrecedence(t *testing.T) {
	r := registration(t)
	r.Stack = "target"
	r.Explicit = terraform
	stacks := filepath.Join(r.Project, "stacks")
	// The second reference to common must restore its owner after alternate overrides it.
	write(t, filepath.Join(stacks, "catalog", "common.yaml"), "components: {terraform: {app: {metadata: {component: infra/net, terraform_workspace: default}}}}")
	write(t, filepath.Join(stacks, "catalog", "alternate.yaml"), "components: {terraform: {app: {metadata: {component: other, terraform_workspace: default}}}}")
	write(t, filepath.Join(stacks, "catalog", "left.yaml"), "import: [catalog/common, catalog/alternate]")
	write(t, filepath.Join(stacks, "catalog", "right.yaml"), "import: [catalog/common]")
	write(t, filepath.Join(stacks, "prod.yaml"), "import: [catalog/left, catalog/right]")
	write(t, filepath.Join(r.Project, "other", "main.tf"), "")
	require.ErrorContains(t, r.Save(t.Context()), "component app in Atmos stack prod (workspace default)")
}

func TestUnresolvedStateImports(t *testing.T) {
	r := registration(t)
	dir := filepath.Join(r.Project, "stacks")
	file := filepath.Join(dir, "dev.yaml")
	write(t, filepath.Join(dir, "catalog", "dynamic.yaml.tmpl"), "vars: {}")
	write(t, filepath.Join(dir, "catalog", "net.yaml"), "components: {terraform: {net: {metadata: {component: infra/net, terraform_workspace: default}}}}")
	for _, tc := range []struct{ manifest, want string }{
		{"import: [catalog/net]\nmetadata: {terraform_workspace_template: blue}", "cannot establish native state with a workspace template or pattern"},
		{"import: [catalog/net]\nmetadata: {terraform_workspace_pattern: shared}", "cannot establish native state with a workspace template or pattern"},
		{"components: {terraform: {vpc: {metadata: {component: infra/net, terraform_workspace: default, terraform_workspace_template: blue}}}}", "cannot establish native state for component vpc"},
		{"components: {terraform: {vpc: {metadata: {component: infra/net, terraform_workspace: default, terraform_workspace_pattern: blue}}}}", "cannot establish native state for component vpc"},
		{"components: {terraform: {vpc: {metadata: {component: infra/net, terraform_workspace: default, inherits: [base]}}}}", "cannot establish native state for component vpc"},
		{"components: {terraform: {vpc: {metadata: {inherits: [base]}}}}", "cannot establish native state for component vpc"},
		{"components: {terraform: {vpc: {metadata: {component: infra/net}}}}", "cannot establish native state for component vpc"},
		{"import: [missing]", "missing"},
		{"import: [dev]", "cyclic import"},
		{"import: [{path: catalog/net, when: ci}]", "dynamic import"},
		{"import: ['catalog/{{ .vars.stage }}']", "dynamic import"},
		{"import: [s3://bucket/stacks]", "cannot establish state owners"},
		{"import: [catalog/dynamic]", "from template"},
		{"import: [terragrunt://live/*/terragrunt.hcl]", "cannot establish state owners"},
		{"import: [catalog/net, terragrunt://live/net/terragrunt.hcl]", "also imports Terragrunt component net"},
		{"import: [catalog/net]\ncomponents: {terraform: {net: {metadata: {terraform_workspace: prod}}}}", "cannot establish native state for component net"},
		{"import: [terragrunt://live/net/terragrunt.hcl, catalog/net]", "cannot establish native state for component net"},
		{"vars: {stage: dev}\ncomponents: {terraform: {vpc: {metadata: {component: infra/net, terraform_workspace: '{{ .vars.stage }}'}}}}", "cannot establish native state for component vpc"},
	} {
		t.Run(tc.manifest, func(t *testing.T) {
			write(t, file, tc.manifest)
			_, err := r.registeredStateTargets()
			require.ErrorContains(t, err, tc.want)
		})
	}
}

func TestOverriddenBackendStateOwner(t *testing.T) {
	r := registration(t)
	r.Explicit = terraform
	shared := filepath.ToSlash(filepath.Join(r.Project, "shared.tfstate"))
	local := fmt.Sprintf("terraform {\n backend \"local\" { path = %q }\n}", shared)
	write(t, filepath.Join(r.Dir, "main.tf"), local)
	require.NoError(t, r.Save(t.Context()))
	write(t, filepath.Join(r.Dir, "main.tf"), "terraform {\n backend \"s3\" {}\n}")
	write(t, filepath.Join(r.Dir, "override.tf"), local)
	r.Dir = filepath.Join(r.Project, "other")
	write(t, filepath.Join(r.Dir, "main.tf"), local)
	r.Stack = "other"
	require.ErrorContains(t, r.Save(t.Context()), "--share-state")
	require.NoFileExists(t, filepath.Join(r.Project, "stacks", "other.yaml"))
}

func TestRegistrationRechecksAlternativeWorkspace(t *testing.T) {
	r := registration(t)
	r.Explicit = terraform
	require.NoError(t, r.Save(t.Context()))
	r.Stack, r.Interactive = "new", true
	blue := filepath.Join(r.Dir, "terraform.tfstate.d", "blue")
	require.NoError(t, os.MkdirAll(blue, 0o700))
	prev := promptStateTarget
	t.Cleanup(func() { promptStateTarget = prev })
	promptStateTarget = func(_, _ string, options []string) (string, error) {
		require.Contains(t, options, "blue")
		require.NoError(t, os.Remove(blue))
		return "blue", nil
	}
	require.ErrorIs(t, r.Save(t.Context()), os.ErrNotExist)
	require.NoFileExists(t, filepath.Join(r.Project, "stacks", "new.yaml"))
}

func TestAbstractExplicitTargetHasNoStateOwner(t *testing.T) {
	r := registration(t)
	r.Explicit = terraform
	write(t, filepath.Join(r.Project, "stacks", "templates.yaml"), "components: {terraform: {base: {metadata: {type: abstract, component: missing, terraform_workspace: default}}}}")
	require.NoError(t, r.Save(t.Context()))
}

func TestWorkspaceInspectionPreservesCause(t *testing.T) {
	root := t.TempDir()
	layout := backend.LocalState{Workspaces: root}
	_, err := verifiedWorkspace("", layout, "blue")
	require.ErrorIs(t, err, os.ErrNotExist)
	write(t, filepath.Join(root, "blue"), "")
	_, err = verifiedWorkspace("", layout, "blue")
	require.ErrorContains(t, err, "not a directory")
	if err := os.Symlink("loop", filepath.Join(root, "loop")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	_, err = verifiedWorkspace("", layout, "loop")
	require.ErrorIs(t, err, errUtils.ErrStatFile)
	var cause *os.PathError
	require.ErrorAs(t, err, &cause)
}
