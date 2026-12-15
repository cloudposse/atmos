package exec

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/cloudposse/atmos/pkg/component/configuration"
	"github.com/cloudposse/atmos/pkg/function/yamlsource"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

// revisionConfigurationRuntime composes the generated runtime and revision mocks,
// because a revision-capable provider implements both schema interfaces.
type revisionConfigurationRuntime struct {
	*MockComponentConfigurationRuntime
	*MockComponentConfigurationRevisionRuntime
}

func affectedConfigurationDefinitions(names ...string) map[string]map[string]any {
	components := map[string]any{}
	for _, name := range names {
		components[name] = map[string]any{"source": "./modules/unit", "vars": map[string]any{}}
	}
	return map[string]map[string]any{"live": {"name": "live", "components": map[string]any{"terraform": components}}}
}

func TestAffectedConfigurationRevisions(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		before, after        []string
		want                 string
		deleted              bool
		forkErr, discoverErr error
	}{
		{name: "addition", before: []string{"network", "app"}, after: []string{"network", "network-v2", "app"}, want: "network-v2"},
		{name: "removal", before: []string{"network", "old"}, after: []string{"network"}, want: "old", deleted: true},
		{name: "fork canceled", after: []string{"network"}, forkErr: context.Canceled},
		{name: "BASE discovery failed", after: []string{"network"}, discoverErr: errUtils.ErrPluginProtocol},
		{name: "unchanged", before: []string{"network", "app"}, after: []string{"network", "app"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			headRoot, head := affectedPolicyRepo(t, map[string]string{"README": "unchanged"})
			baseRoot, base := affectedPolicyRepo(t, map[string]string{"README": "unchanged"})
			config := affectedPolicyTestConfig(headRoot)
			config.TerraformDirAbsolutePath = filepath.Join(headRoot, "components", "terraform")
			config.HelmfileDirAbsolutePath = filepath.Join(headRoot, "components", "helmfile")
			config.PackerDirAbsolutePath = filepath.Join(headRoot, "components", "packer")
			config.Components.Terraform.ConfigurationProviders = map[string]schema.ComponentConfiguration{"terragrunt": {Enabled: true, Discovery: schema.ComponentDiscoveryConfig{Enabled: true}}}
			ctrl := gomock.NewController(t)
			current := NewMockComponentConfigurationRuntime(ctrl)
			current.EXPECT().Discover(gomock.Any()).Return(affectedConfigurationDefinitions(tc.after...), nil).AnyTimes()
			previous := NewMockComponentConfigurationRuntime(ctrl)
			previous.EXPECT().Discover(gomock.Any()).Return(affectedConfigurationDefinitions(tc.before...), tc.discoverErr).AnyTimes()
			forked := false
			revisions := NewMockComponentConfigurationRevisionRuntime(ctrl)
			revisions.EXPECT().ForRevision(baseRoot).DoAndReturn(func(string) (schema.ComponentConfigurationRuntime, error) {
				forked = true
				return previous, tc.forkErr
			}).Times(1)
			runtime := &revisionConfigurationRuntime{MockComponentConfigurationRuntime: current, MockComponentConfigurationRevisionRuntime: revisions}
			config.ComponentConfigurations = runtime
			affected, _, _, err := executeDescribeAffected(config, headRoot, baseRoot, head, base, false, false, "", false, false, nil, AffectedFilter{}, nil, true, DescribeStacksErrorOptions{})
			require.True(t, forked, "BASE must discover independently")
			require.Same(t, runtime, config.ComponentConfigurations, "restore HEAD for dependent expansion and execution")
			require.Equal(t, headRoot, config.BasePathAbsolute)
			if tc.forkErr != nil {
				require.ErrorIs(t, err, tc.forkErr)
				return
			}
			if tc.discoverErr != nil {
				require.ErrorIs(t, err, tc.discoverErr)
				return
			}
			require.NoError(t, err)
			if tc.want == "" {
				require.Empty(t, affected)
			} else {
				require.Len(t, affected, 1)
				require.Equal(t, tc.want, affected[0].Component)
				require.Equal(t, tc.deleted, affected[0].Deleted)
			}
		})
	}
}

