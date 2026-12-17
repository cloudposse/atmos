package helm

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth"
	"github.com/cloudposse/atmos/pkg/component"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/dependencies"
	"github.com/cloudposse/atmos/pkg/hooks"
	"github.com/cloudposse/atmos/pkg/provisioner/target"
	"github.com/cloudposse/atmos/pkg/schema"
	release "helm.sh/helm/v4/pkg/release/v1"
)

type fakeHelmAuthManager struct {
	auth.AuthManager
	env []string
	err error
}

func (f fakeHelmAuthManager) PrepareShellEnvironment(_ context.Context, _ string, _ []string) ([]string, error) {
	return f.env, f.err
}

func TestExecuteSingle_HappyPath(t *testing.T) {
	originalInit := initCliConfig
	originalProcess := processStacks
	originalProvision := provisionAndResolveComponentPath
	originalDeps := dependenciesForComponent
	originalHooks := getHooks
	originalCI := runCIHooks
	originalDelete := deleteHelmRelease
	originalWriteStatus := writeStatusLine
	// The delete operation now emits a status line; stub the writer so the test does not depend on
	// the data package writer being initialized.
	writeStatusLine = func(string) {}
	t.Cleanup(func() {
		initCliConfig = originalInit
		processStacks = originalProcess
		provisionAndResolveComponentPath = originalProvision
		dependenciesForComponent = originalDeps
		getHooks = originalHooks
		runCIHooks = originalCI
		deleteHelmRelease = originalDelete
		writeStatusLine = originalWriteStatus
	})

	initCliConfig = func(info schema.ConfigAndStacksInfo, _ bool) (schema.AtmosConfiguration, error) {
		return schema.AtmosConfiguration{}, nil
	}
	processStacks = func(_ *schema.AtmosConfiguration, info schema.ConfigAndStacksInfo, _, _, _ bool, _ []string, _ auth.AuthManager) (schema.ConfigAndStacksInfo, error) {
		info.ComponentIsEnabled = true
		info.ComponentFromArg = "apps/app"
		info.FinalComponent = "app"
		info.ComponentSection = map[string]any{"chart": "bitnami/nginx", "name": "app", "namespace": "demo"}
		return info, nil
	}
	provisionAndResolveComponentPath = func(_ context.Context, _ *schema.AtmosConfiguration, _ *schema.ConfigAndStacksInfo, _ string, fallback string) (string, bool, error) {
		return fallback, true, nil
	}
	dependenciesForComponent = func(*schema.AtmosConfiguration, string, map[string]any, map[string]any) (*dependencies.ToolchainEnvironment, error) {
		return &dependencies.ToolchainEnvironment{}, nil
	}
	getHooks = func(*schema.AtmosConfiguration, *schema.ConfigAndStacksInfo) (*hooks.Hooks, error) {
		return &hooks.Hooks{}, nil
	}
	runCIHooks = func(*hooks.RunCIHooksOptions) error { return nil }
	var deleted string
	deleteHelmRelease = func(_ context.Context, spec *chartSpec, _ bool) error {
		deleted = spec.ReleaseName
		return nil
	}

	err := Execute(&component.ExecutionContext{
		SubCommand: "delete",
		Flags:      map[string]any{},
		ConfigAndStacksInfo: schema.ConfigAndStacksInfo{
			ComponentFromArg: "apps/app",
			Stack:            "dev",
		},
	}, OperationDelete)
	require.NoError(t, err)
	assert.Equal(t, "app", deleted)
}

// TestExecuteSingle_AutoGenerateFilesErrorPropagates covers the newly added
// `if operation != OperationValues` guard in executeSingle: for any operation other
// than "values", a failure generating component files must still abort the run.
func TestExecuteSingle_AutoGenerateFilesErrorPropagates(t *testing.T) {
	originalInit := initCliConfig
	originalProcess := processStacks
	originalProvision := provisionAndResolveComponentPath
	t.Cleanup(func() {
		initCliConfig = originalInit
		processStacks = originalProcess
		provisionAndResolveComponentPath = originalProvision
	})

	// A regular file occupies the path Helm would need to create the component
	// directory under, so os.MkdirAll inside maybeAutoGenerateFiles fails.
	blocker := filepath.Join(t.TempDir(), "blocker")
	require.NoError(t, os.WriteFile(blocker, []byte("not a directory"), 0o600))
	badPath := filepath.Join(blocker, "component")

	initCliConfig = func(schema.ConfigAndStacksInfo, bool) (schema.AtmosConfiguration, error) {
		atmosConfig := schema.AtmosConfiguration{}
		atmosConfig.Components.Helm.AutoGenerateFiles = true
		return atmosConfig, nil
	}
	processStacks = func(_ *schema.AtmosConfiguration, info schema.ConfigAndStacksInfo, _, _, _ bool, _ []string, _ auth.AuthManager) (schema.ConfigAndStacksInfo, error) {
		info.ComponentIsEnabled = true
		info.ComponentFromArg = "apps/app"
		info.FinalComponent = "app"
		info.ComponentSection = map[string]any{
			"chart":    "bitnami/nginx",
			"name":     "app",
			"generate": map[string]any{"file.txt": "hello"},
		}
		return info, nil
	}
	provisionAndResolveComponentPath = func(context.Context, *schema.AtmosConfiguration, *schema.ConfigAndStacksInfo, string, string) (string, bool, error) {
		return badPath, true, nil
	}

	err := Execute(&component.ExecutionContext{
		SubCommand: "template",
		Flags:      map[string]any{},
		ConfigAndStacksInfo: schema.ConfigAndStacksInfo{
			ComponentFromArg: "apps/app",
			Stack:            "dev",
		},
	}, OperationTemplate)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to create Helm component directory")
}

