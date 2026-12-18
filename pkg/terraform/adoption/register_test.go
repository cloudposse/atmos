package adoption

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/cloudposse/atmos/pkg/schema"
	stackadoption "github.com/cloudposse/atmos/pkg/stack/adoption"
)

func registration(t *testing.T) request {
	t.Helper()
	project := t.TempDir()
	root := filepath.Join(project, "infra", "net")
	write(t, filepath.Join(root, "main.tf"), "")
	binaries(t, "terraform", "tofu")
	t.Setenv("TF_WORKSPACE", "")
	t.Setenv("TF_DATA_DIR", "")
	t.Setenv("ATMOS_COMPONENTS_TERRAFORM_COMMAND", "")
	return request{Registration: stackadoption.Registration{Project: project, Dir: root, Stack: "dev", Output: io.Discard, Adapters: Adapters()}}
}

func TestSelectTerraformConfigurationFile(t *testing.T) {
	r := registration(t)
	write(t, filepath.Join(r.Dir, "image.pkr.hcl"), "")
	for _, name := range []string{"main.tf", "stack.tf.json", "module.tofu", "stack.tofu.json"} {
		path := filepath.Join(r.Dir, name)
		write(t, path, "")
		adapter, root, err := r.Adapters.Detect(path)
		require.NoError(t, err)
		require.Equal(t, terraform, adapter.Kind())
		require.Equal(t, r.Dir, root)
	}
}

func TestRegistrationDefaultStateOwner(t *testing.T) {
	r := registration(t)
	r.Explicit, r.Stack, r.Workspace = terraform, "prod", "dev"
	stacks := filepath.Join(r.Project, "stacks")
	write(t, filepath.Join(stacks, "dev.yaml"), "components: {terraform: {infra/net: {command: terraform}}}")
	require.NoError(t, os.MkdirAll(filepath.Join(r.Dir, "terraform.tfstate.d", "dev"), 0o700))
	require.ErrorContains(t, r.Save(t.Context()), "component infra/net in Atmos stack dev (workspace dev)")
	require.NoFileExists(t, filepath.Join(stacks, "prod.yaml"))
	r.ShareState = true
	require.NoError(t, r.Save(t.Context()))
}

func TestRegistrationDefaultStateOwnerNaming(t *testing.T) {
	r := registration(t)
	r.Explicit, r.Workspace, r.Stack = terraform, "qa-dev", "prod"
	stacks := filepath.Join(r.Project, "stacks")
	owner := filepath.Join(stacks, "dev.yaml")
	components := "components: {terraform: {infra/net: {command: terraform}}}"
	write(t, owner, "name: qa/dev\n"+components)
	require.NoError(t, os.MkdirAll(filepath.Join(r.Dir, "terraform.tfstate.d", r.Workspace), 0o700))
	require.ErrorContains(t, r.Save(t.Context()), "component infra/net in Atmos stack qa/dev (workspace qa-dev)")
	for _, name := range []string{"'{{ .vars.stage }}'", "!env STAGE"} {
		write(t, owner, "name: "+name+"\n"+components)
		require.ErrorContains(t, r.Save(t.Context()), "computed stack name")
	}
	r.Config = &schema.AtmosConfiguration{}
	for _, stacksConfig := range []schema.Stacks{
		{IncludedPaths: []string{"nested/*.yaml"}},
		{IncludedPaths: []string{"*.yaml"}, NameTemplate: "{{ .vars.stage }}"},
		{IncludedPaths: []string{"*.yaml"}, NamePattern: "{stage}"},
	} {
		r.Config.Stacks = stacksConfig
		require.ErrorContains(t, r.Save(t.Context()), "filename-named")
	}
	require.NoFileExists(t, filepath.Join(stacks, "prod.yaml"))
}