func TestAffectedConfigurationOutputBindings(t *testing.T) {
	config := &schema.AtmosConfiguration{}
	comparison := affectedInventoryConfig(config)
	require.False(t, config.CompareComponentOutputs, "ordinary resolution must keep loading outputs")

	// An unprovisioned dependency can be compared across revisions with no backend.
	ref := yamlsource.Source{Tag: "!terraform.state", Argument: "network .cidr", ComponentOutput: true}
	bound, err := processCustomTagsWithContext(comparison, ref.Encode(), "dev", nil, nil, nil)
	require.NoError(t, err)
	require.Equal(t, ref.Encode(), bound)
	ref.Argument = "network .subnet"
	renamed, err := processCustomTagsWithContext(comparison, ref.Encode(), "dev", nil, nil, nil)
	require.NoError(t, err)
	require.False(t, deepEqualValues(bound, renamed), "changing the output name must affect the consumer")

	// An authored state lookup in the same inventory is still evaluated. Its invalid
	// arguments produce a diagnostic without contacting any backend.
	authored := yamlsource.Source{Tag: "!terraform.state"}
	_, err = processCustomTagsWithContext(comparison, authored.Encode(), "dev", nil, nil, nil)
	require.Error(t, err)
}

func TestAffectedConfigurationForkErrors(t *testing.T) {
	require.NoError(t, rebaseConfigurationDiscovery(&schema.AtmosConfiguration{}))
	ctrl := gomock.NewController(t)
	original := NewMockComponentConfigurationRuntime(ctrl)
	config := &schema.AtmosConfiguration{ComponentConfigurations: original}
	require.ErrorIs(t, rebaseConfigurationDiscovery(config), errUtils.ErrPluginUnsupportedExtension)
	require.Same(t, original, config.ComponentConfigurations)
	for _, failure := range []error{context.Canceled, errUtils.ErrPluginInvalidConfig} {
		revisions := NewMockComponentConfigurationRevisionRuntime(ctrl)
		revisions.EXPECT().ForRevision(gomock.Any()).Return(nil, failure).Times(1)
		runtime := &revisionConfigurationRuntime{MockComponentConfigurationRuntime: original, MockComponentConfigurationRevisionRuntime: revisions}
		config.ComponentConfigurations = runtime
		require.ErrorIs(t, rebaseConfigurationDiscovery(config), failure)
		require.Same(t, runtime, config.ComponentConfigurations)
	}
}

// TestAffectedConfigurationWatchRootSpelling reproduces the Windows runner, where
// base_path resolves to the long form of TEMP (runneradmin) while changed files
// are joined to the 8.3 form the CLI's working directory uses (RUNNER~1). A
// symlinked repository root gives the same two spellings of one directory.
func TestAffectedConfigurationWatchRootSpelling(t *testing.T) {
	temp, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	repo := filepath.Join(temp, "repo")
	require.NoError(t, os.MkdirAll(filepath.Join(repo, "project", "modules", "unit"), 0o755))
	link := filepath.Join(temp, "link")
	if err := os.Symlink(repo, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	config := &schema.AtmosConfiguration{BasePathAbsolute: filepath.Join(repo, "project")}
	settings := map[string]any{"configuration": map[string]any{"provider": "terragrunt", schema.ConfigurationOwnedKey: true}}
	watches := func() []schema.ComponentDependency {
		deps := []schema.ComponentDependency{{Kind: "folder", Path: "modules/unit"}}
		require.True(t, configuration.WatchPaths(config, settings, deps))
		return deps
	}

	match := func(index *changedFilesIndex, deps []schema.ComponentDependency, provider bool) (bool, string, string) {
		resolvedIndex, matched := configurationMatchInputs(index, deps, provider)
		changed, kind, path, err := isComponentDependentFolderOrFileChangedIndexed(resolvedIndex, matched)
		require.NoError(t, err)
		return changed, kind, configuration.ConfiguredDependencyPath(deps, matched, path)
	}

	deps := watches()
	index := newChangedFilesIndex(config, []string{"project/modules/unit/main.tf"}, link)
	changed, _, _, err := isComponentDependentFolderOrFileChangedIndexed(index, deps)
	require.NoError(t, err)
	require.False(t, changed, "precondition: the two spellings differ")

	changed, kind, path := match(index, deps, true)
	require.True(t, changed)
	require.Equal(t, "folder", kind)
	require.Equal(t, filepath.Join(repo, "project", "modules", "unit"), path, "report the configured spelling")

	other := newChangedFilesIndex(config, []string{"project/modules/other/main.tf"}, link)
	changed, _, _ = match(other, watches(), true)
	require.False(t, changed, "a change outside the watch must not select the unit")

	// YAML dependencies keep exact matching.
	changed, _, _ = match(index, watches(), false)
	require.False(t, changed)
}

// Native discovery starts during configuration initialization, so the command's cancellation must reach it.
func TestParseDescribeAffectedCliArgsPassesCommandContext(t *testing.T) {
	for _, yamlInventory := range []bool{false, true} {
		name := "discovery only"
		if yamlInventory {
			name = "YAML and discovery"
		}
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			config := `base_path: "."
components:
  terraform:
    base_path: components/terraform
    terragrunt:
      enabled: true
      discovery:
        enabled: true
        included_paths: ["live/**"]
`
			if yamlInventory {
				config += `stacks:
  base_path: stacks
  included_paths: ["**/*"]
  name_template: "{{ .vars.stage }}"
`
				// Configured YAML inventory must exist before discovery can start.
				require.NoError(t, os.MkdirAll(filepath.Join(root, "stacks"), 0o755))
				require.NoError(t, os.WriteFile(filepath.Join(root, "stacks", "dev.yaml"), []byte("vars:\n  stage: dev\n"), 0o600))
			}
			require.NoError(t, os.WriteFile(filepath.Join(root, "atmos.yaml"), []byte(config), 0o600))
			t.Setenv("ATMOS_CLI_CONFIG_PATH", root)
			t.Setenv("ATMOS_BASE_PATH", root)
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			cmd := &cobra.Command{Use: "affected"}
			cmd.Flags().AddFlagSet(newDescribeAffectedFlagSet())
			cmd.Flags().StringSlice("profile", nil, "")
			cmd.Flags().StringSlice("config-path", nil, "")
			cmd.Flags().StringSlice("config", nil, "")
			cmd.Flags().String("base-path", "", "")
			cmd.SetContext(ctx)
			_, err := ParseDescribeAffectedCliArgs(cmd, nil)
			require.ErrorIs(t, err, context.Canceled)
		})
	}
}