// TestExecuteSingle_SkipsAutoGenerateForValuesOperation covers the other side of the
// same guard: the "values" operation must never trigger auto-generation, even when
// AutoGenerateFiles is enabled and a generate section is present. The component path
// deliberately points at an unwritable location; if maybeAutoGenerateFiles were still
// invoked for "values", this would fail the same way as
// TestExecuteSingle_AutoGenerateFilesErrorPropagates above.
func TestExecuteSingle_SkipsAutoGenerateForValuesOperation(t *testing.T) {
	originalInit := initCliConfig
	originalProcess := processStacks
	originalProvision := provisionAndResolveComponentPath
	originalDeps := dependenciesForComponent
	originalHooks := getHooks
	originalCI := runCIHooks
	t.Cleanup(func() {
		initCliConfig = originalInit
		processStacks = originalProcess
		provisionAndResolveComponentPath = originalProvision
		dependenciesForComponent = originalDeps
		getHooks = originalHooks
		runCIHooks = originalCI
	})

	blocker := filepath.Join(t.TempDir(), "blocker")
	require.NoError(t, os.WriteFile(blocker, []byte("not a directory"), 0o600))
	badPath := filepath.Join(blocker, "component")

	initCliConfig = func(schema.ConfigAndStacksInfo, bool) (schema.AtmosConfiguration, error) {
		atmosConfig := schema.AtmosConfiguration{}
		atmosConfig.Components.Helm.AutoGenerateFiles = true
		return atmosConfig, nil
	}
	processStacks = func(_ *schema.AtmosConfiguration, info schema.ConfigAndStacksInfo, _, _, _ bool, _ []string, _ auth.AuthManager) (schema.ConfigAndStacksInfo, error) {
		info.ComponentIsEnabled = true
		info.ComponentFromArg = "apps/app"
		info.FinalComponent = "app"
		info.ComponentSection = map[string]any{
			"chart":    "bitnami/nginx",
			"name":     "app",
			"generate": map[string]any{"file.txt": "hello"},
		}
		return info, nil
	}
	provisionAndResolveComponentPath = func(context.Context, *schema.AtmosConfiguration, *schema.ConfigAndStacksInfo, string, string) (string, bool, error) {
		return badPath, true, nil
	}
	dependenciesForComponent = func(*schema.AtmosConfiguration, string, map[string]any, map[string]any) (*dependencies.ToolchainEnvironment, error) {
		return &dependencies.ToolchainEnvironment{}, nil
	}
	getHooks = func(*schema.AtmosConfiguration, *schema.ConfigAndStacksInfo) (*hooks.Hooks, error) {
		return &hooks.Hooks{}, nil
	}
	runCIHooks = func(*hooks.RunCIHooksOptions) error { return nil }

	err := Execute(&component.ExecutionContext{
		SubCommand: "values",
		Flags:      map[string]any{},
		ConfigAndStacksInfo: schema.ConfigAndStacksInfo{
			ComponentFromArg: "apps/app",
			Stack:            "dev",
		},
	}, OperationValues)
	require.NoError(t, err, "the values operation must skip auto-generation and never touch the unwritable component path")
}

