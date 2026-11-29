package tests

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/cloudposse/atmos/pkg/schema"
)

type atlantisDemoStage struct {
	Steps []struct{ Run string }
}

func TestCLIAtlantisDemo(t *testing.T) {
	ensureAtmosRunner(t)
	projectDir := t.TempDir()
	require.NoError(t, os.CopyFS(projectDir, os.DirFS("../examples/demo-atlantis")))
	runGit(t, projectDir, "init", "--quiet")
	// The demo workflow explicitly selects hello in demo. Another stack using
	// the same component must not get an Atlantis project bound to that workflow.
	require.NoError(t, os.WriteFile(filepath.Join(projectDir, "stacks", "deploy", "other.yaml"),
		[]byte("vars: {stage: other}\ncomponents: {terraform: {hello: {}}}\n"), 0o600))

	cmd := atmosRunner.CommandContext(t.Context(), "atlantis", "generate", "repo-config",
		"--config-template", "config-1", "--project-template", "project-1", "--stacks", "demo", "--components", "hello")
	cmd.Dir = projectDir
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s", out)

	var config struct {
		Version   int
		Projects  []schema.AtlantisProjectConfig
		Workflows map[string]struct{ Plan, Apply atlantisDemoStage }
	}
	repoConfig, err := os.ReadFile(filepath.Join(projectDir, "atlantis.yaml"))
	require.NoError(t, err)
	require.NoError(t, yaml.Unmarshal(repoConfig, &config))
	require.Equal(t, 3, config.Version)
	require.Len(t, config.Projects, 1)
	project := config.Projects[0]
	require.Equal(t, "demo-hello", project.Name)
	require.Equal(t, "default", project.Workspace)
	require.Equal(t, ".", project.Dir)
	require.Equal(t, []string{"approved"}, project.ApplyRequirements)
	require.True(t, project.Autoplan.Enabled)
	require.ElementsMatch(t, []string{"components/terraform/hello/**/*.tf", "stacks/deploy/demo.yaml", "atmos.yaml", "atlantis.yaml"}, project.Autoplan.WhenModified)
	workflow, ok := config.Workflows[project.Workflow]
	require.True(t, ok)
	require.Len(t, workflow.Plan.Steps, 1)
	require.Len(t, workflow.Apply.Steps, 1)
	require.True(t, strings.HasPrefix(workflow.Plan.Steps[0].Run, "atmos terraform plan "))
	require.True(t, strings.HasPrefix(workflow.Apply.Steps[0].Run, "atmos terraform apply "))

	t.Run("reviewed local plan", func(t *testing.T) {
		terraform := RequireTerraformPath(t)
		shell := requireExecutablePath(t, "sh", "running the Atlantis demo workflow")
		runGit(t, projectDir, "add", "--", "atmos.yaml", "stacks", "components")
		runGit(t, projectDir, "add", "-f", "--", "atlantis.yaml")
		runGit(t, projectDir, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false", "commit", "-qm", "demo")
		checkout := filepath.Join(t.TempDir(), "checkout")
		runGit(t, projectDir, "clone", "--quiet", "--no-local", projectDir, checkout)

		// Atlantis launches Atmos by name. Exercise the binary built for this test.
		t.Setenv("PATH", strings.Join([]string{filepath.Dir(atmosRunner.BinaryPath()), filepath.Dir(terraform), os.Getenv("PATH")}, string(os.PathListSeparator)))
		t.Setenv("GOCOVERDIR", coverDir)
		t.Setenv("PLANFILE", filepath.Join(checkout, "reviewed plan.tfplan"))
		t.Setenv("TF_WORKSPACE", "")
		t.Setenv("TF_DATA_DIR", "")
		run := func(stage atlantisDemoStage) {
			t.Helper()
			step := stage.Steps[0].Run
			cmd := exec.CommandContext(t.Context(), shell, "-c", step)
			cmd.Dir = filepath.Join(checkout, project.Dir)
			out, err := cmd.CombinedOutput()
			require.NoError(t, err, "%s\n%s", step, out)
		}
		readMessage := func() string {
			t.Helper()
			state, err := os.ReadFile(filepath.Join(checkout, "components", "terraform", "hello", "demo-hello.tfstate"))
			require.NoError(t, err)
			var result struct {
				Outputs map[string]struct{ Value string }
			}
			require.NoError(t, json.Unmarshal(state, &result))
			return result.Outputs["message"].Value
		}
		run(workflow.Plan)
		require.FileExists(t, os.Getenv("PLANFILE"))
		stack := filepath.Join(checkout, "stacks", "deploy", "demo.yaml")
		source, err := os.ReadFile(stack)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(stack, []byte(strings.Replace(string(source), "Hello from Atlantis", "Changed after review", 1)), 0o600))
		run(workflow.Apply)
		require.Equal(t, "Hello from Atlantis (demo)", readMessage())
		run(workflow.Plan)
		run(workflow.Apply)
		require.Equal(t, "Changed after review (demo)", readMessage())
	})
}