func TestResolvedChangedFilesPerIndex(t *testing.T) {
	first := &changedFilesIndex{allFiles: []string{filepath.Join(t.TempDir(), "first")}}
	second := &changedFilesIndex{allFiles: []string{filepath.Join(t.TempDir(), "second")}}
	const n = 20
	results := make(chan *changedFilesIndex, n)
	for range n {
		go func() { results <- resolvedChangedFiles(first) }()
	}
	initial := <-results
	for i := 1; i < n; i++ {
		require.Same(t, initial, <-results)
	}
	require.NotSame(t, initial, resolvedChangedFiles(second))
	require.Same(t, initial, resolvedChangedFiles(first))
}

// watchFixture builds a project with many units that each watch their own files and folder,
// plus a changed-file set that touches only some of them.
func watchFixture(t testing.TB, units, changed int) (*changedFilesIndex, [][]schema.ComponentDependency) {
	t.Helper()
	root := t.TempDir()
	config := &schema.AtmosConfiguration{BasePathAbsolute: root, BasePath: root}
	files := make([]string, 0, changed)
	for i := 0; i < changed; i++ {
		files = append(files, filepath.Join("docs", "generated", "file-"+itoa(i)+".md"))
	}
	files = append(files, filepath.Join("live", "unit-7", "extra.tfvars"), filepath.Join("modules", "shared", "deep", "main.tf"))
	deps := make([][]schema.ComponentDependency, units)
	for i := range deps {
		unit := filepath.Join(root, "live", "unit-"+itoa(i))
		deps[i] = []schema.ComponentDependency{
			{Kind: "file", Path: filepath.Join(unit, "terragrunt.hcl")},
			{Kind: "file", Path: filepath.Join(unit, "extra.tfvars")},
			{Kind: "folder", Path: filepath.Join(root, "modules", "mod-"+itoa(i%10))},
		}
	}
	// Unit 3 consumes the shared module folder, unit 4 watches a glob.
	deps[3] = append(deps[3], schema.ComponentDependency{Kind: "folder", Path: filepath.Join(root, "modules", "shared")})
	deps[4] = append(deps[4], schema.ComponentDependency{Kind: "folder", Path: filepath.Join(root, "docs", "generated", "file-1[0-9].md")})
	return newChangedFilesIndex(config, files, root), deps
}

func itoa(i int) string { return strconv.Itoa(i) }

