package cloudformation

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	cockroach "github.com/cockroachdb/errors"
	"github.com/google/shlex"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/reexec"
	"github.com/cloudposse/atmos/pkg/schema"
)

// init --apply re-executes the current binary. Record the arguments in that
// child process so this test never invokes a CloudFormation deployment.
func TestMain(m *testing.M) {
	if len(os.Args) >= 5 && slices.Equal(os.Args[1:4], []string{"aws", "cfn", "apply"}) {
		if err := json.NewEncoder(os.Stdout).Encode(os.Args[1:]); err != nil || os.Args[4] == "fail" || os.Getenv(reexec.AtmosChdirEnvVar) != "" {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestInitTemplateCommand(t *testing.T) {
	project := t.TempDir()
	t.Chdir(project)
	t.Setenv("ATMOS_CLI_CONFIG_PATH", project)
	t.Setenv("ATMOS_GIT_ROOT_BASEPATH", "false")
	t.Setenv("ATMOS_BASE_PATH", "")
	require.NoError(t, os.WriteFile("queue.yaml", []byte("Resources: {}"), 0o600))
	run := func(args ...string) (string, error) {
		t.Helper()
		cmd := newInitCommand()
		cmd.Flags().StringP("stack", "s", "", "")
		cmd.Flags().Bool("dry-run", false, "")
		cmd.Flags().StringArray("profile", nil, "")
		cmd.SetArgs(args)
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		err := cmd.ExecuteContext(t.Context())
		return out.String(), err
	}
	for _, args := range [][]string{{"."}, {"missing"}, {"queue.yaml", "--name=2bad"}, {"queue.yaml", "-s", "../dev"}} {
		_, err := run(args...)
		require.Error(t, err)
	}
	out, err := run("queue.yaml", "--dry-run", "--apply")
	require.NoError(t, err)
	require.Contains(t, out, "AWS stack: queue")
	require.NoFileExists(t, "atmos.yaml")
	out, err = run("queue.yaml", "--apply", "--ci", "--name=blue", "--name=green", "--identity=ci")
	require.ErrorIs(t, err, errUtils.ErrInteractiveModeNotAvailable)
	require.Contains(t, cockroach.GetAllDetails(err), "Saved blue, green in Atmos stack dev. Deployment requires explicit approval. Run the following commands to deploy.")
	for _, name := range []string{"blue", "green"} {
		require.Contains(t, cockroach.GetAllHints(err), "atmos aws cfn apply "+name+" -s dev --auto-approve --identity=ci")
	}
	require.NotContains(t, out, `["aws","cfn","apply"`)
	require.FileExists(t, filepath.Join("stacks", "dev.yaml"))
	enableInitInteractive(t)
	out, err = run("queue.yaml", "--apply", "--name=blue", "--name=green", "--name=blue", "-s", "dev", "--identity=ci")
	require.NoError(t, err)
	for _, name := range []string{"blue", "green"} {
		require.Contains(t, out, `["aws","cfn","apply","`+name+`","-s","dev","--identity=ci"]`)
	}
	require.FileExists(t, filepath.Join("stacks", "dev.yaml"))
	out, err = run("queue.yaml", "--name=blue", "-s", "dev")
	require.NoError(t, err)
	require.Contains(t, out, "Already configured.")
	cmd := &cobra.Command{}
	cmd.SetContext(t.Context())
	cmd.Flags().StringArray("profile", nil, "")
	cmd.Flags().String("chdir", "", "")
	cmd.Flags().Bool("no-color", false, "")
	require.NoError(t, cmd.Flags().Set("chdir", "dir with spaces"))
	require.NoError(t, cmd.Flags().Set("no-color", "true"))
	require.NoError(t, cmd.Flags().Set("profile", "one"))
	require.NoError(t, cmd.Flags().Set("profile", "two"))
	var child bytes.Buffer
	cmd.SetOut(&child)
	t.Setenv(reexec.AtmosChdirEnvVar, "already-entered")
	require.ErrorContains(t, applyInitialized(cmd, "dev", []string{"blue", "fail", "later"}), "apply fail")
	require.Contains(t, child.String(), `"--profile=one","--profile=two"`)
	require.NotContains(t, child.String(), "later")
	require.NotContains(t, child.String(), "--chdir")
	require.Contains(t, child.String(), "--no-color=true")
	hint := cockroach.GetAllHints(savedApplyHelp(cmd, "dev", []string{"blue"}))
	require.Equal(t, []string{"atmos aws cfn apply blue -s dev --auto-approve '--chdir=dir with spaces' --profile=one --profile=two"}, hint)
}

func TestInitReportsReplayableApplyCommands(t *testing.T) {
	for _, dryRun := range []bool{true, false} {
		name := "save"
		if dryRun {
			name = "preview"
		}
		t.Run(name, func(t *testing.T) {
			cmd := guidedInitCommand(t)
			require.NoError(t, os.WriteFile("queue.yaml", []byte("Resources: {}"), 0o600))
			root := &cobra.Command{Use: "atmos"}
			root.AddCommand(cmd)
			project := root.PersistentFlags()
			project.StringP("chdir", "C", "", "")
			project.String("base-path", "", "")
			for _, flag := range []string{"config", "config-path", "profile"} {
				project.StringSlice(flag, nil, "")
			}
			args := []string{
				"-C", "team's infra", "init", "queue.yaml", "-s", "dev", "--ci",
				"--name=blue", "--name=green", "--base-path=project root", "--identity=release manager",
				`--config="config, primary.yaml"`, "--config=override.yaml", "--config-path=config dir",
				"--profile=dev", "--profile=west",
			}
			if dryRun {
				args = append(args, "--dry-run")
			}
			root.SetArgs(args)
			var out bytes.Buffer
			root.SetOut(&out)
			require.NoError(t, root.ExecuteContext(t.Context()))

			var commands [][]string
			for line := range strings.SplitSeq(out.String(), "\n") {
				if strings.HasPrefix(line, "  atmos ") {
					argv, err := shlex.Split(strings.TrimSpace(line))
					require.NoError(t, err)
					commands = append(commands, argv)
				}
			}
			require.Len(t, commands, 2)
			for i, instance := range []string{"blue", "green"} {
				require.Equal(t, []string{
					"atmos", "aws", "cfn", "apply", instance, "-s", "dev",
					"--base-path=project root", "--chdir=team's infra", `--config="config, primary.yaml",override.yaml`,
					"--config-path=config dir", "--identity=release manager", "--profile=dev,west",
				}, commands[i])
			}
		})
	}
}

func TestInitManifestConflicts(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "dev.yaml")
	c := &schema.AtmosConfiguration{BasePathAbsolute: dir, CloudFormationDirAbsolutePath: dir, StacksBaseAbsolutePath: dir}
	c.Stacks.IncludedPaths = []string{"*.yaml"}
	info := schema.ConfigAndStacksInfo{Stack: "dev"}
	cmd := &cobra.Command{}
	cmd.SetContext(t.Context())
	register := func(path string, fresh bool) error {
		return registerTemplate(cmd, c, fresh, &info, templateSource{path, []string{"queue"}})
	}
	require.ErrorContains(t, register(p, false), "different files")
	c.Stacks.ExcludedPaths = []string{"dev.yaml"}
	require.ErrorContains(t, register("queue.yaml", false), "unique manifest")
	c.Stacks.ExcludedPaths = nil
	write := func(path, body string) { t.Helper(); require.NoError(t, os.WriteFile(path, []byte(body), 0o600)) }
	write(p, "name: elsewhere")
	_, err := initManifest(c, "dev")
	require.ErrorContains(t, err, "declares stack")
	write(p, "name: [")
	_, err = initManifest(c, "dev")
	require.Error(t, err)
	write(p, "vars: {}")
	c.Stacks.NamePattern = "{stage}"
	_, err = initManifest(c, "dev")
	require.ErrorContains(t, err, "naming convention")
	require.NoError(t, os.Remove(p))
	tpl := filepath.Join(dir, "queue.json")
	write(filepath.Join(dir, "atmos.yaml"), "# existing")
	require.ErrorContains(t, register(tpl, true), "existing project configuration")
	require.NoError(t, register(tpl, false))
	data, err := os.ReadFile(p)
	require.NoError(t, err)
	require.Contains(t, string(data), "name: dev")
	c.Stacks.IncludedPaths = []string{"*.yml", "*.yaml"}
	write(filepath.Join(dir, "dev.yml"), "{}")
	_, err = initManifest(c, "dev")
	require.ErrorContains(t, err, "unique manifest")
}

func TestInitInheritedManifest(t *testing.T) {
	dir := t.TempDir()
	c := &schema.AtmosConfiguration{CloudFormationDirAbsolutePath: dir, StacksBaseAbsolutePath: dir, IncludeStackAbsolutePaths: []string{filepath.Join(dir, "*.yaml")}}
	path := filepath.Join(dir, "west.yaml")
	require.NoError(t, os.WriteFile(path, []byte("name: dev"), 0o600))
	orig := cfnDescribeStacks
	t.Cleanup(func() { cfnDescribeStacks = orig })
	components := map[string]any{}
	var failure error
	cfnDescribeStacks = func(*schema.AtmosConfiguration, string, []string, []string, []string, bool, bool, bool, bool, []string, auth.AuthManager) (map[string]any, error) {
		return map[string]any{"dev": map[string]any{"components": components}}, failure
	}
	components[cfg.CloudFormationComponentType] = map[string]any{"inherited": map[string]any{"atmos_stack_file": "west"}, "incomplete": map[string]any{}}
	file, names, err := existingManifest(c, "dev")
	require.NoError(t, err)
	require.Equal(t, path, file)
	require.True(t, names["inherited"])
	register := func(name string) error {
		return registerTemplate(&cobra.Command{}, c, false, &schema.ConfigAndStacksInfo{Stack: "dev"}, templateSource{filepath.Join(dir, "queue.yaml"), []string{name}})
	}
	require.ErrorContains(t, register("inherited"), "defined by an import")
	// Inventory can resolve a logical stack through a templated manifest, but
	// initialization must not overwrite the template or create a shadow stack.
	templated := filepath.Join(dir, "west.yaml.tmpl")
	require.NoError(t, os.WriteFile(templated, []byte("name: {{ .stage }}"), 0o600))
	components[cfg.CloudFormationComponentType] = map[string]any{"inherited": map[string]any{"atmos_stack_file": "west.yaml.tmpl"}}
	require.ErrorContains(t, register("queue"), "cannot edit templated manifest")
	data, err := os.ReadFile(templated)
	require.NoError(t, err)
	require.Equal(t, "name: {{ .stage }}", string(data))
	require.NoFileExists(t, filepath.Join(dir, "dev.yaml"))
	// Preserve a directory if a resolved manifest has been replaced since discovery.
	require.NoError(t, os.Mkdir(filepath.Join(dir, "replaced.yaml"), 0o700))
	components[cfg.CloudFormationComponentType] = map[string]any{"inherited": map[string]any{"atmos_stack_file": "replaced.yaml"}}
	require.Error(t, register("queue"))
	require.DirExists(t, filepath.Join(dir, "replaced.yaml"))
	components["terraform"] = map[string]any{"other": map[string]any{"atmos_stack_file": "east"}}
	_, _, err = existingManifest(c, "dev")
	require.ErrorContains(t, err, "multiple manifests")
	clear(components)
	file, _, err = existingManifest(c, "dev")
	require.NoError(t, err)
	require.Empty(t, file)
	failure = errors.New("inventory unavailable")
	_, _, err = existingManifest(c, "dev")
	require.ErrorIs(t, err, failure)
}

func TestInitNestedManifestApplyLookup(t *testing.T) {
	cmd := guidedInitCommand(t)
	require.NoError(t, os.WriteFile("atmos.yaml", []byte(strings.Replace(starterConfig, "*.yaml", "deploy/*.yaml", 1)), 0o600))
	require.NoError(t, os.WriteFile("queue.yaml", []byte("Resources: {}"), 0o600))
	cmd.SetArgs([]string{"queue.yaml", "-s", "dev", "--ci"})
	var out bytes.Buffer
	cmd.SetOut(&out)
	require.NoError(t, cmd.ExecuteContext(t.Context()))
	require.Contains(t, out.String(), "atmos aws cfn apply queue -s dev")

	info := schema.ConfigAndStacksInfo{Stack: "dev"}
	config, err := cfg.InitCliConfig(info, true)
	require.NoError(t, err)
	file, entries, err := existingManifest(&config, info.Stack)
	require.NoError(t, err)
	require.Equal(t, filepath.Join(config.StacksBaseAbsolutePath, "deploy", "dev.yaml"), file)
	require.True(t, entries["queue"])
}

func TestInitExternalBasePath(t *testing.T) {
	cmd := guidedInitCommand(t)
	cmd.SetContext(t.Context())
	base := filepath.Join(t.TempDir(), "project, infra")
	require.NoError(t, os.Mkdir(base, 0o700))
	template := filepath.Join(base, "queue.yaml")
	require.NoError(t, os.WriteFile(template, []byte("Resources: {}"), 0o600))
	info := schema.ConfigAndStacksInfo{AtmosBasePath: base, Stack: "dev"}
	var out bytes.Buffer
	cmd.SetOut(&out)
	require.NoError(t, initializeTemplate(cmd, templateSource{template, []string{"queue"}}, &info, false, false))
	file := filepath.Join(base, "atmos.yaml")
	require.FileExists(t, file)
	require.FileExists(t, filepath.Join(base, "stacks", "dev.yaml"))
	require.NoFileExists(t, "atmos.yaml")
	require.NoDirExists(t, "stacks")
	_, printed, found := strings.Cut(out.String(), "  atmos ")
	require.True(t, found)
	args, err := shlex.Split(printed)
	require.NoError(t, err)
	replay := &cobra.Command{}
	configFiles := replay.Flags().StringSlice("config", nil, "")
	replay.Flags().StringP("stack", "s", "", "")
	require.NoError(t, replay.ParseFlags(args))
	require.Equal(t, []string{file}, *configFiles)
	config, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{AtmosConfigFilesFromArg: *configFiles}, true)
	require.NoError(t, err)
	manifest, components, err := existingManifest(&config, "dev")
	require.NoError(t, err)
	require.Equal(t, filepath.Join(base, "stacks", "dev.yaml"), manifest)
	require.True(t, components["queue"])
}

func TestInitExistingNestedManifestIdentity(t *testing.T) {
	cmd := guidedInitCommand(t)
	require.NoError(t, os.WriteFile("atmos.yaml", []byte(strings.Replace(starterConfig, "*.yaml", "deploy/*.yaml", 1)), 0o600))
	require.NoError(t, os.WriteFile("queue.yaml", []byte("Resources: {}"), 0o600))
	dir := filepath.Join("stacks", "deploy")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	path := filepath.Join(dir, "dev.yaml")
	original := []byte("vars: {}\n")
	require.NoError(t, os.WriteFile(path, original, 0o600))
	cmd.SetArgs([]string{"queue.yaml", "-s", "dev", "--ci"})
	err := cmd.ExecuteContext(t.Context())
	require.ErrorContains(t, err, "deploy/dev")
	actual, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, original, actual)
}

