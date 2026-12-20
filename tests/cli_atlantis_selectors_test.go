package tests

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/cloudposse/atmos/pkg/ansi"
	"github.com/cloudposse/atmos/pkg/atlantis"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestCLIAtlantisMetadataSelectors(t *testing.T) {
	ensureAtmosRunner(t)
	dir := t.TempDir()
	runGit(t, dir, "init", "--quiet")
	write := func(name, contents string) {
		t.Helper()
		path := filepath.Join(dir, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(contents), 0o600))
	}
	write("atmos.yaml", `base_path: .
components:
  terraform:
    base_path: components/terraform
stacks:
  base_path: stacks
  included_paths: [deploy/*]
integrations:
  atlantis:
    path: atlantis.yaml
`)
	write("components/terraform/app/main.tf", "")
	write("stacks/catalog/app.yaml", `components:
  terraform:
    app:
      metadata:
        labels: {atlantis: true, team: platform}
        tags: [ci, shared]
`)
	write("stacks/deploy/dev.yaml", "name: dev\nimport: [catalog/app]\n")
	write("stacks/deploy/qa.yaml", `name: qa
import: [catalog/app]
components:
  terraform:
    app:
      metadata:
        labels: {atlantis: false, team: quality}
`)

	run := func(flags ...string) ([]byte, error) {
		t.Helper()
		args := append([]string{"atlantis", "generate", "repo-config"}, flags...)
		cmd := atmosRunner.CommandContext(t.Context(), args...)
		cmd.Dir = dir
		return cmd.CombinedOutput()
	}
	readConfig := func(t *testing.T) schema.AtlantisConfigOutput {
		t.Helper()
		contents, err := os.ReadFile(filepath.Join(dir, "atlantis.yaml"))
		require.NoError(t, err)
		var config schema.AtlantisConfigOutput
		require.NoError(t, yaml.Unmarshal(contents, &config))
		return config
	}
	assertSelection := func(t *testing.T, want []string, scoped bool) {
		t.Helper()
		got := readConfig(t)
		var names []string
		for _, project := range got.Projects {
			names = append(names, project.Name)
			require.Equal(t, "atmos", project.Workflow, project.Name)
		}
		require.ElementsMatch(t, want, names)
		if len(want) == 0 {
			require.Empty(t, got.Workflows)
			require.NotNil(t, got.Autodiscover)
			require.Equal(t, "disabled", got.Autodiscover.Mode)
			return
		}
		workflow := make(map[string]any, 2)
		for _, action := range []string{"plan", "apply"} {
			var steps []any
			if scoped {
				// In this fixture a non-empty selector selects exactly one app deployment.
				require.Len(t, want, 1)
				stack, found := strings.CutSuffix(want[0], "-app")
				require.True(t, found)
				steps = append(steps, map[string]any{"env": map[string]any{
					"name": atlantis.ProjectScopeEnv, "value": `[["` + stack + `","app","deploy/` + stack + `"]]`,
				}})
			}
			steps = append(steps, map[string]any{"run": "atmos terraform " + action})
			workflow[action] = map[string]any{"steps": steps}
		}
		require.Equal(t, map[string]any{"atmos": workflow}, got.Workflows)
	}
	for _, tc := range []struct {
		name     string
		flags    []string
		projects []string
	}{
		{"bare", nil, []string{"dev-app", "qa-app"}},
		{"boolean label", []string{"--label=atlantis:true"}, []string{"dev-app"}},
		{"repeated aliases and any tag", []string{"--labels=team=platform", "--label=atlantis:true", "--tag=other", "--tags=ci"}, []string{"dev-app"}},
		{"last label wins", []string{"--labels=atlantis=true", "--label=atlantis:false"}, []string{"qa-app"}},
		{"stack intersection", []string{"--stacks=qa", "--label=atlantis:true"}, nil},
		{"component intersection", []string{"--components=missing", "--label=atlantis:true"}, nil},
		{"tag intersection", []string{"--tags=other", "--labels=atlantis:true"}, nil},
		{"match all labels", []string{"--labels=atlantis:true,team:quality"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := run(tc.flags...)
			require.NoError(t, err, "%s", out)
			assertSelection(t, tc.projects, len(tc.flags) > 0)
		})
	}
	t.Run("affected changes intersect labels", func(t *testing.T) {
		const remote = "https://github.com/example/atlantis-selector-test.git"
		runGit(t, dir, "remote", "add", "origin", remote)
		runGit(t, dir, "add", "atmos.yaml", "stacks", "components")
		runGit(t, dir, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false", "commit", "-qm", "before")
		base := filepath.Join(t.TempDir(), "base")
		runGit(t, dir, "clone", "--quiet", "--no-local", dir, base)
		runGit(t, base, "remote", "set-url", "origin", remote)

		for _, flags := range [][]string{
			{"--affected-only", "--repo-path", base},
			{"--affected-only", "--repo-path", base, "--label=atlantis:true"},
		} {
			write("atlantis.yaml", "version: 3\nprojects: [{name: stale, dir: .}]\n")
			out, err := run(flags...)
			require.NoError(t, err, "%s", out)
			assertSelection(t, nil, true)
		}

		write("stacks/deploy/dev.yaml", "name: dev\nimport: [catalog/app]\nvars: {replicas: 2}\n")
		runGit(t, dir, "add", "stacks")
		runGit(t, dir, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false", "commit", "-qm", "change dev")
		for _, tc := range []struct {
			label string
			want  []string
		}{
			{"atlantis:true", []string{"dev-app"}},
			{"atlantis:false", nil},
		} {
			out, err := run("--affected-only", "--repo-path", base, "--label", tc.label)
			require.NoError(t, err, "%s", out)
			assertSelection(t, tc.want, true)
		}
	})
	t.Run("invalid selector preserves file", func(t *testing.T) {
		write("atlantis.yaml", "previous contents")
		for _, tc := range []struct{ arg, message string }{
			{"--label=atlantis", "expected key=value or key:value"},
			{"--label=", "empty --label/--labels selector"},
			{"--labels=", "empty --label/--labels selector"},
			{"--labels= , , ", "empty --label/--labels selector"},
			{"--tag=", "empty --tag/--tags selector"},
			{"--tags=, ,", "empty --tag/--tags selector"},
		} {
			out, err := run(tc.arg)
			require.Error(t, err, "%s", tc.arg)
			require.Contains(t, ansi.Strip(string(out)), tc.message)
			contents, err := os.ReadFile(filepath.Join(dir, "atlantis.yaml"))
			require.NoError(t, err)
			require.Equal(t, "previous contents", string(contents))
		}
	})
}