func TestRunHelmCIHook(t *testing.T) {
	original := runCIHooks
	t.Cleanup(func() { runCIHooks = original })

	calls := 0
	var captured *hooks.RunCIHooksOptions
	runCIHooks = func(opts *hooks.RunCIHooksOptions) error {
		calls++
		captured = opts
		return nil
	}

	// An empty event short-circuits without invoking the CI hook.
	runHelmCIHook(helmCIHookParams{ctx: &component.ExecutionContext{Flags: map[string]any{}}, event: ""})
	assert.Zero(t, calls)

	// A real event invokes the hook; a nil summary defaults to an empty map.
	runHelmCIHook(helmCIHookParams{
		ctx:         &component.ExecutionContext{Flags: map[string]any{"ci": true}},
		atmosConfig: &schema.AtmosConfiguration{},
		info:        &schema.ConfigAndStacksInfo{ComponentFromArg: "app"},
		event:       hooks.AfterHelmApply,
	})
	require.Equal(t, 1, calls)
	require.NotNil(t, captured)
	assert.Equal(t, hooks.AfterHelmApply, captured.Event)
	assert.True(t, captured.ForceCIMode)
	assert.NotNil(t, captured.Aggregate)

	// An error from the CI hook is swallowed (logged), never propagated.
	runCIHooks = func(*hooks.RunCIHooksOptions) error { return errors.New("hook failed") }
	runHelmCIHook(helmCIHookParams{
		ctx:   &component.ExecutionContext{Flags: map[string]any{}},
		info:  &schema.ConfigAndStacksInfo{},
		event: hooks.AfterHelmApply,
	})
}

func TestRunWithHooks_DeleteSuccess(t *testing.T) {
	originalHooks := getHooks
	originalDelete := deleteHelmRelease
	originalCI := runCIHooks
	originalSetup := setupRepositories
	t.Cleanup(func() {
		getHooks = originalHooks
		deleteHelmRelease = originalDelete
		runCIHooks = originalCI
		setupRepositories = originalSetup
	})

	getHooks = func(*schema.AtmosConfiguration, *schema.ConfigAndStacksInfo) (*hooks.Hooks, error) {
		return &hooks.Hooks{}, nil
	}
	runCIHooks = func(*hooks.RunCIHooksOptions) error { return nil }
	var deleted string
	deleteHelmRelease = func(_ context.Context, spec *chartSpec, _ bool) error {
		deleted = spec.ReleaseName
		return nil
	}
	setupRepositories = func([]chartRepository) error {
		t.Fatal("delete must not set up repositories")
		return nil
	}

	info := &schema.ConfigAndStacksInfo{
		ComponentFromArg: "apps/app",
		SubCommand:       "delete",
		ComponentSection: map[string]any{"chart": "bitnami/nginx", "name": "app"},
	}
	err := runWithHooks(&component.ExecutionContext{Flags: map[string]any{}}, &schema.AtmosConfiguration{}, info, OperationDelete, "")
	require.NoError(t, err)
	assert.Equal(t, "app", deleted)
}

func TestRunWithHooks_ValuesDoesNotSetUpRepositories(t *testing.T) {
	originalHooks := getHooks
	originalCI := runCIHooks
	originalSetup := setupRepositories
	t.Cleanup(func() {
		getHooks = originalHooks
		runCIHooks = originalCI
		setupRepositories = originalSetup
	})

	getHooks = func(*schema.AtmosConfiguration, *schema.ConfigAndStacksInfo) (*hooks.Hooks, error) {
		return &hooks.Hooks{}, nil
	}
	runCIHooks = func(*hooks.RunCIHooksOptions) error { return nil }
	setupRepositories = func([]chartRepository) error {
		t.Fatal("values must not set up chart repositories")
		return nil
	}

	info := &schema.ConfigAndStacksInfo{
		ComponentFromArg: "apps/app",
		SubCommand:       "values",
		ComponentSection: map[string]any{
			"chart":  "bitnami/nginx",
			"name":   "app",
			"values": map[string]any{"image": map[string]any{"tag": "component"}},
		},
	}
	err := runWithHooks(
		&component.ExecutionContext{Flags: map[string]any{flagSet: []string{"image.tag=preview"}}},
		&schema.AtmosConfiguration{},
		info,
		OperationValues,
		"",
	)
	require.NoError(t, err)
}

// TestRunWithHooks_ValueOverrideErrorPropagates covers the newly wired
// applyValueOverrides call in runWithHooks: a malformed --set assignment must abort
// the operation before any before-hook, repository setup, or chart-rendering work
// happens. The getHooks mock is the witness for hook execution: before-hooks can
// have side effects (git operations, external commands), so it must never even be
// reached once value-override validation fails, not just RunAll skipped afterward.
func TestRunWithHooks_ValueOverrideErrorPropagates(t *testing.T) {
	originalHooks := getHooks
	originalSetup := setupRepositories
	t.Cleanup(func() {
		getHooks = originalHooks
		setupRepositories = originalSetup
	})

	getHooks = func(*schema.AtmosConfiguration, *schema.ConfigAndStacksInfo) (*hooks.Hooks, error) {
		t.Fatal("a value-override error must short-circuit before hooks are resolved or run")
		return nil, nil
	}
	setupRepositories = func([]chartRepository) error {
		t.Fatal("a value-override error must short-circuit before repositories are set up")
		return nil
	}

	info := &schema.ConfigAndStacksInfo{
		ComponentFromArg: "apps/app",
		SubCommand:       "template",
		ComponentSection: map[string]any{
			"chart": "bitnami/nginx",
			"name":  "app",
		},
	}
	err := runWithHooks(
		&component.ExecutionContext{Flags: map[string]any{flagSet: []string{"not-an-assignment"}}},
		&schema.AtmosConfiguration{},
		info,
		OperationTemplate,
		"",
	)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "--set")
}

