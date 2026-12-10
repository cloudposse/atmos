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

type atlantisDemoConfig struct {
	Version   int
	Projects  []schema.AtlantisProjectConfig
	Workflows map[string]struct{ Plan, Apply atlantisDemoStage }
}

func TestCLIAtlantisDemo(t *testing.T) {
	ensureAtmosRunner(t)
	projectDir := t.TempDir()
	require.NoError(t, os.CopyFS(projectDir, os.DirFS("../examples/demo-atlantis")))
	runGit(t, projectDir, "init", "--quiet")

	generate := func(t *testing.T, flags ...string) atlantisDemoConfig {
		t.Helper()
		args := append([]string{"atlantis", "generate", "repo-config"}, flags...)
		cmd := atmosRunner.CommandContext(t.Context(), args...)
		cmd.Dir = projectDir
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", out)
		data, err := os.ReadFile(filepath.Join(projectDir, "atlantis.yaml"))
		require.NoError(t, err)
		var config atlantisDemoConfig
		require.NoError(t, yaml.Unmarshal(data, &config))
		return config
	}

	t.Run("optional scope", func(t *testing.T) {
		for _, flags := range [][]string{
			{"--label=atlantis:true"},
			{"--stacks", "demo", "--components", "hello"},
		} {
			config := generate(t, flags...)
			require.Len(t, config.Projects, 1, "%v", flags)
			require.Equal(t, "demo-hello", config.Projects[0].Name)
			require.Len(t, config.Workflows, 1)
			require.Contains(t, config.Workflows, config.Projects[0].Workflow)
		}
	})

	config := generate(t)
	require.Equal(t, 3, config.Version)
	require.Len(t, config.Projects, 2)
	require.Len(t, config.Workflows, 2)
	projects := make(map[string]schema.AtlantisProjectConfig)
	for _, project := range config.Projects {
		projects[project.Name] = project
	}
	for _, stack := range []string{"demo", "qa"} {
		project, ok := projects[stack+"-hello"]
		require.True(t, ok, "missing project for %s", stack)
		require.Equal(t, "default", project.Workspace)
		require.Equal(t, ".", project.Dir)
		require.Equal(t, []string{"approved"}, project.ApplyRequirements)
		require.True(t, project.Autoplan.Enabled)
		require.ElementsMatch(t, []string{
			"components/terraform/hello/**/*", "stacks/deploy/" + stack + ".yaml", "atmos.yaml", "atlantis.yaml", "atmos.d/**/*", ".atmos.d/**/*",
		}, project.Autoplan.WhenModified)
		workflow, ok := config.Workflows[project.Workflow]
		require.True(t, ok)
		require.Len(t, workflow.Plan.Steps, 1)
		require.Len(t, workflow.Apply.Steps, 1)
		require.True(t, strings.HasPrefix(workflow.Plan.Steps[0].Run, "atmos terraform plan "))
		require.True(t, strings.HasPrefix(workflow.Apply.Steps[0].Run, "atmos terraform apply "))
	}
	require.NotEqual(t, projects["demo-hello"].Workflow, projects["qa-hello"].Workflow)

	t.Run("reviewed local plans", func(t *testing.T) {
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
		t.Setenv("TF_WORKSPACE", "")
		t.Setenv("TF_DATA_DIR", "")
		planPath := func(project string) string { return filepath.Join(checkout, project+" reviewed plan.tfplan") }
		run := func(name string, stage atlantisDemoStage) {
			t.Helper()
			project := projects[name]
			t.Setenv("PLANFILE", planPath(name))
			step := stage.Steps[0].Run
			cmd := exec.CommandContext(t.Context(), shell, "-c", step)
			cmd.Dir = filepath.Join(checkout, project.Dir)
			out, err := cmd.CombinedOutput()
			require.NoError(t, err, "%s\n%s", step, out)
		}
		readMessage := func(name string) string {
			t.Helper()
			state, err := os.ReadFile(filepath.Join(checkout, "components", "terraform", "hello", name+".tfstate"))
			require.NoError(t, err)
			var result struct {
				Outputs map[string]struct{ Value string }
			}
			require.NoError(t, json.Unmarshal(state, &result))
			return result.Outputs["message"].Value
		}

		demo := config.Workflows[projects["demo-hello"].Workflow]
		qa := config.Workflows[projects["qa-hello"].Workflow]
		run("demo-hello", demo.Plan)
		run("qa-hello", qa.Plan)
		require.FileExists(t, planPath("demo-hello"))
		require.FileExists(t, planPath("qa-hello"))
		stack := filepath.Join(checkout, "stacks", "deploy", "demo.yaml")
		source, err := os.ReadFile(stack)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(stack, []byte(strings.Replace(string(source), "Hello from Atlantis", "Changed after review", 1)), 0o600))
		run("demo-hello", demo.Apply)
		run("qa-hello", qa.Apply)
		require.Equal(t, "Hello from Atlantis (demo)", readMessage("demo-hello"))
		require.Equal(t, "Hello from QA (qa)", readMessage("qa-hello"))

		run("demo-hello", demo.Plan)
		run("demo-hello", demo.Apply)
		require.Equal(t, "Changed after review (demo)", readMessage("demo-hello"))
		require.Equal(t, "Hello from QA (qa)", readMessage("qa-hello"))
	})
}