func TestFileWatchSelectionUsesIndex(t *testing.T) {
	index, deps := watchFixture(t, 300, 9000)
	var selected []int
	for unit := range deps {
		changed, _, _, err := isComponentDependentFolderOrFileChangedIndexed(index, deps[unit])
		require.NoError(t, err)
		if changed {
			selected = append(selected, unit)
		}
	}
	// Unit 3 watches the changed shared module, unit 7 has a changed var file, and unit 4 watches
	// a glob that matches generated documents: literal and glob watches agree on the result.
	require.Equal(t, []int{3, 4, 7}, selected)

	// Literal watches are answered from the index: only the one glob watch scans the change set.
	// Matching every watch against every changed file made selection grow with units times files.
	scans := watchPatternScans.Load()
	for unit := range deps {
		_, _, _, err := isComponentDependentFolderOrFileChangedIndexed(index, deps[unit])
		require.NoError(t, err)
	}
	require.LessOrEqual(t, watchPatternScans.Load()-scans, int64(1), "literal watches must not scan every changed file")
}

func TestFileWatchFolderSemantics(t *testing.T) {
	root := t.TempDir()
	config := &schema.AtmosConfiguration{BasePathAbsolute: root, BasePath: root}
	index := newChangedFilesIndex(config, []string{filepath.Join("modules", "a", "b", "main.tf"), "top.md"}, root)
	for _, tc := range []struct {
		name string
		dep  schema.ComponentDependency
		want bool
	}{
		{"folder contains change", schema.ComponentDependency{Kind: "folder", Path: filepath.Join(root, "modules", "a")}, true},
		{"nested folder", schema.ComponentDependency{Kind: "folder", Path: filepath.Join(root, "modules", "a", "b")}, true},
		{"project root", schema.ComponentDependency{Kind: "folder", Path: root}, true},
		{"sibling prefix is not contained", schema.ComponentDependency{Kind: "folder", Path: filepath.Join(root, "modules", "a", "b", "mai")}, false},
		{"other folder", schema.ComponentDependency{Kind: "folder", Path: filepath.Join(root, "modules", "c")}, false},
		{"exact file", schema.ComponentDependency{Kind: "file", Path: filepath.Join(root, "top.md")}, true},
		{"file is not a folder prefix", schema.ComponentDependency{Kind: "file", Path: filepath.Join(root, "modules")}, false},
		{"glob folder", schema.ComponentDependency{Kind: "folder", Path: filepath.Join(root, "modules", "*")}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed, _, _, err := isComponentDependentFolderOrFileChangedIndexed(index, []schema.ComponentDependency{tc.dep})
			require.NoError(t, err)
			require.Equal(t, tc.want, changed)
		})
	}
}

func TestConfigurationWatchIndexIsBuiltOncePerExclusionSet(t *testing.T) {
	root := t.TempDir()
	config := &schema.AtmosConfiguration{BasePathAbsolute: root, BasePath: root}
	index := newChangedFilesIndex(config, []string{"live/a/.terragrunt-cache/x.tf", "live/a/main.hcl"}, root)
	settings := map[string]any{"configuration": map[string]any{schema.ConfigurationOwnedKey: true, "watch_excludes": []any{"**/.terragrunt-cache/**"}}}
	first, err := configurationWatchIndex(config, settings, index)
	require.NoError(t, err)
	second, err := configurationWatchIndex(config, settings, index)
	require.NoError(t, err)
	require.Same(t, first, second)
	require.Equal(t, []string{filepath.Join(root, "live", "a", "main.hcl")}, first.getAllFiles())
	require.Len(t, index.getAllFiles(), 2, "the shared change set is not modified")

	other := map[string]any{"configuration": map[string]any{schema.ConfigurationOwnedKey: true, "watch_excludes": []any{"**/*.hcl"}}}
	different, err := configurationWatchIndex(config, other, index)
	require.NoError(t, err)
	require.NotSame(t, first, different)
	require.Equal(t, []string{filepath.Join(root, "live", "a", ".terragrunt-cache", "x.tf")}, different.getAllFiles())
}

func BenchmarkFileWatchSelection300Units9000Files(b *testing.B) {
	index, deps := watchFixture(b, 300, 9000)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for unit := range deps {
			if _, _, _, err := isComponentDependentFolderOrFileChangedIndexed(index, deps[unit]); err != nil {
				b.Fatal(err)
			}
		}
	}
}