func TestRunWithHooks_ApplySetsUpRepositories(t *testing.T) {
	originalHooks := getHooks
	originalApply := applyHelmRelease
	originalCI := runCIHooks
	originalSetup := setupRepositories
	t.Cleanup(func() {
		getHooks = originalHooks
		applyHelmRelease = originalApply
		runCIHooks = originalCI
		setupRepositories = originalSetup
	})

	getHooks = func(*schema.AtmosConfiguration, *schema.ConfigAndStacksInfo) (*hooks.Hooks, error) {
		return &hooks.Hooks{}, nil
	}
	runCIHooks = func(*hooks.RunCIHooksOptions) error { return nil }
	var appliedSpec *chartSpec
	applyHelmRelease = func(_ context.Context, spec *chartSpec, _ bool) (releaseActionResult, error) {
		appliedSpec = spec
		return releaseActionResult{Manifest: helmExecutorManifest, Operation: "install"}, nil
	}
	var setup []chartRepository
	setupRepositories = func(repositories []chartRepository) error {
		setup = repositories
		return nil
	}

	info := &schema.ConfigAndStacksInfo{
		ComponentFromArg: "apps/app",
		SubCommand:       "apply",
		ComponentSection: map[string]any{
			"chart":     "bitnami/nginx",
			"name":      "app",
			"namespace": "component-ns",
			"values":    map[string]any{"image": map[string]any{"tag": "component"}},
			"repositories": []any{
				map[string]any{"name": "bitnami", "url": "https://charts.bitnami.com/bitnami"},
			},
		},
	}
	err := runWithHooks(&component.ExecutionContext{Flags: map[string]any{
		"namespace":                         "incident-ns",
		cfg.HelmDependencyUpdateSectionName: true,
		flagSet:                             []string{"image.tag=incident"},
	}}, &schema.AtmosConfiguration{}, info, OperationApply, "")
	require.NoError(t, err)
	require.NotNil(t, appliedSpec)
	assert.Equal(t, "incident-ns", appliedSpec.Namespace)
	assert.True(t, appliedSpec.DependencyUpdate)
	assert.Equal(t, "incident", appliedSpec.Values["image"].(map[string]any)["tag"])
	require.Len(t, setup, 1)
	assert.Equal(t, "bitnami", setup[0].Name)
}

func TestRunWithHooks_CanceledContextSkipsHooksAndRepositories(t *testing.T) {
	originalHooks := getHooks
	originalSetup := setupRepositories
	t.Cleanup(func() {
		getHooks = originalHooks
		setupRepositories = originalSetup
	})

	getHooks = func(*schema.AtmosConfiguration, *schema.ConfigAndStacksInfo) (*hooks.Hooks, error) {
		t.Fatal("canceled operation must not discover or run hooks")
		return nil, nil
	}
	setupRepositories = func([]chartRepository) error {
		t.Fatal("canceled operation must not set up repositories")
		return nil
	}

	goContext, cancel := context.WithCancel(context.Background())
	cancel()
	err := runWithHooks(
		&component.ExecutionContext{Context: goContext, Flags: map[string]any{}},
		&schema.AtmosConfiguration{},
		&schema.ConfigAndStacksInfo{},
		OperationApply,
		"",
	)
	require.ErrorIs(t, err, context.Canceled)
}

func TestRunWithHooks_CanceledDuringPreparationSkipsRepositories(t *testing.T) {
	originalHooks := getHooks
	originalSetup := setupRepositories
	t.Cleanup(func() {
		getHooks = originalHooks
		setupRepositories = originalSetup
	})

	goContext, cancel := context.WithCancel(context.Background())
	getHooks = func(*schema.AtmosConfiguration, *schema.ConfigAndStacksInfo) (*hooks.Hooks, error) {
		cancel()
		return &hooks.Hooks{}, nil
	}
	setupRepositories = func([]chartRepository) error {
		t.Fatal("canceled operation must not set up repositories")
		return nil
	}

	info := &schema.ConfigAndStacksInfo{
		ComponentFromArg: "apps/app",
		SubCommand:       "apply",
		ComponentSection: map[string]any{"chart": "bitnami/nginx", "name": "app"},
	}
	err := runWithHooks(
		&component.ExecutionContext{Context: goContext, Flags: map[string]any{}},
		&schema.AtmosConfiguration{},
		info,
		OperationApply,
		"",
	)
	require.ErrorIs(t, err, context.Canceled)
}