func TestRegistrationDisabledWorkspaces(t *testing.T) {
	r := registration(t)
	r.Config = &schema.AtmosConfiguration{}
	r.Config.Stacks.IncludedPaths = []string{"*.yaml"}
	r.Config.TerraformDirAbsolutePath = r.Project
	stacks := filepath.Join(r.Project, "stacks")
	r.Config.StacksBaseAbsolutePath = stacks
	disabled := false
	r.Config.Components.Terraform.WorkspacesEnabled = &disabled
	require.NoError(t, os.MkdirAll(filepath.Join(r.Dir, "terraform.tfstate.d", "blue"), 0o700))
	r.Explicit, r.Workspace = terraform, "blue"
	require.ErrorContains(t, r.Save(t.Context()), "workspaces_enabled is false")
	require.NoFileExists(t, filepath.Join(stacks, "dev.yaml"))
	write(t, filepath.Join(stacks, "prod.yaml"), "components: {terraform: {net: {metadata: {component: infra/net, terraform_workspace: blue}}}}")
	r.Workspace = "default"
	require.ErrorContains(t, r.Save(t.Context()), "component net in Atmos stack prod (workspace default)")
	r.ShareState = true
	require.NoError(t, r.Save(t.Context()))
}

func TestRegistration(t *testing.T) {
	r := registration(t)
	file := filepath.Join(r.Project, "stacks", "dev.yaml")
	r.DryRun = true
	require.ErrorContains(t, r.Save(t.Context()), choiceHint)
	require.NoFileExists(t, file)
	r.Explicit = "tofu"
	var preview bytes.Buffer
	r.Output = &preview
	require.NoError(t, r.Save(t.Context()))
	require.Contains(t, preview.String(), "Engine: tofu")
	require.Contains(t, preview.String(), "+++ b/atmos.yaml")
	require.Contains(t, preview.String(), "+++ b/stacks/dev.yaml")
	require.Contains(t, preview.String(), "+      command: tofu")
	require.NoFileExists(t, filepath.Join(r.Project, "atmos.yaml"))
	r.DryRun = false
	write(t, filepath.Join(r.Dir, ".tool-versions"), "opentofu 8.7.6")
	write(t, filepath.Join(r.Dir, ".terraform", "environment"), "blue")
	require.ErrorContains(t, r.Save(t.Context()), "does not exist")
	require.NoError(t, os.MkdirAll(filepath.Join(r.Dir, "terraform.tfstate.d", "blue"), 0o700))
	require.NoError(t, r.Save(t.Context()))
	before, err := os.ReadFile(file)
	require.NoError(t, err)
	require.Contains(t, string(before), "terraform_workspace: blue")
	require.Contains(t, string(before), "component: infra/net")
	require.Contains(t, string(before), "command: tofu")
	require.Contains(t, string(before), "8.7.6")
	var c schema.AtmosConfiguration
	c.Stacks.IncludedPaths = []string{"*.yaml"}
	c.BasePathAbsolute = r.Project
	c.StacksBaseAbsolutePath = filepath.Dir(file)
	c.TerraformDirAbsolutePath = r.Project
	c.Components.Terraform.Command = "terraform"
	r.Config = &c
	r.Explicit = ""
	require.NoError(t, r.Save(t.Context()))
	after, err := os.ReadFile(file)
	require.NoError(t, err)
	require.Equal(t, before, after)
	r.Explicit = "terraform"
	require.ErrorContains(t, r.Save(t.Context()), "already exists")
	r.Explicit = ""
	t.Setenv("TF_WORKSPACE", "green")
	r.Stack = "prod"
	require.NoError(t, os.MkdirAll(filepath.Join(r.Dir, "terraform.tfstate.d", "green"), 0o700))
	require.ErrorContains(t, r.Save(t.Context()), "component net in Atmos stack dev (workspace green)")
	require.NoFileExists(t, filepath.Join(filepath.Dir(file), "prod.yaml"))
	r.ShareState = true
	require.NoError(t, r.Save(t.Context()))
	prod, err := os.ReadFile(filepath.Join(filepath.Dir(file), "prod.yaml"))
	require.NoError(t, err)
	require.Contains(t, string(prod), "terraform_workspace: green")
}