func TestSortAffectedIsDeterministic(t *testing.T) {
	// Terraform precedes helmfile inside a stack because that is the processing order.
	want := []schema.Affected{
		{Stack: "a", ComponentType: "terraform", Component: "app", Affected: "component"},
		{Stack: "a", ComponentType: "terraform", Component: "app", Affected: "stack.vars"},
		{Stack: "a", ComponentType: "terraform", Component: "vpc", Affected: "component"},
		{Stack: "a", ComponentType: "helmfile", Component: "z", Affected: "stack.vars"},
		{Stack: "b", ComponentType: "terraform", Component: "app", Affected: "component"},
		{Stack: "b", ComponentType: "terraform", Component: "zeta", Affected: "component"},
	}
	// Stack results arrive in any order and components within a type in map order.
	arrivals := [][]int{{0, 1, 2, 3, 4, 5}, {4, 5, 3, 2, 1, 0}, {5, 4, 2, 0, 3, 1}, {3, 2, 1, 0, 5, 4}}
	for _, arrival := range arrivals {
		input := make([]schema.Affected, 0, len(want))
		for _, index := range arrival {
			input = append(input, want[index])
		}
		// Every arrival order produces the same full order, types included.
		sortAffected(input)
		require.Equal(t, want, input, "arrival %v", arrival)
	}
	input := []schema.Affected{want[5], want[4], want[2], want[0], want[1], want[3]}
	sortAffected(input)
	require.Equal(t, want, input)

	// Deleted components arrive after every other type, but still sort by name within their type.
	deleted := []schema.Affected{
		{Stack: "a", ComponentType: "terraform", Component: "zeta", Affected: "component"},
		{Stack: "a", ComponentType: "helmfile", Component: "chart", Affected: "component"},
		{Stack: "a", ComponentType: "terraform", Component: "alpha", Affected: "deleted"},
	}
	sortAffected(deleted)
	require.Equal(t, []string{"alpha", "zeta", "chart"}, []string{deleted[0].Component, deleted[1].Component, deleted[2].Component})
}

// The BASE policy inventory resolves provider imports with a session of its own checkout; the
// HEAD inventory keeps the invocation's session, which is never replaced.
func TestAffectedPolicyInventoryUsesARevisionSession(t *testing.T) {
	headRoot, _ := affectedPolicyRepo(t, map[string]string{"README": "unchanged"})
	baseRoot, _ := affectedPolicyRepo(t, map[string]string{"README": "unchanged"})
	config := affectedPolicyTestConfig(headRoot)
	ctrl := gomock.NewController(t)
	current := NewMockComponentConfigurationRuntime(ctrl)
	previous := NewMockComponentConfigurationRuntime(ctrl)
	forkedAt := ""
	revisions := NewMockComponentConfigurationRevisionRuntime(ctrl)
	gomock.InOrder(
		revisions.EXPECT().ForRevision(gomock.Any()).DoAndReturn(func(root string) (schema.ComponentConfigurationRuntime, error) {
			forkedAt = root
			return previous, nil
		}),
		revisions.EXPECT().ForRevision(gomock.Any()).Return(nil, context.Canceled),
	)
	runtime := &revisionConfigurationRuntime{MockComponentConfigurationRuntime: current, MockComponentConfigurationRevisionRuntime: revisions}
	config.ComponentConfigurations = runtime

	base, err := affectedPolicyConfig(config, headRoot, baseRoot)
	require.NoError(t, err)
	require.Same(t, previous, base.ComponentConfigurations)
	require.Equal(t, base.BasePathAbsolute, forkedAt)
	require.Same(t, runtime, config.ComponentConfigurations, "the caller's session is not replaced")

	forkedAt = ""
	head, err := affectedPolicyConfig(config, headRoot, headRoot)
	require.NoError(t, err)
	require.Same(t, runtime, head.ComponentConfigurations)
	require.Empty(t, forkedAt)

	_, err = affectedPolicyConfig(config, headRoot, baseRoot)
	require.ErrorIs(t, err, context.Canceled)
}