func TestRunWithHooks_GetHooksError(t *testing.T) {
	originalHooks := getHooks
	t.Cleanup(func() { getHooks = originalHooks })

	sentinel := errors.New("hook discovery failed")
	getHooks = func(*schema.AtmosConfiguration, *schema.ConfigAndStacksInfo) (*hooks.Hooks, error) {
		return nil, sentinel
	}

	err := runWithHooks(&component.ExecutionContext{Flags: map[string]any{}}, &schema.AtmosConfiguration{}, &schema.ConfigAndStacksInfo{}, OperationDelete, "")
	require.ErrorIs(t, err, sentinel)
}

func TestResolveDiffBaseline_AgainstTarget(t *testing.T) {
	ft := &fakeTarget{fetchArtifact: target.ProvisionArtifact{
		Files: map[string][]byte{"cm.yaml": []byte(baseConfigMap)},
	}}
	registerFakeTarget(t, "diff-against-target", ft)

	info := &schema.ConfigAndStacksInfo{ComponentSection: map[string]any{
		"provision": map[string]any{
			"default": "repo",
			"targets": map[string]any{"repo": map[string]any{"kind": "diff-against-target"}},
		},
	}}
	got, err := resolveDiffBaseline(
		context.Background(),
		&schema.AtmosConfiguration{},
		info,
		map[string]any{flagAgainst: "target"},
		&chartSpec{ReleaseName: "app", Namespace: "demo"},
	)
	require.NoError(t, err)
	assert.Contains(t, got, "app-config")
	require.NotNil(t, ft.fetched)
	assert.Equal(t, "repo", ft.fetched.TargetName)
}

func TestResolveDiffBaseline_DeployedRelease(t *testing.T) {
	actx := memoryActionContext(t)
	require.NoError(t, actx.cfg.Releases.Create(release.Mock(&release.MockReleaseOptions{
		Name:      "app",
		Namespace: "demo",
	})))
	stubActionContext(t, actx)

	got, err := resolveDiffBaseline(
		context.Background(),
		&schema.AtmosConfiguration{},
		&schema.ConfigAndStacksInfo{},
		map[string]any{},
		&chartSpec{ReleaseName: "app", Namespace: "demo"},
	)
	require.NoError(t, err)
	assert.Contains(t, got, "kind: Secret")
}

func TestFetchTargetBaseline_RejectsKubernetesTarget(t *testing.T) {
	// No provision section + no name resolves to the implicit cluster target.
	_, err := fetchTargetBaseline(context.Background(), &schema.AtmosConfiguration{}, &schema.ConfigAndStacksInfo{ComponentSection: map[string]any{}}, "target")
	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrHelmDiffFailed)
}

func TestFetchTargetBaseline_SelectTargetError(t *testing.T) {
	info := &schema.ConfigAndStacksInfo{ComponentSection: map[string]any{
		"provision": map[string]any{
			"targets": map[string]any{"repo": map[string]any{"kind": "git"}},
		},
	}}
	// "target:nope" requests a named target that is not configured.
	_, err := fetchTargetBaseline(context.Background(), &schema.AtmosConfiguration{}, info, "target:nope")
	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrProvisionTargetNotFound)
}

func TestFetchTargetBaseline_FetchError(t *testing.T) {
	ft := &fakeTarget{fetchErr: errors.New("fetch boom")}
	registerFakeTarget(t, "diff-fetch-err", ft)
	info := &schema.ConfigAndStacksInfo{ComponentSection: map[string]any{
		"provision": map[string]any{
			"default": "repo",
			"targets": map[string]any{"repo": map[string]any{"kind": "diff-fetch-err"}},
		},
	}}
	_, err := fetchTargetBaseline(context.Background(), &schema.AtmosConfiguration{}, info, "target")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "fetch boom")
}

func TestResolveComponentPath(t *testing.T) {
	originalProvision := provisionAndResolveComponentPath
	t.Cleanup(func() { provisionAndResolveComponentPath = originalProvision })

	provisionAndResolveComponentPath = func(_ context.Context, _ *schema.AtmosConfiguration, _ *schema.ConfigAndStacksInfo, _ string, fallback string) (string, bool, error) {
		return fallback, true, nil
	}
	atmosConfig := &schema.AtmosConfiguration{}
	atmosConfig.Components.Helm.BasePath = "components/helm"
	path, err := resolveComponentPath(context.Background(), atmosConfig, &schema.ConfigAndStacksInfo{FinalComponent: "app"})
	require.NoError(t, err)
	assert.Contains(t, filepath.ToSlash(path), "components/helm")

	sentinel := errors.New("provision failed")
	provisionAndResolveComponentPath = func(context.Context, *schema.AtmosConfiguration, *schema.ConfigAndStacksInfo, string, string) (string, bool, error) {
		return "", false, sentinel
	}
	_, err = resolveComponentPath(context.Background(), atmosConfig, &schema.ConfigAndStacksInfo{FinalComponent: "app"})
	require.ErrorIs(t, err, sentinel)
}