func TestRegistrationRefusesConflicts(t *testing.T) {
	r := registration(t)
	r.Explicit = "tofu"
	r.DryRun = true
	file := filepath.Join(r.Project, "stacks", "dev.yaml")
	r.Stack = "../dev"
	require.ErrorContains(t, r.Save(t.Context()), "stack name")
	r.Stack = "dev"
	for _, body := range []string{"name: prod", "import: [shared]", "vars: {region: west}", "components: ["} {
		write(t, file, body)
		require.Error(t, r.Save(t.Context()))
		actual, err := os.ReadFile(file)
		require.NoError(t, err)
		require.Equal(t, body, string(actual))
	}
	require.NoError(t, os.Remove(file))
	require.NoError(t, os.Mkdir(file, 0o700))
	require.ErrorContains(t, r.Save(t.Context()), "regular file")
	require.NoError(t, os.Remove(file))
	r.Config = &schema.AtmosConfiguration{}
	require.ErrorContains(t, r.Save(t.Context()), "filename-named")
	r.Config.Stacks.IncludedPaths = []string{"*.yaml"}
	r.Config.Components.Terraform.AutoGenerateBackendFile = true
	require.ErrorContains(t, r.Save(t.Context()), "backend")
	r.Config.Components.Terraform.AutoGenerateBackendFile = false
	r.Config.TerraformDirAbsolutePath = t.TempDir()
	require.ErrorContains(t, r.Save(t.Context()), "outside")
	r.Config = nil
	r.DryRun = false
	write(t, filepath.Join(r.Project, "atmos.yaml"), "# existing")
	require.ErrorContains(t, r.Save(t.Context()), "reload and retry")
	require.NoFileExists(t, file)
	require.NoError(t, os.Remove(filepath.Join(r.Project, "atmos.yaml")))
	envFile := filepath.Join(r.Dir, "data", "environment")
	t.Setenv("TF_DATA_DIR", "data")
	write(t, envFile, "\n")
	require.ErrorContains(t, r.Save(t.Context()), "empty native workspace")
	require.NoError(t, os.Remove(envFile))
	require.NoError(t, os.Mkdir(envFile, 0o700))
	require.Error(t, r.Save(t.Context()))
}

func TestReviewedSharedStateRejectsBackendPathChange(t *testing.T) {
	r := registration(t)
	r.DryRun, r.ShareState, r.Explicit = true, true, terraform
	var reviewed stackadoption.Registration
	r.OnPreview = func(proposal stackadoption.Registration) { reviewed = proposal }
	require.NoError(t, r.Save(t.Context()))
	write(t, filepath.Join(r.Dir, "main.tf"), "terraform {\n backend \"local\" { path = \"changed.tfstate\" }\n}")
	reviewed.DryRun, reviewed.OnPreview = false, nil
	require.ErrorIs(t, reviewed.Save(t.Context()), stackadoption.ErrPreviewChanged)
	require.NoFileExists(t, filepath.Join(r.Project, "stacks", "dev.yaml"))
	require.NoFileExists(t, filepath.Join(r.Project, "atmos.yaml"))
}

func TestConcurrentRegistration(t *testing.T) {
	r := registration(t)
	r.Explicit = "terraform"
	other := r
	other.Dir = filepath.Join(r.Project, "db")
	write(t, filepath.Join(other.Dir, "other.tf"), "")
	ctx := t.Context()
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for _, req := range []request{r, other} {
		wg.Go(func() { errs <- req.Save(ctx) })
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	raw, err := os.ReadFile(filepath.Join(r.Project, "stacks", "dev.yaml"))
	require.NoError(t, err)
	var manifest struct {
		Components struct{ Terraform map[string]any }
	}
	require.NoError(t, yaml.Unmarshal(raw, &manifest))
	require.Len(t, manifest.Components.Terraform, 2)
}

func TestStandaloneDestination(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "west.yaml")
	write(t, file, "name: dev")
	path, err := stackadoption.StandaloneDestination(dir, "dev")
	require.NoError(t, err)
	require.Equal(t, file, path)
	write(t, filepath.Join(dir, "ignored.txt"), "{")
	path, err = stackadoption.StandaloneDestination(dir, "new")
	require.NoError(t, err)
	require.Equal(t, filepath.Join(dir, "new.yaml"), path)
	write(t, filepath.Join(dir, "dev.yaml"), "{}")
	_, err = stackadoption.StandaloneDestination(dir, "dev")
	require.ErrorContains(t, err, "both")
	_, err = stackadoption.StandaloneDestination(file, "dev")
	require.Error(t, err)
}