func TestAffectedLegacyDependentsWithOutputBoundStage(t *testing.T) {
	t.Parallel()
	// The comparison inventory retains the adapter's stage binding instead of reading state.
	stage := yamlsource.Source{Tag: "!terraform.state", Argument: "env .stage", ComponentOutput: true}.Encode()
	component := func(stage string, dep map[string]any) map[string]any {
		return map[string]any{
			"vars":     map[string]any{"stage": stage, "tenant": "acme"},
			"settings": map[string]any{"depends_on": []any{dep}},
		}
	}
	components := map[string]any{
		"vpc":          component(stage+"-prod", map[string]any{"component": "implicit", "stage": "dev"}),
		"explicit":     component("prod", map[string]any{"component": "vpc", "stage": "dev"}),
		"implicit":     component("dev", map[string]any{"component": "vpc"}),
		"other-tenant": component("dev", map[string]any{"component": "vpc", "tenant": "other"}),
		"other-stack":  component("dev", map[string]any{"component": "vpc", "stack": "other"}),
	}
	stacks := map[string]any{"dev": map[string]any{"components": map[string]any{"terraform": components}}}
	idx, err := buildDependencyIndexWithError(stacks)
	require.NoError(t, err)
	a := schema.Affected{Stack: "dev", Component: "vpc", ComponentType: "terraform"}
	err = addDependentsToAffectedItem(&schema.AtmosConfiguration{}, &a, &dependentsOptions{stacks: stacks, depIdx: idx, directDependents: make(map[string][]schema.Dependent)})
	require.NoError(t, err)
	names := make([]string, 0, len(a.Dependents))
	for _, dep := range a.Dependents {
		names = append(names, dep.Component)
		if dep.Component == "implicit" {
			require.Len(t, dep.Dependents, 1)
			require.Equal(t, "vpc", dep.Dependents[0].Component)
			require.Empty(t, dep.Dependents[0].Dependents)
		}
	}
	require.ElementsMatch(t, []string{"explicit", "implicit"}, names)
}

func TestMatchContextFieldWithEmbeddedOutput(t *testing.T) {
	t.Parallel()
	output := yamlsource.Source{Tag: "!terraform.state", Argument: "env .namespace", ComponentOutput: true}.Encode()
	ordinary := yamlsource.Source{Tag: "!terraform.state", Argument: "env .namespace"}.Encode()
	nested := yamlsource.Source{Tag: "!template", Argument: output}.Encode()
	for _, value := range []string{output, "prefix-" + output, ordinary + output + "-prod", nested + "-prod"} {
		require.True(t, matchContextField("blue-prod", value, ""))
		require.True(t, matchContextField(value, "blue-prod", ""))
		require.True(t, matchContextField("", "blue-prod", value))
	}
	require.False(t, matchContextField("blue-prod", ordinary+"-prod", ""))
	require.False(t, matchContextField("blue-prod", "green-prod", ""))
}

func TestAffectedCachesDirectDependentsAcrossPaths(t *testing.T) {
	t.Parallel()
	component := func(dependencies ...string) map[string]any {
		deps := make([]any, 0, len(dependencies))
		for _, name := range dependencies {
			deps = append(deps, map[string]any{"component": name})
		}
		return map[string]any{"vars": map[string]any{}, "settings": map[string]any{"depends_on": deps}}
	}
	components := map[string]any{
		"root": component(), "left": component("root", "shared"), "right": component("root"),
		"shared": component("left", "right"), "leaf": component("shared"),
	}
	stacks := map[string]any{"dev": map[string]any{"components": map[string]any{"terraform": components}}}
	index, err := buildDependencyIndexWithError(stacks)
	require.NoError(t, err)
	opts := &dependentsOptions{stacks: stacks, depIdx: index, directDependents: make(map[string][]schema.Dependent)}
	a := schema.Affected{Stack: "dev", Component: "root", ComponentType: "terraform"}
	config := &schema.AtmosConfiguration{}
	require.NoError(t, addDependentsToAffectedItem(config, &a, opts))
	require.Len(t, opts.directDependents, len(components))
	require.Len(t, a.Dependents, 2)
	for _, branch := range a.Dependents {
		require.Len(t, branch.Dependents, 1)
		shared := branch.Dependents[0]
		require.Equal(t, "shared", shared.Component)
		require.Len(t, shared.Dependents, 2)
		for _, child := range shared.Dependents {
			if branch.Component == "right" && child.Component == "left" {
				require.Len(t, child.Dependents, 1)
				require.Equal(t, "shared", child.Dependents[0].Component)
			} else {
				require.Empty(t, child.Dependents)
			}
		}
	}
	// A second lookup must use the unexpanded edges saved for this inventory.
	delete(index, "shared")
	direct, err := describeDependentsFor(config, "shared", "dev", "terraform", opts)
	require.NoError(t, err)
	require.Len(t, direct, 2)
	for _, dep := range direct {
		require.Empty(t, dep.Dependents)
	}
}