func TestMaybeAutoGenerateFiles(t *testing.T) {
	// Auto-generation disabled is a no-op.
	require.NoError(t, maybeAutoGenerateFiles(&schema.AtmosConfiguration{}, &schema.ConfigAndStacksInfo{}, t.TempDir()))

	// Enabled but no generate section is a no-op.
	enabled := &schema.AtmosConfiguration{}
	enabled.Components.Helm.AutoGenerateFiles = true
	require.NoError(t, maybeAutoGenerateFiles(enabled, &schema.ConfigAndStacksInfo{ComponentSection: map[string]any{}}, t.TempDir()))

	// Enabled with a generate section creates the directory and writes the file.
	componentPath := filepath.Join(t.TempDir(), "comp")
	info := &schema.ConfigAndStacksInfo{ComponentSection: map[string]any{
		"generate": map[string]any{"config.txt": "hello"},
	}}
	require.NoError(t, maybeAutoGenerateFiles(enabled, info, componentPath))
	assert.FileExists(t, filepath.Join(componentPath, "config.txt"))
}

func TestRenderObjects_Errors(t *testing.T) {
	originalRender := renderChartManifest
	t.Cleanup(func() { renderChartManifest = originalRender })

	// A render failure propagates.
	renderChartManifest = func(context.Context, *chartSpec) (string, error) {
		return "", errors.New("render boom")
	}
	_, err := renderObjects(context.Background(), &chartSpec{Chart: "demo"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "render boom")

	// An empty render yields ErrHelmRenderFailed.
	renderChartManifest = func(context.Context, *chartSpec) (string, error) {
		return "", nil
	}
	_, err = renderObjects(context.Background(), &chartSpec{Chart: "demo"})
	require.ErrorIs(t, err, errUtils.ErrHelmRenderFailed)
}

func TestProcessStacksWithAuth(t *testing.T) {
	originalProcess := processStacks
	originalAuth := setupComponentAuthForCLI
	t.Cleanup(func() {
		processStacks = originalProcess
		setupComponentAuthForCLI = originalAuth
	})

	// Without an identity, an offline template render creates no auth manager and processStacks runs.
	processStacks = func(_ *schema.AtmosConfiguration, info schema.ConfigAndStacksInfo, _, _, _ bool, _ []string, authManager auth.AuthManager) (schema.ConfigAndStacksInfo, error) {
		assert.Nil(t, authManager)
		info.ComponentIsEnabled = true
		return info, nil
	}
	info := &schema.ConfigAndStacksInfo{ComponentFromArg: "app"}
	require.NoError(t, processStacksWithAuth(&schema.AtmosConfiguration{}, info, OperationTemplate, nil))
	assert.True(t, info.ComponentIsEnabled)

	// Issue #3: a cluster operation resolves component auth even without an explicit identity, so the
	// stack's default-identity binding is honored (like `atmos terraform`).
	authSetupCalled := false
	setupComponentAuthForCLI = func(*schema.AtmosConfiguration, *schema.ConfigAndStacksInfo) (auth.AuthManager, error) {
		authSetupCalled = true
		return nil, nil
	}
	require.NoError(t, processStacksWithAuth(&schema.AtmosConfiguration{}, &schema.ConfigAndStacksInfo{ComponentFromArg: "app"}, OperationApply, nil))
	assert.True(t, authSetupCalled, "cluster ops must resolve component auth even without --identity")

	// With an identity, a setup failure propagates before processStacks runs.
	sentinel := errors.New("auth failed")
	setupComponentAuthForCLI = func(*schema.AtmosConfiguration, *schema.ConfigAndStacksInfo) (auth.AuthManager, error) {
		return nil, sentinel
	}
	err := processStacksWithAuth(&schema.AtmosConfiguration{}, &schema.ConfigAndStacksInfo{Identity: "example-admin"}, OperationTemplate, nil)
	require.ErrorIs(t, err, sentinel)

	// The opt-in guard resolves a component default even when no CLI identity was supplied.
	setupComponentAuthForCLI = func(_ *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo) (auth.AuthManager, error) {
		info.Identity = "example-deployer"
		manager := fakeHelmAuthManager{}
		info.AuthManager = manager
		return manager, nil
	}
	processStacks = func(_ *schema.AtmosConfiguration, info schema.ConfigAndStacksInfo, _, _, _ bool, _ []string, authManager auth.AuthManager) (schema.ConfigAndStacksInfo, error) {
		info.ComponentAuthSection = schema.AtmosSectionMapType{"require_identity": true}
		info.ComponentIsEnabled = true
		if authManager != nil {
			assert.Equal(t, "example-deployer", info.Identity, "component identity must resolve before the full processing pass")
		}
		return info, nil
	}
	for _, operation := range []Operation{OperationDiff, OperationApply, OperationDelete} {
		info = &schema.ConfigAndStacksInfo{ComponentFromArg: "example-component"}
		require.NoError(t, processStacksWithAuth(&schema.AtmosConfiguration{}, info, operation, nil))
		assert.Equal(t, "example-deployer", info.Identity)
		assert.NotNil(t, info.AuthManager)
	}

	// Without a resolvable component default, the opt-in guard fails closed.
	setupComponentAuthForCLI = func(*schema.AtmosConfiguration, *schema.ConfigAndStacksInfo) (auth.AuthManager, error) {
		return nil, nil
	}
	for _, operation := range []Operation{OperationDiff, OperationApply, OperationDelete} {
		err = processStacksWithAuth(&schema.AtmosConfiguration{}, &schema.ConfigAndStacksInfo{}, operation, nil)
		require.ErrorIs(t, err, errUtils.ErrKubernetesIdentityRequired)
	}

	// Disabled components skip identity setup even when they declare the guard.
	setupComponentAuthForCLI = func(*schema.AtmosConfiguration, *schema.ConfigAndStacksInfo) (auth.AuthManager, error) {
		t.Fatal("disabled components must not resolve identity")
		return nil, nil
	}
	processStacks = func(_ *schema.AtmosConfiguration, info schema.ConfigAndStacksInfo, _, _, _ bool, _ []string, _ auth.AuthManager) (schema.ConfigAndStacksInfo, error) {
		info.ComponentAuthSection = schema.AtmosSectionMapType{"require_identity": true}
		info.ComponentIsEnabled = false
		return info, nil
	}
	info = &schema.ConfigAndStacksInfo{ComponentFromArg: "disabled-component"}
	require.NoError(t, processStacksWithAuth(&schema.AtmosConfiguration{}, info, OperationApply, nil))
	assert.False(t, info.ComponentIsEnabled)

	// Invalid guard types fail closed for enabled cluster operations.
	processStacks = func(_ *schema.AtmosConfiguration, info schema.ConfigAndStacksInfo, _, _, _ bool, _ []string, _ auth.AuthManager) (schema.ConfigAndStacksInfo, error) {
		info.ComponentAuthSection = schema.AtmosSectionMapType{"require_identity": "true"}
		info.ComponentIsEnabled = true
		return info, nil
	}
	err = processStacksWithAuth(&schema.AtmosConfiguration{}, &schema.ConfigAndStacksInfo{}, OperationApply, nil)
	require.ErrorIs(t, err, errUtils.ErrInvalidComponentAuth)
}

// TestRequireIdentityForOperation verifies the GKE guard applies to every path
// that contacts a cluster while offline rendering and diff baselines remain offline.
func TestRequireIdentityForOperation(t *testing.T) {
	guarded := &schema.ConfigAndStacksInfo{
		ComponentIsEnabled:   true,
		ComponentAuthSection: schema.AtmosSectionMapType{"require_identity": true},
	}
	unguarded := &schema.ConfigAndStacksInfo{
		ComponentIsEnabled:   true,
		ComponentAuthSection: schema.AtmosSectionMapType{"require_identity": false},
	}
	invalid := &schema.ConfigAndStacksInfo{
		ComponentIsEnabled:   true,
		ComponentAuthSection: schema.AtmosSectionMapType{"require_identity": "true"},
	}

	tests := []struct {
		name      string
		info      *schema.ConfigAndStacksInfo
		operation Operation
		flags     map[string]any
		want      bool
		wantErr   error
	}{
		{name: "template stays offline", info: guarded, operation: OperationTemplate, want: false},
		{name: "live diff requires identity", info: guarded, operation: OperationDiff, want: true},
		{name: "explicit release diff requires identity", info: guarded, operation: OperationDiff, flags: map[string]any{flagAgainst: againstRelease}, want: true},
		{name: "manifest diff stays offline", info: guarded, operation: OperationDiff, flags: map[string]any{flagFromManifest: "baseline.yaml"}, want: false},
		{name: "target diff stays offline", info: guarded, operation: OperationDiff, flags: map[string]any{flagAgainst: "target"}, want: false},
		{name: "apply requires identity", info: guarded, operation: OperationApply, want: true},
		{name: "delete requires identity", info: guarded, operation: OperationDelete, want: true},
		{name: "disabled guard preserves ambient apply", info: unguarded, operation: OperationApply, want: false},
		{name: "missing guard preserves ambient apply", info: &schema.ConfigAndStacksInfo{ComponentIsEnabled: true}, operation: OperationApply, want: false},
		{name: "disabled component skips guard", info: &schema.ConfigAndStacksInfo{ComponentAuthSection: schema.AtmosSectionMapType{"require_identity": true}}, operation: OperationApply, want: false},
		{name: "non-boolean guard fails closed", info: invalid, operation: OperationApply, wantErr: errUtils.ErrInvalidComponentAuth},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := requireIdentityForOperation(tt.info, tt.operation, tt.flags)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestApplyAuthEnvironment(t *testing.T) {
	const key = "ATMOS_HELM_TEST_KUBECONFIG"
	previous, hadPrevious := os.LookupEnv(key)
	t.Cleanup(func() {
		if hadPrevious {
			_ = os.Setenv(key, previous)
		} else {
			_ = os.Unsetenv(key)
		}
	})
	_ = os.Unsetenv(key)

	restore, err := applyAuthEnvironment(&schema.ConfigAndStacksInfo{
		Identity: "local-k3s",
		AuthManager: fakeHelmAuthManager{
			env: append(os.Environ(), key+"=/tmp/kubeconfig"),
		},
	})
	require.NoError(t, err)
	assert.Equal(t, "/tmp/kubeconfig", os.Getenv(key))

	restore()
	_, exists := os.LookupEnv(key)
	assert.False(t, exists)
}

func TestExplicitRepositorySkipsUnrelatedRepositories(t *testing.T) {
	originalHooks, originalApply, originalCI, originalSetup := getHooks, applyHelmRelease, runCIHooks, setupRepositories
	t.Cleanup(func() {
		getHooks = originalHooks
		applyHelmRelease = originalApply
		runCIHooks = originalCI
		setupRepositories = originalSetup
	})
	getHooks = func(*schema.AtmosConfiguration, *schema.ConfigAndStacksInfo) (*hooks.Hooks, error) {
		return &hooks.Hooks{}, nil
	}
	runCIHooks = func(*hooks.RunCIHooksOptions) error { return nil }
	setupRepositories = func([]chartRepository) error {
		t.Fatal("explicit repository must not fetch unrelated repositories")
		return nil
	}
	applyHelmRelease = func(_ context.Context, spec *chartSpec, _ bool) (releaseActionResult, error) {
		require.Equal(t, "https://example.invalid/charts", spec.RepoURL)
		return releaseActionResult{Manifest: helmExecutorManifest, Operation: "install"}, nil
	}
	info := &schema.ConfigAndStacksInfo{ComponentFromArg: "app", SubCommand: "apply", ComponentSection: map[string]any{
		"chart": "app", "repository": "https://example.invalid/charts",
		"repositories": []any{map[string]any{"name": "unrelated", "url": "https://unreachable.invalid"}},
	}}
	require.NoError(t, runWithHooks(&component.ExecutionContext{}, &schema.AtmosConfiguration{}, info, OperationApply, ""))
}

// TestExecuteSingle_RefusesToApplyAbstractComponent verifies that an abstract
// component cannot be applied, while read-only operations still run.
func TestExecuteSingle_RefusesToApplyAbstractComponent(t *testing.T) {
	originalInit := initCliConfig
	originalProcess := processStacks
	t.Cleanup(func() {
		initCliConfig = originalInit
		processStacks = originalProcess
	})

	initCliConfig = func(schema.ConfigAndStacksInfo, bool) (schema.AtmosConfiguration, error) {
		return schema.AtmosConfiguration{}, nil
	}
	processStacks = func(_ *schema.AtmosConfiguration, info schema.ConfigAndStacksInfo, _, _, _ bool, _ []string, _ auth.AuthManager) (schema.ConfigAndStacksInfo, error) {
		info.ComponentIsEnabled = true
		info.ComponentIsAbstract = true
		info.ComponentSection = map[string]any{"metadata": map[string]any{"type": "abstract"}}
		return info, nil
	}

	err := Execute(&component.ExecutionContext{
		SubCommand:          "apply",
		Flags:               map[string]any{},
		ConfigAndStacksInfo: schema.ConfigAndStacksInfo{ComponentFromArg: "app-defaults", Stack: "dev"},
	}, OperationApply)
	require.ErrorIs(t, err, errUtils.ErrAbstractComponentCantBeProvisioned)
	require.ErrorContains(t, err, "app-defaults")

	for _, operation := range []Operation{OperationTemplate, OperationDiff, OperationValues, OperationDelete} {
		require.NoError(t, checkAbstractComponent(&schema.ConfigAndStacksInfo{ComponentIsAbstract: true}, operation), operation)
	}
	require.NoError(t, checkAbstractComponent(&schema.ConfigAndStacksInfo{}, OperationApply))
}