func TestInitFreshProjectStackPaths(t *testing.T) {
	cmd := guidedInitCommand(t)
	t.Setenv("ATMOS_STACKS_BASE_PATH", "custom")
	t.Setenv("ATMOS_STACKS_INCLUDED_PATHS", "deploy/*.yaml")
	t.Setenv("ATMOS_STACKS_EXCLUDED_PATHS", "deploy/hidden.yaml")
	require.NoError(t, os.WriteFile("queue.yaml", []byte("Resources: {}"), 0o600))
	cmd.SetArgs([]string{"queue.yaml", "-s", "dev", "--ci"})
	require.NoError(t, cmd.ExecuteContext(t.Context()))
	require.NoDirExists(t, "stacks")
	for _, key := range []string{"ATMOS_STACKS_BASE_PATH", "ATMOS_STACKS_INCLUDED_PATHS", "ATMOS_STACKS_EXCLUDED_PATHS"} {
		t.Setenv(key, "")
	}
	config, err := cfg.InitCliConfig(schema.ConfigAndStacksInfo{Stack: "dev"}, true)
	require.NoError(t, err)
	require.Equal(t, "custom", config.Stacks.BasePath)
	require.Equal(t, []string{"deploy/*.yaml"}, config.Stacks.IncludedPaths)
	require.Equal(t, []string{"deploy/hidden.yaml"}, config.Stacks.ExcludedPaths)
	file, entries, err := existingManifest(&config, "dev")
	require.NoError(t, err)
	require.Equal(t, filepath.Join(config.StacksBaseAbsolutePath, "deploy", "dev.yaml"), file)
	require.True(t, entries["queue"])
}