func TestAffectedSpaceliftAdminStackScansUnrelatedAttributes(t *testing.T) {
	t.Parallel()

	output := yamlsource.Source{Tag: "!terraform.state", Argument: "producer .attrs", ComponentOutput: true}.Encode()
	for _, tc := range []struct {
		name       string
		attributes any
		wantError  bool
	}{
		{name: "output binding", attributes: output},
		{name: "concrete list", attributes: []any{"blue", "green"}},
		{name: "invalid concrete scalar", attributes: "blue", wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			config := &schema.AtmosConfiguration{}
			config.Stacks.NamePattern = "{stage}"
			vars := map[string]any{"attributes": tc.attributes}
			components := map[string]any{
				"unrelated": map[string]any{"vars": vars},
				"producer":  map[string]any{},
				"admin": map[string]any{
					"vars":     map[string]any{"stage": "dev"},
					"settings": map[string]any{"spacelift": map[string]any{"workspace_enabled": true}},
				},
			}
			stacks := map[string]any{"dev": map[string]any{"components": map[string]any{"terraform": components}}}
			settings := map[string]any{"spacelift": map[string]any{
				"admin_stack_selector": map[string]any{"component": "admin", "stage": "dev"},
			}}
			var affected []schema.Affected
			_, err := addAffectedSpaceliftAdminStack(config, &affected, &settings, &stacks, "dev", "workload", &schema.ConfigAndStacksInfo{}, false)
			require.Equal(t, tc.attributes, vars["attributes"])
			if tc.wantError {
				require.ErrorContains(t, err, "attributes")
				return
			}
			require.NoError(t, err)
			require.Len(t, affected, 1)
			require.Equal(t, "admin", affected[0].Component)
			require.Equal(t, "dev", affected[0].Stack)
		})
	}
}

func TestAffectedSpaceliftAdminStackWithOutputBoundContext(t *testing.T) {
	t.Parallel()
	output := yamlsource.Source{Tag: "!terraform.state", Argument: "producer .stage", ComponentOutput: true}.Encode()
	ordinary := yamlsource.Source{Tag: "!env", Argument: "STAGE"}.Encode()
	for _, tc := range []struct {
		name, component, tenant, stage string
		wantAdmin                      bool
	}{
		{"symbolic stage", "admin", "acme", output, true},
		{"concrete match", "admin", "acme", "dev", true},
		{"concrete mismatch", "admin", "acme", "prod", false},
		{"unrelated component", "other", "acme", output, false},
		{"known tenant mismatch", "admin", "other", output, false},
		{"non-output source", "admin", "acme", ordinary, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			config := &schema.AtmosConfiguration{Stacks: schema.Stacks{NamePattern: "{tenant}-{stage}"}}
			settings := map[string]any{"spacelift": map[string]any{
				"admin_stack_selector": map[string]any{"component": "admin", "tenant": "acme", "stage": "dev"},
			}}
			admin := map[string]any{
				"vars":     map[string]any{"tenant": tc.tenant, "stage": tc.stage},
				"settings": map[string]any{"spacelift": map[string]any{"workspace_enabled": true}},
			}
			stacks := map[string]any{"deployment": map[string]any{
				"components": map[string]any{"terraform": map[string]any{tc.component: admin}},
			}}
			var affected []schema.Affected
			_, err := addAffectedSpaceliftAdminStack(config, &affected, &settings, &stacks, "dev", "workload", &schema.ConfigAndStacksInfo{}, false)
			require.NoError(t, err)
			if !tc.wantAdmin {
				require.Empty(t, affected)
				return
			}
			require.Len(t, affected, 1)
			require.Equal(t, "admin", affected[0].Component)
			require.Equal(t, "deployment", affected[0].Stack)
		})
	}
}

