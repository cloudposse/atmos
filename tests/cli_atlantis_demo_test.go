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
	require.NoError(t, os.CopyFS(projectDir, os.DirFS("../examples/atlantis")))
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
	require.Len(t, config.Workflows, 1)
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
			"components/terraform/hello/**/*", "stacks/deploy/" + stack + ".yaml",
		}, project.Autoplan.WhenModified)
		workflow, ok := config.Workflows[project.Workflow]
		require.True(t, ok)
		require.Len(t, workflow.Plan.Steps, 1)
		require.Len(t, workflow.Apply.Steps, 1)
		require.Equal(t, "atmos terraform plan", workflow.Plan.Steps[0].Run)
		require.Equal(t, "atmos terraform apply", workflow.Apply.Steps[0].Run)
	}
	require.Equal(t, "atmos", projects["demo-hello"].Workflow)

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
			setAtlantisRunEnv(t, &project)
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

func TestCLIAtlantisExplicitConfig(t *testing.T) {
	ensureAtmosRunner(t)
	repo := t.TempDir()
	require.NoError(t, os.CopyFS(repo, os.DirFS("../examples/atlantis")))
	runGit(t, repo, "init", "--quiet")
	const base = "custom config.yaml"
	const overlay = "ci overlay.yaml"
	const overlaysDir = "team overlays"
	require.NoError(t, os.Rename(filepath.Join(repo, "atmos.yaml"), filepath.Join(repo, base)))
	require.NoError(t, os.WriteFile(filepath.Join(repo, overlay), []byte("logs:\n  level: Info\n"), 0o600))
	require.NoError(t, os.Mkdir(filepath.Join(repo, overlaysDir), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(repo, overlaysDir, "atmos.yaml"), []byte("logs:\n  level: Info\n"), 0o600))
	// Directory selection reads its named config and imports; arbitrary siblings are ignored.
	require.NoError(t, os.WriteFile(filepath.Join(repo, overlaysDir, "unused.yaml"), []byte("invalid: ["), 0o600))
	t.Setenv("ATMOS_CONFIG", "")
	t.Setenv("ATMOS_CONFIG_PATH", "")
	runner := atmosRunner.CommandContext(t.Context(), "atlantis", "generate", "repo-config", "--config", base, "--config", overlay, "--config-path", overlaysDir)
	runner.Dir = repo
	output, err := runner.CombinedOutput()
	require.NoError(t, err, "%s", output)
	data, err := os.ReadFile(filepath.Join(repo, "atlantis.yaml"))
	require.NoError(t, err)
	var config atlantisDemoConfig
	require.NoError(t, yaml.Unmarshal(data, &config))
	require.Len(t, config.Projects, 2)
	project := config.Projects[0]
	require.Contains(t, project.Autoplan.WhenModified, base)
	require.Contains(t, project.Autoplan.WhenModified, overlay)
	require.Contains(t, project.Autoplan.WhenModified, overlaysDir+"/atmos.yaml")
	require.Contains(t, project.Autoplan.WhenModified, overlaysDir+"/.atmos.d/**/*")
	require.NotContains(t, project.Autoplan.WhenModified, "atmos.yaml")
	workflow := config.Workflows[project.Workflow]
	for _, stage := range []atlantisDemoStage{workflow.Plan, workflow.Apply} {
		require.Contains(t, stage.Steps[0].Run, base)
		require.Contains(t, stage.Steps[0].Run, overlay)
		require.Contains(t, stage.Steps[0].Run, "--config-path="+overlaysDir)
		require.NotContains(t, stage.Steps[0].Run, repo)
	}
	t.Run("run from a fresh checkout", func(t *testing.T) {
		terraform := RequireTerraformPath(t)
		shell := requireExecutablePath(t, "sh", "running the generated Atlantis workflow")
		runGit(t, repo, "add", ".")
		runGit(t, repo, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false", "commit", "-qm", "explicit config fixture")
		checkout := filepath.Join(t.TempDir(), "checkout")
		runGit(t, repo, "clone", "--quiet", "--no-local", repo, checkout)
		t.Setenv("PATH", strings.Join([]string{filepath.Dir(atmosRunner.BinaryPath()), filepath.Dir(terraform), os.Getenv("PATH")}, string(os.PathListSeparator)))
		setAtlantisRunEnv(t, &project)
		t.Setenv("PLANFILE", filepath.Join(t.TempDir(), "reviewed.tfplan"))
		for _, stage := range []atlantisDemoStage{workflow.Plan, workflow.Apply} {
			cmd := exec.CommandContext(t.Context(), shell, "-c", stage.Steps[0].Run)
			cmd.Dir = filepath.Join(checkout, project.Dir)
			out, err := cmd.CombinedOutput()
			require.NoError(t, err, "%s", out)
		}
	})
}

func setAtlantisRunEnv(t *testing.T, project *schema.AtlantisProjectConfig) {
	t.Helper()
	t.Setenv("PROJECT_NAME", project.Name)
	t.Setenv("WORKSPACE", project.Workspace)
	t.Setenv("REPO_REL_DIR", project.Dir)
	t.Setenv("PULL_NUM", "1")
	t.Setenv("ATLANTIS_TERRAFORM_VERSION", "1.10.0")
	t.Setenv("ATMOS_ATLANTIS_APPROVAL_DIR", "")
}