func TestVerifiedWorkspace(t *testing.T) {
	r := registration(t)
	cmd, err := Select(t.Context(), r.Dir, r.Project, Selection{Explicit: tofu})
	require.NoError(t, err)
	cmd.Command = cmd.Path
	write(t, filepath.Join(r.Dir, "main.tofu"), "")
	for _, name := range []string{".", "../green"} {
		t.Setenv("TF_WORKSPACE", name)
		_, err = r.registrationWorkspace(t.Context(), cmd, deployment{}, "infra/net")
		require.ErrorContains(t, err, "invalid workspace")
	}
	cmd.Path = filepath.Join(r.Dir, "absent")
	_, err = r.registrationWorkspace(t.Context(), cmd, deployment{}, "infra/net")
	require.ErrorContains(t, err, "wrapper")
	cmd.Command = terraform
	write(t, filepath.Join(r.Dir, "main.tf"), "terraform {")
	_, err = r.registrationWorkspace(t.Context(), cmd, deployment{}, "infra/net")
	require.Error(t, err)
}

func TestTerraformVariableFileRegistration(t *testing.T) {
	r := registration(t)
	r.Explicit = tofu
	r.Name = "blue"
	write(t, filepath.Join(r.Dir, "common.tfvars"), "message=\"secret\"\n")
	write(t, filepath.Join(r.Dir, "dev.tfvars.json"), "{\"ratio\":1.75}")
	r.VarFiles = []string{"common.tfvars", "dev.tfvars.json"}
	require.NoError(t, r.Save(t.Context()))
	file := filepath.Join(r.Project, "stacks", "dev.yaml")
	b, err := os.ReadFile(file)
	require.NoError(t, err)
	require.Contains(t, string(b), "blue:")
	require.NotContains(t, string(b), "secret")
	require.Less(t, strings.Index(string(b), "common.tfvars"), strings.Index(string(b), "dev.tfvars.json"))
	r.Config = &schema.AtmosConfiguration{}
	r.Config.Stacks.IncludedPaths = []string{"*.yaml"}
	r.Config.StacksBaseAbsolutePath = filepath.Join(r.Project, "stacks")
	r.Config.TerraformDirAbsolutePath = r.Project
	require.NoError(t, r.Save(t.Context()))
	r.VarFiles = []string{"dev.tfvars.json", "common.tfvars"}
	require.ErrorContains(t, r.Save(t.Context()), "different variable sources")
	b, err = os.ReadFile(file)
	require.NoError(t, err)
	write(t, file, strings.ReplaceAll(string(b), "!include ", ""))
	r.VarFiles = []string{"common.tfvars", "dev.tfvars.json"}
	require.ErrorContains(t, r.Save(t.Context()), "different variable sources")
}

func TestAddVarFilesToSavedInstance(t *testing.T) {
	r := registration(t)
	r.Explicit = tofu
	r.Name = "network"
	require.NoError(t, r.Save(t.Context()))
	path := filepath.Join(r.Project, "stacks", "dev.yaml")
	original, err := os.ReadFile(path)
	require.NoError(t, err)
	r.Config = &schema.AtmosConfiguration{}
	r.Config.Stacks.IncludedPaths = []string{"*.yaml"}
	r.Config.StacksBaseAbsolutePath = filepath.Dir(path)
	r.Config.TerraformDirAbsolutePath = r.Project
	r.VarFiles = []string{"vars/common.tfvars", "vars/dev.tfvars"}
	for _, name := range r.VarFiles {
		write(t, filepath.Join(r.Dir, name), "message=\"private-value\"")
	}
	require.ErrorContains(t, r.Save(t.Context()), "--replace-var-files")
	unchanged, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, original, unchanged)

	r.ReplaceVarFiles = true
	require.NoError(t, r.Save(t.Context()))
	saved, err := os.ReadFile(path)
	require.NoError(t, err)
	text := string(saved)
	for _, name := range r.VarFiles {
		require.Contains(t, text, name)
	}
	require.Less(t, strings.Index(text, r.VarFiles[0]), strings.Index(text, r.VarFiles[1]))
	require.NotContains(t, text, "private-value")
}