func TestSpaceliftAdminCandidateOrder(t *testing.T) {
	t.Parallel()

	output := yamlsource.Source{Tag: "!terraform.state", Argument: "producer .stage", ComponentOutput: true}.Encode()
	enabled := map[string]any{"spacelift": map[string]any{"workspace_enabled": true}}
	disabled := map[string]any{"spacelift": map[string]any{"workspace_enabled": false}}
	for _, tc := range []struct {
		name      string
		stage     string
		settings  map[string]any
		wantError bool
	}{
		{"missing settings", output, nil, false},
		{"missing Spacelift", output, map[string]any{}, false},
		{"disabled possible match", output, disabled, false},
		{"disabled definite match", "dev", disabled, true},
	} {
		for _, order := range [][]string{{"candidate", "valid"}, {"valid", "candidate"}} {
			t.Run(tc.name+"/"+order[0]+" first", func(t *testing.T) {
				t.Parallel()

				config := &schema.AtmosConfiguration{Stacks: schema.Stacks{NamePattern: "{tenant}-{stage}"}}
				selector := spaceliftAdminSelector{
					config: config, info: &schema.ConfigAndStacksInfo{},
					context: schema.Context{Component: "admin", Tenant: "acme", Stage: "dev"},
					prefix:  "acme-dev",
				}
				inventory := func(yield func(string, any) bool) {
					for _, stack := range order {
						stage, workspace := "dev", enabled
						if stack == "candidate" {
							stage, workspace = tc.stage, tc.settings
						}
						admin := map[string]any{"vars": map[string]any{"tenant": "acme", "stage": stage}}
						if workspace != nil {
							admin["settings"] = workspace
						}
						components := map[string]any{"terraform": map[string]any{"admin": admin}}
						if !yield(stack, map[string]any{"components": components}) {
							return
						}
					}
				}
				var affected []schema.Affected
				err := selector.appendMatches(inventory, &affected, false)
				if tc.wantError {
					require.ErrorContains(t, err, "Spacelift workspace disabled")
					return
				}
				require.NoError(t, err)
				require.Len(t, affected, 1)
				require.Equal(t, "admin", affected[0].Component)
				require.Equal(t, "valid", affected[0].Stack)
			})
		}
	}
}

func TestAffectedSameNameKinds(t *testing.T) {
	t.Parallel()
	instance := func(tier string, kind string) map[string]any {
		v := map[string]any{"vars": map[string]any{}, "metadata": map[string]any{"labels": map[string]any{"tier": tier}}}
		if kind != "" {
			v["dependencies"] = map[string]any{"components": []any{map[string]any{"name": "web", "kind": kind}}}
		}
		return v
	}
	stacks := map[string]any{"prod": map[string]any{"components": map[string]any{
		"terraform": map[string]any{"web": instance("infra", ""), "child": instance("app", "helmfile")},
		"helmfile":  map[string]any{"web": instance("app", "terraform"), "child": instance("app", "helmfile")},
	}}}
	opts := &dependentsOptions{stacks: stacks, depIdx: buildDependencyIndex(stacks), directDependents: make(map[string][]schema.Dependent), RecordMetadata: true}
	a := schema.Affected{Component: "web", ComponentType: "terraform", Stack: "prod"}
	require.NoError(t, addDependentsToAffectedItem(&schema.AtmosConfiguration{}, &a, opts))
	require.Len(t, a.Dependents, 1)
	require.Empty(t, pruneDependentsBySelectors(a.Dependents, AffectedFilter{Labels: map[string]string{"tier": "infra"}}))
	apps := pruneDependentsBySelectors(a.Dependents, AffectedFilter{Labels: map[string]string{"tier": "app"}})
	require.Len(t, apps, 1)
	require.Equal(t, "helmfile", apps[0].ComponentType)
	children := apps[0].Dependents
	require.Len(t, children, 2)
	require.Equal(t, "child", children[0].Component)
	require.Equal(t, "child", children[1].Component)
	require.Equal(t, []string{"helmfile", "terraform"}, []string{children[0].ComponentType, children[1].ComponentType})
}

func TestTypedDependencyInclusion(t *testing.T) {
	t.Parallel()
	tf := schema.Dependent{Component: "child", Stack: "prod", ComponentType: "terraform", StackSlug: "prod-child"}
	helm := tf
	helm.ComponentType = "helmfile"
	peers := []schema.Dependent{tf, helm}
	processPeerDependencies(&peers)
	require.False(t, peers[0].IncludedInDependents)
	require.False(t, peers[1].IncludedInDependents)
	affected := []schema.Affected{
		{Component: "web", Stack: "prod", ComponentType: "terraform", StackSlug: "prod-web", Dependents: []schema.Dependent{helm}},
		{Component: "child", Stack: "prod", ComponentType: "terraform", StackSlug: "prod-child"},
		{Component: "child", Stack: "prod", ComponentType: "helmfile", StackSlug: "prod-child"},
	}
	processIncludedInDependencies(&affected)
	require.False(t, affected[1].IncludedInDependents)
	require.True(t, affected[2].IncludedInDependents)
}
