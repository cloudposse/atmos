package configuration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/protobuf/proto"

	errUtils "github.com/cloudposse/atmos/errors"
	atmosio "github.com/cloudposse/atmos/pkg/io"
	adapter "github.com/cloudposse/atmos/pkg/plugin/adapter/component"
	pluginv1 "github.com/cloudposse/atmos/pkg/plugin/proto/atmos/plugin/v1"
	"github.com/cloudposse/atmos/pkg/schema"
)

func enabledConfig(t *testing.T) *schema.AtmosConfiguration {
	t.Helper()
	return &schema.AtmosConfiguration{BasePathAbsolute: t.TempDir(), Components: schema.Components{Terraform: schema.Terraform{Command: "tofu", ConfigurationProviders: map[string]schema.ComponentConfiguration{"terragrunt": {Enabled: true, Discovery: schema.ComponentDiscoveryConfig{Enabled: true, IncludedPaths: []string{"live/**"}}}}}}}
}

func unit(t *testing.T, name string) *pluginv1.DiscoveredComponent {
	t.Helper()
	value, err := adapter.EncodeObject(map[string]any{"source": "./modules/unit", "vars": map[string]any{}})
	require.NoError(t, err)
	return &pluginv1.DiscoveredComponent{Address: &pluginv1.ComponentAddress{Stack: "live", Component: name, ComponentType: "terraform"}, Provider: "terragrunt", Engine: "opentofu", Source: "live/" + name + "/terragrunt.hcl", Configuration: value, Sources: []*pluginv1.ComponentSource{{Path: "root.hcl", Kind: pluginv1.ComponentSource_FILE}, {Path: "modules", Kind: pluginv1.ComponentSource_DIRECTORY}}}
}

func TestSessionDiscoveryAndPreparation(t *testing.T) {
	config := enabledConfig(t)
	provider := NewMockProvider(gomock.NewController(t))
	provider.EXPECT().ComponentType().Return("terraform")
	network, app := unit(t, "network"), unit(t, "app")
	app.Dependencies = []*pluginv1.ComponentDependency{{Target: network.Address, Kind: pluginv1.ComponentDependency_OUTPUT}}
	discoveryCalls := 0
	provider.EXPECT().Discover(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, request *pluginv1.DiscoverComponentsRequest) (*pluginv1.DiscoverComponentsResponse, error) {
		if discoveryCalls == 0 {
			require.Equal(t, []string{"live/**"}, request.IncludePaths)
		} else {
			require.Equal(t, []string{"live/app/terragrunt.hcl", "live/network/terragrunt.hcl", "root.hcl"}, request.IncludePaths)
		}
		discoveryCalls++
		require.Nil(t, request.Effects)
		require.Equal(t, "tofu", request.Invocation.Environment["ATMOS_TERRAFORM_BINARY"])
		return &pluginv1.DiscoverComponentsResponse{Components: []*pluginv1.DiscoveredComponent{network, app}}, nil
	}).Times(2)
	calls := 0
	session, err := New(t.Context(), config, "apply", func(_ context.Context, names []string) (map[string]Provider, error) {
		calls++
		require.Equal(t, []string{"terragrunt"}, names)
		return map[string]Provider{"terragrunt": provider}, nil
	})
	require.NoError(t, err)
	require.Zero(t, calls)
	// Changing configuration after construction must not alter this invocation.
	config.Components.Terraform.ConfigurationProviders["terragrunt"].Discovery.IncludedPaths[0] = "different/**"
	first, err := session.Discover(t.Context())
	require.NoError(t, err)
	components := first["live"]["components"].(map[string]any)["terraform"].(map[string]any)
	appConfig := components["app"].(map[string]any)
	require.Equal(t, []any{"root.hcl"}, appConfig["dependencies"].(map[string]any)["files"])
	require.Equal(t, []any{map[string]any{"name": "network", "stack": "live", "kind": "terraform"}}, appConfig["dependencies"].(map[string]any)["components"])
	components["app"] = "corrupt"
	second, err := session.Discover(t.Context())
	require.NoError(t, err)
	require.IsType(t, map[string]any{}, second["live"]["components"].(map[string]any)["terraform"].(map[string]any)["app"])
	require.Equal(t, 1, calls)
	inputs, err := adapter.EncodeObject(map[string]any{"large": json.Number("9007199254740993")})
	require.NoError(t, err)
	backend, err := adapter.EncodeObject(map[string]any{"path": "state.tfstate"})
	require.NoError(t, err)
	provider.EXPECT().Prepare(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, request *pluginv1.ComponentRequest) (*pluginv1.PrepareComponentResponse, error) {
		require.Equal(t, "apply", request.Operation.Command)
		require.True(t, request.Effects.StateReads)
		require.Equal(t, "stage", request.Invocation.Environment["TF_WORKSPACE"])
		require.Equal(t, "override", request.Invocation.Environment["FROM_COMPONENT"])
		return &pluginv1.PrepareComponentResponse{Engine: "opentofu", ModuleSource: "/module", Inputs: inputs, State: &pluginv1.ComponentStateIdentity{BackendType: "local", Backend: backend, Workspace: "stage", WorkingDirectory: config.BasePathAbsolute}, Files: []*pluginv1.ComponentGeneratedFile{{Path: "context.tf", Content: []byte("{{ literal }}"), IfExists: "overwrite"}}}, nil
	})
	networkState := &pluginv1.ComponentStateIdentity{BackendType: "local", Backend: backend, Workspace: "default", WorkingDirectory: config.BasePathAbsolute}
	provider.EXPECT().ResolveState(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, request *pluginv1.ComponentRequest) (*pluginv1.ResolveComponentStateResponse, error) {
		require.Equal(t, "network", request.Address.Component)
		require.Equal(t, "live/network/terragrunt.hcl", request.Source)
		return &pluginv1.ResolveComponentStateResponse{State: networkState}, nil
	}).Times(2)
	prepared, err := session.Prepare(t.Context(), &schema.ConfigAndStacksInfo{Stack: "live", ComponentFromArg: "app", Command: "tofu", SubCommand: "apply", TerraformWorkspace: "stage", ComponentSettingsSection: map[string]any{"configuration": map[string]any{schema.ConfigurationOwnedKey: true}}, ComponentEnvList: []string{"FROM_COMPONENT=original", "FROM_COMPONENT=override"}, ComponentEnvSection: map[string]any{"FROM_COMPONENT": "override"}})
	require.NoError(t, err)
	require.Equal(t, json.Number("9007199254740993"), prepared.Inputs["large"])
	require.Equal(t, filepath.Join(config.BasePathAbsolute, "state.tfstate"), prepared.Backend["path"])
	require.Equal(t, "{{ literal }}", string(prepared.Files[0].Content))
}

func TestSessionRejectsInvalidScope(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(*schema.ComponentConfiguration)
		want   error
	}{
		{"mode", func(c *schema.ComponentConfiguration) { c.Mode = "cli" }, errUtils.ErrPluginInvalidConfig},
		{"escape", func(c *schema.ComponentConfiguration) { c.Discovery.IncludedPaths = []string{"../**"} }, errUtils.ErrPluginInvalidConfig},
		{"options", func(c *schema.ComponentConfiguration) { c.Options = map[string]any{"enabled": false} }, errUtils.ErrPluginInvalidConfig},
	} {
		t.Run(test.name, func(t *testing.T) {
			config := enabledConfig(t)
			settings := config.Components.Terraform.ConfigurationProviders["terragrunt"]
			test.change(&settings)
			config.Components.Terraform.ConfigurationProviders["terragrunt"] = settings
			// Reading configuration never fails on plugin settings, so `atmos config set` can repair them.
			session, err := New(t.Context(), config, "list", func(context.Context, []string) (map[string]Provider, error) {
				t.Fatal("must not load")
				return nil, nil
			})
			require.NoError(t, err)
			_, err = session.Discover(t.Context())
			require.ErrorIs(t, err, test.want)
			require.NotEmpty(t, errUtils.AllHints(err), "the error must say how to fix the setting")
		})
	}
	config := enabledConfig(t)
	_, err := New(t.Context(), config, "list", nil)
	require.ErrorIs(t, err, errUtils.ErrPluginInvalidConfig)
	settings := config.Components.Terraform.ConfigurationProviders["terragrunt"]
	settings.Provider = "terragrunt"
	config.Components.Terraform.ConfigurationProviders["duplicate"] = settings
	session, err := New(t.Context(), config, "list", func(context.Context, []string) (map[string]Provider, error) { return nil, nil })
	require.NoError(t, err)
	_, err = session.Discover(t.Context())
	require.ErrorIs(t, err, errUtils.ErrDuplicatePluginExtension)
}

// configuration.Attach gives a section named after a mixed-case export (recorded in lowercase) the
// export's exact name as its provider. The session must load and address the provider by that name.
func TestSessionLoadsTheSelectedProviderName(t *testing.T) {
	config := enabledConfig(t)
	settings := config.Components.Terraform.ConfigurationProviders["terragrunt"]
	settings.Provider = "Acme/HCL"
	config.Components.Terraform.ConfigurationProviders = map[string]schema.ComponentConfiguration{"acme/hcl": settings}
	var loaded []string
	session, err := New(t.Context(), config, "list", func(_ context.Context, names []string) (map[string]Provider, error) {
		loaded = names
		return nil, errUtils.ErrPluginUnsupportedExtension
	})
	require.NoError(t, err)
	_, err = session.Discover(t.Context())
	require.ErrorIs(t, err, errUtils.ErrPluginUnsupportedExtension)
	require.Equal(t, []string{"Acme/HCL"}, loaded)
}

// Enabling discovery without included_paths scopes it to the whole project instead of failing.
func TestDiscoveryWithoutIncludedPathsDefaultsToTheProject(t *testing.T) {
	config := enabledConfig(t)
	settings := config.Components.Terraform.ConfigurationProviders["terragrunt"]
	settings.Discovery.IncludedPaths = nil
	config.Components.Terraform.ConfigurationProviders["terragrunt"] = settings
	provider := NewMockProvider(gomock.NewController(t))
	provider.EXPECT().ComponentType().Return("terraform")
	provider.EXPECT().Discover(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, request *pluginv1.DiscoverComponentsRequest) (*pluginv1.DiscoverComponentsResponse, error) {
		require.Equal(t, []string{"**"}, request.IncludePaths)
		return &pluginv1.DiscoverComponentsResponse{}, nil
	})
	session, err := New(t.Context(), config, "list", func(context.Context, []string) (map[string]Provider, error) {
		return map[string]Provider{"terragrunt": provider}, nil
	})
	require.NoError(t, err)
	_, err = session.Discover(t.Context())
	require.NoError(t, err)
}

func TestSessionCancellationAndFailure(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan struct{})
	finished := make(chan struct{})
	session, err := New(ctx, enabledConfig(t), "list", func(ctx context.Context, _ []string) (map[string]Provider, error) {
		close(started)
		<-ctx.Done()
		close(finished)
		return nil, ctx.Err()
	})
	require.NoError(t, err)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, err := session.Discover(context.Background())
		require.ErrorIs(t, err, context.Canceled)
	}()
	<-started
	cancel()
	wg.Wait()
	<-finished
	_, err = New(ctx, enabledConfig(t), "list", func(context.Context, []string) (map[string]Provider, error) { return nil, nil })
	require.ErrorIs(t, err, context.Canceled)
	session, err = New(t.Context(), enabledConfig(t), "list", func(context.Context, []string) (map[string]Provider, error) {
		return nil, errUtils.ErrPluginInvalidConfig
	})
	require.NoError(t, err)
	_, err = session.Discover(t.Context())
	require.ErrorIs(t, err, errUtils.ErrPluginInvalidConfig)
	prepared, err := session.Prepare(t.Context(), &schema.ConfigAndStacksInfo{})
	require.NoError(t, err)
	require.Nil(t, prepared)
	_, err = session.Prepare(t.Context(), &schema.ConfigAndStacksInfo{UseTerraformPlan: true, ComponentSettingsSection: map[string]any{"configuration": map[string]any{schema.ConfigurationOwnedKey: true}}})
	require.True(t, errors.Is(err, errUtils.ErrPluginUnsupportedExtension))
}

func TestSessionCallerCancellationDoesNotStopSharedDiscovery(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{})
	session, err := New(t.Context(), enabledConfig(t), "list", func(ctx context.Context, _ []string) (map[string]Provider, error) {
		close(started)
		select {
		case <-release:
			return nil, errUtils.ErrPluginInvalidConfig
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	require.NoError(t, err)
	caller, cancel := context.WithCancel(t.Context())
	first := make(chan error, 1)
	go func() {
		_, err := session.Discover(caller)
		first <- err
	}()
	<-started
	cancel()
	require.ErrorIs(t, <-first, context.Canceled)
	close(release)
	// The other waiter sees discovery's own result, not the first caller's cancellation.
	_, err = session.Discover(t.Context())
	require.ErrorIs(t, err, errUtils.ErrPluginInvalidConfig)
	require.NotErrorIs(t, err, context.Canceled)
}

func TestSessionRejectsConflictingDiscovery(t *testing.T) {
	for _, test := range []struct {
		name      string
		change    func(*pluginv1.DiscoveredComponent)
		duplicate bool
		want      error
	}{
		{name: "unsafe stack", change: func(c *pluginv1.DiscoveredComponent) { c.Address.Stack = "../outside" }, want: errUtils.ErrPluginProtocol},
		{name: "unsupported engine", change: func(c *pluginv1.DiscoveredComponent) { c.Engine = "pulumi" }, want: errUtils.ErrPluginUnsupportedExtension},
		{name: "invalid values", change: func(c *pluginv1.DiscoveredComponent) { c.Configuration = &pluginv1.ComponentValue{} }, want: errUtils.ErrPluginProtocol},
		{name: "duplicate", duplicate: true, want: errUtils.ErrDuplicatePluginExtension},
	} {
		t.Run(test.name, func(t *testing.T) {
			provider := NewMockProvider(gomock.NewController(t))
			provider.EXPECT().ComponentType().Return("terraform")
			instance := unit(t, "app")
			if test.change != nil {
				test.change(instance)
			}
			components := []*pluginv1.DiscoveredComponent{instance}
			if test.duplicate {
				components = append(components, instance)
			}
			provider.EXPECT().Discover(gomock.Any(), gomock.Any()).Return(&pluginv1.DiscoverComponentsResponse{Components: components}, nil)
			session, err := New(t.Context(), enabledConfig(t), "list", func(context.Context, []string) (map[string]Provider, error) {
				return map[string]Provider{"terragrunt": provider}, nil
			})
			require.NoError(t, err)
			result, err := session.Discover(t.Context())
			require.ErrorIs(t, err, test.want)
			require.Nil(t, result)
		})
	}
	session, err := New(t.Context(), enabledConfig(t), "list", func(context.Context, []string) (map[string]Provider, error) { return map[string]Provider{}, nil })
	require.NoError(t, err)
	_, err = session.Discover(t.Context())
	require.ErrorIs(t, err, errUtils.ErrPluginUnsupportedExtension)
}

func TestPreparedConfigurationRejectsUnsupportedValues(t *testing.T) {
	backend, err := adapter.EncodeObject(map[string]any{})
	require.NoError(t, err)
	response := &pluginv1.PrepareComponentResponse{Engine: "terraform", State: &pluginv1.ComponentStateIdentity{BackendType: "local", Backend: backend, WorkingDirectory: t.TempDir(), Workspace: "default"}}
	got, err := preparedConfiguration(response)
	require.NoError(t, err)
	require.Equal(t, filepath.Join(response.State.WorkingDirectory, "terraform.tfstate"), got.Backend["path"])
	response.Files = []*pluginv1.ComponentGeneratedFile{{Path: "generated.tf", IfExists: "overwrite_terragrunt"}}
	got, err = preparedConfiguration(response)
	require.NoError(t, err)
	require.Equal(t, "overwrite_terragrunt", got.Files[0].IfExists)
	response.Files = nil
	response.Inputs = &pluginv1.ComponentValue{}
	_, err = preparedConfiguration(response)
	require.ErrorIs(t, err, errUtils.ErrPluginProtocol)
	response.Inputs = nil
	response.State.Backend = &pluginv1.ComponentValue{}
	_, err = preparedConfiguration(response)
	require.ErrorIs(t, err, errUtils.ErrPluginProtocol)
}

func TestPreparedConfigurationCarriesFileMode(t *testing.T) {
	backend, err := adapter.EncodeObject(map[string]any{})
	require.NoError(t, err)
	response := &pluginv1.PrepareComponentResponse{Engine: "terraform", State: &pluginv1.ComponentStateIdentity{BackendType: "local", Backend: backend, WorkingDirectory: t.TempDir(), Workspace: "default"}, Files: []*pluginv1.ComponentGeneratedFile{{Path: "bin/run.sh", Content: []byte("#!/bin/sh\n"), IfExists: "overwrite", Mode: 0o755}, {Path: "main.tf", IfExists: "overwrite"}}}
	// The mode must survive wire encoding, and an older plugin that omits it decodes as zero.
	data, err := proto.Marshal(response)
	require.NoError(t, err)
	decoded := &pluginv1.PrepareComponentResponse{}
	require.NoError(t, proto.Unmarshal(data, decoded))
	prepared, err := preparedConfiguration(decoded)
	require.NoError(t, err)
	require.Len(t, prepared.Files, 2)
	require.Equal(t, "bin/run.sh", prepared.Files[0].Path)
	require.Equal(t, uint32(0o755), prepared.Files[0].Mode)
	require.Equal(t, "main.tf", prepared.Files[1].Path)
	require.Zero(t, prepared.Files[1].Mode)
}

func TestPreparedConfigurationRetainsSensitiveInputs(t *testing.T) {
	atmosio.Reset()
	t.Cleanup(atmosio.Reset)
	require.NoError(t, atmosio.Initialize())
	inputs, err := adapter.EncodeObject(map[string]any{"credentials": map[string]any{"private-input-key": ""}, "public": "visible"})
	require.NoError(t, err)
	inputs.SensitivePaths = []*pluginv1.ComponentValuePath{{Steps: []*pluginv1.ComponentValueStep{{Selector: &pluginv1.ComponentValueStep_Attribute{Attribute: "credentials"}}}}}
	prepared, err := preparedConfiguration(&pluginv1.PrepareComponentResponse{Inputs: inputs, State: &pluginv1.ComponentStateIdentity{}})
	require.NoError(t, err)
	require.Equal(t, map[string]bool{"credentials": true}, prepared.SensitiveInputKeys)
	require.Equal(t, map[string]any{"private-input-key": ""}, prepared.Inputs["credentials"])
}

func TestPreparationRevalidatesDependencyPaths(t *testing.T) {
	for _, change := range []string{"target", "removed", "added", "kind", "source", "selected source", "missing selected", "discovery error", "unchanged", "reordered"} {
		t.Run(change, func(t *testing.T) {
			provider := NewMockProvider(gomock.NewController(t))
			provider.EXPECT().ComponentType().Return("terraform")
			network, other, app := unit(t, "network"), unit(t, "other"), unit(t, "app")
			app.Dependencies = []*pluginv1.ComponentDependency{
				{Target: network.Address, Kind: pluginv1.ComponentDependency_OUTPUT},
				{Target: other.Address, Kind: pluginv1.ComponentDependency_ORDER},
			}
			initial := &pluginv1.DiscoverComponentsResponse{Components: []*pluginv1.DiscoveredComponent{network, other, app}}
			provider.EXPECT().Discover(gomock.Any(), gomock.Any()).Return(initial, nil)
			session, err := New(t.Context(), enabledConfig(t), "apply", func(context.Context, []string) (map[string]Provider, error) {
				return map[string]Provider{"terragrunt": provider}, nil
			})
			require.NoError(t, err)
			_, err = session.Discover(t.Context())
			require.NoError(t, err)
			originalRequest := proto.Clone(session.requests[0])
			current := proto.Clone(initial).(*pluginv1.DiscoverComponentsResponse)
			selected := current.Components[2]
			switch change {
			case "target":
				selected.Dependencies[0].Target = other.Address
			case "removed":
				selected.Dependencies = selected.Dependencies[1:]
			case "added":
				selected.Dependencies = append(selected.Dependencies, &pluginv1.ComponentDependency{Target: app.Address})
			case "kind":
				selected.Dependencies[0].Kind = pluginv1.ComponentDependency_ORDER
			case "source":
				current.Components[0].Source = "changed/terragrunt.hcl"
			case "selected source":
				selected.Source = "changed/app/terragrunt.hcl"
			case "missing selected":
				current.Components = current.Components[:2]
			case "reordered":
				selected.Dependencies[0], selected.Dependencies[1] = selected.Dependencies[1], selected.Dependencies[0]
			}
			provider.EXPECT().Discover(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, request *pluginv1.DiscoverComponentsRequest) (*pluginv1.DiscoverComponentsResponse, error) {
				require.Equal(t, map[string]string{"DEPENDENCY": "component", "IDENTITY": "selected", "TF_WORKSPACE": "stage", "ATMOS_TERRAFORM_BINARY": "tofu"}, request.Invocation.Environment)
				require.Equal(t, "apply", request.Operation.Command)
				require.Nil(t, request.Effects)
				require.Equal(t, []string{"live/app/terragrunt.hcl", "live/network/terragrunt.hcl", "live/other/terragrunt.hcl", "root.hcl"}, request.IncludePaths)
				if change == "discovery error" {
					return nil, context.Canceled
				}
				return current, nil
			})
			if change == "unchanged" || change == "reordered" {
				provider.EXPECT().ResolveState(gomock.Any(), gomock.Any()).Return(&pluginv1.ResolveComponentStateResponse{State: &pluginv1.ComponentStateIdentity{BackendType: "local"}}, nil).Times(2)
				provider.EXPECT().Prepare(gomock.Any(), gomock.Any()).Return(&pluginv1.PrepareComponentResponse{Engine: "opentofu", State: &pluginv1.ComponentStateIdentity{}}, nil)
			}
			result, err := session.Prepare(t.Context(), &schema.ConfigAndStacksInfo{
				Stack: "live", ComponentFromArg: "app", Command: "tofu", SubCommand: "apply", TerraformWorkspace: "stage",
				ComponentSettingsSection: map[string]any{"configuration": map[string]any{schema.ConfigurationOwnedKey: true}}, SanitizedEnv: []string{"IDENTITY=selected", "DEPENDENCY=identity"}, ComponentEnvList: []string{"DEPENDENCY=component"},
			})
			switch change {
			case "unchanged", "reordered":
				require.NoError(t, err)
				require.NotNil(t, result)
			case "discovery error":
				require.ErrorIs(t, err, context.Canceled)
			default:
				require.ErrorIs(t, err, errUtils.ErrPluginInvalidConfig)
				require.Nil(t, result)
			}
			// Revalidation must leave the scheduled inventory and request untouched.
			require.True(t, proto.Equal(originalRequest, session.requests[0]))
			require.Equal(t, "network", app.Dependencies[0].Target.Component)
			require.Equal(t, "live/network/terragrunt.hcl", network.Source)
		})
	}
}

func TestRevisionDiscoveryIsolated(t *testing.T) {
	config := enabledConfig(t)
	baseRoot := t.TempDir()
	provider := NewMockProvider(gomock.NewController(t))
	provider.EXPECT().ComponentType().Return("terraform").Times(2)
	provider.EXPECT().Discover(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, request *pluginv1.DiscoverComponentsRequest) (*pluginv1.DiscoverComponentsResponse, error) {
		require.Nil(t, request.Effects, "revision discovery cannot read state or run commands")
		require.Equal(t, "plan", request.Operation.Command)
		name := "head"
		if request.RootDirectory == baseRoot {
			name = "base"
		} else {
			require.Equal(t, config.BasePathAbsolute, request.RootDirectory)
		}
		return &pluginv1.DiscoverComponentsResponse{Components: []*pluginv1.DiscoveredComponent{unit(t, name)}}, nil
	}).Times(2)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	head, err := New(ctx, config, "plan", func(context.Context, []string) (map[string]Provider, error) {
		return map[string]Provider{"terragrunt": provider}, nil
	})
	require.NoError(t, err)
	headDefinitions, err := head.Discover(t.Context())
	require.NoError(t, err)
	revision, err := head.ForRevision(baseRoot)
	require.NoError(t, err)
	baseDefinitions, err := revision.Discover(t.Context())
	require.NoError(t, err)
	require.Contains(t, baseDefinitions["live"]["components"].(map[string]any)["terraform"], "base")
	again, err := head.Discover(t.Context())
	require.NoError(t, err)
	require.Equal(t, headDefinitions, again)
	require.Contains(t, again["live"]["components"].(map[string]any)["terraform"], "head")
	// A revision's request data must not alias the HEAD request in either direction.
	base := revision.(*Session)
	base.requests[0].IncludePaths[0] = "base/**"
	require.Equal(t, "live/**", head.requests[0].IncludePaths[0])
	head.requests[0].Invocation.Environment["REVISION"] = "head"
	require.NotContains(t, base.requests[0].Invocation.Environment, "REVISION")
	_, err = head.ForRevision("relative")
	require.ErrorIs(t, err, errUtils.ErrPluginInvalidConfig)
	cancel()
	_, err = head.ForRevision(baseRoot)
	require.ErrorIs(t, err, context.Canceled)
	_, err = revision.Discover(t.Context())
	require.ErrorIs(t, err, context.Canceled)
}

// A revision rejects the same invalid configuration as the HEAD session instead of discovering
// units that HEAD would refuse.
func TestRevisionInheritsConfigurationRejection(t *testing.T) {
	config := enabledConfig(t)
	provider := NewMockProvider(gomock.NewController(t))
	provider.EXPECT().ComponentType().Return("terraform").AnyTimes()
	head, err := New(t.Context(), config, "plan", func(context.Context, []string) (map[string]Provider, error) {
		return map[string]Provider{"terragrunt": provider}, nil
	})
	require.NoError(t, err)
	rejection := fmt.Errorf("%w: duplicate section", errUtils.ErrDuplicatePluginExtension)
	head.rejectSection("terragrunt", rejection)
	_, err = head.Discover(t.Context())
	require.ErrorIs(t, err, errUtils.ErrDuplicatePluginExtension)

	revision, err := head.ForRevision(t.TempDir())
	require.NoError(t, err)
	_, err = revision.Discover(t.Context())
	require.ErrorIs(t, err, errUtils.ErrDuplicatePluginExtension)
}

func TestRevisionKeepsImportProvidersButNotImportedUnits(t *testing.T) {
	config := enabledConfig(t)
	settings := config.Components.Terraform.ConfigurationProviders["terragrunt"]
	settings.Discovery.Enabled = false
	config.Components.Terraform.ConfigurationProviders["terragrunt"] = settings
	directories(t, config.BasePathAbsolute, "live")
	provider := NewMockProvider(gomock.NewController(t))
	provider.EXPECT().ComponentType().Return("terraform").AnyTimes()
	provider.EXPECT().Discover(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, request *pluginv1.DiscoverComponentsRequest) (*pluginv1.DiscoverComponentsResponse, error) {
		return &pluginv1.DiscoverComponentsResponse{Components: []*pluginv1.DiscoveredComponent{unit(t, "app")}}, nil
	}).Times(2)
	head, err := New(t.Context(), config, "list", func(context.Context, []string) (map[string]Provider, error) {
		return map[string]Provider{"terragrunt": provider}, nil
	})
	require.NoError(t, err)
	components, handled, err := head.ImportComponents(t.Context(), "terragrunt://live")
	require.NoError(t, err)
	require.True(t, handled)
	require.Contains(t, components, "app")

	baseRoot := t.TempDir()
	directories(t, baseRoot, "previous")
	rebased, err := head.ForRevision(baseRoot)
	require.NoError(t, err)
	revision := rebased.(*Session)
	require.Empty(t, revision.requests, "the revision must not inherit HEAD's discovery scope")
	require.Empty(t, revision.imported, "the revision must not inherit HEAD's imported units")
	require.Equal(t, baseRoot, revision.importProviders["terragrunt"].RootDirectory)
	require.Equal(t, config.BasePathAbsolute, head.importProviders["terragrunt"].RootDirectory, "HEAD's provider template is unchanged")

	// The revision accepts its own YAML imports independently of HEAD's.
	components, handled, err = revision.ImportComponents(t.Context(), "terragrunt://previous")
	require.NoError(t, err)
	require.True(t, handled)
	require.Contains(t, components, "app")
	require.Contains(t, revision.imported, "live/app/terragrunt.hcl")
}

func TestPreparationRejectsDependencyStateDrift(t *testing.T) {
	stateAt := func(path string) *pluginv1.ComponentStateIdentity {
		backend, err := adapter.EncodeObject(map[string]any{"path": path})
		require.NoError(t, err)
		return &pluginv1.ComponentStateIdentity{BackendType: "local", Backend: backend, Workspace: "default", WorkingDirectory: "/work"}
	}
	for _, test := range []struct {
		name                 string
		prepareNetworkFirst  bool
		dependent, reference *pluginv1.ComponentStateIdentity
		resolveErr           error
		want                 error
	}{
		{name: "same state", dependent: stateAt("network.tfstate"), reference: stateAt("network.tfstate")},
		{name: "state differs from discovery environment", dependent: stateAt("other.tfstate"), reference: stateAt("network.tfstate"), want: errUtils.ErrPluginInvalidConfig},
		{name: "state differs from prepared dependency", prepareNetworkFirst: true, dependent: stateAt("other.tfstate"), want: errUtils.ErrPluginInvalidConfig},
		{name: "matches prepared dependency", prepareNetworkFirst: true, dependent: stateAt("network.tfstate")},
		{name: "resolve failure", resolveErr: errUtils.ErrPluginProtocol, want: errUtils.ErrPluginProtocol},
	} {
		t.Run(test.name, func(t *testing.T) {
			provider := NewMockProvider(gomock.NewController(t))
			provider.EXPECT().ComponentType().Return("terraform")
			network, app := unit(t, "network"), unit(t, "app")
			app.Dependencies = []*pluginv1.ComponentDependency{{Target: network.Address, Kind: pluginv1.ComponentDependency_OUTPUT}}
			inventory := &pluginv1.DiscoverComponentsResponse{Components: []*pluginv1.DiscoveredComponent{network, app}}
			provider.EXPECT().Discover(gomock.Any(), gomock.Any()).Return(inventory, nil).AnyTimes()
			session, err := New(t.Context(), enabledConfig(t), "apply", func(context.Context, []string) (map[string]Provider, error) {
				return map[string]Provider{"terragrunt": provider}, nil
			})
			require.NoError(t, err)
			info := func(component string) *schema.ConfigAndStacksInfo {
				return &schema.ConfigAndStacksInfo{Stack: "live", ComponentFromArg: component, Command: "tofu", SubCommand: "apply", TerraformWorkspace: "default", ComponentSettingsSection: map[string]any{"configuration": map[string]any{schema.ConfigurationOwnedKey: true}}, SanitizedEnv: []string{"IDENTITY=" + component}}
			}
			if test.prepareNetworkFirst {
				provider.EXPECT().Prepare(gomock.Any(), gomock.Any()).Return(&pluginv1.PrepareComponentResponse{Engine: "opentofu", State: stateAt("network.tfstate")}, nil)
				_, err := session.Prepare(t.Context(), info("network"))
				require.NoError(t, err)
			}
			provider.EXPECT().ResolveState(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, request *pluginv1.ComponentRequest) (*pluginv1.ResolveComponentStateResponse, error) {
				require.Equal(t, "network", request.Address.Component)
				if test.resolveErr != nil {
					return nil, test.resolveErr
				}
				if request.Invocation.Environment["IDENTITY"] == "app" {
					return &pluginv1.ResolveComponentStateResponse{State: test.dependent}, nil
				}
				require.False(t, test.prepareNetworkFirst, "a prepared dependency must not be re-resolved")
				return &pluginv1.ResolveComponentStateResponse{State: test.reference}, nil
			}).MinTimes(1)
			if test.want == nil {
				provider.EXPECT().Prepare(gomock.Any(), gomock.Any()).Return(&pluginv1.PrepareComponentResponse{Engine: "opentofu", State: stateAt("app.tfstate")}, nil)
			}
			result, err := session.Prepare(t.Context(), info("app"))
			if test.want != nil {
				require.ErrorIs(t, err, test.want)
				require.Nil(t, result)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, result)
		})
	}
}

func TestDiscoveryConfiguredEnvironment(t *testing.T) {
	config := enabledConfig(t)
	config.Env = map[string]string{"DISCOVERY_SETTING": "configured"}
	t.Setenv("DISCOVERY_SETTING", "ambient-value")
	t.Setenv("DISCOVERY_AMBIENT", "ambient")
	settings := config.Components.Terraform.ConfigurationProviders["terragrunt"]
	request, err := discoveryRequest(config, &settings, "terragrunt", config.BasePathAbsolute, "plan")
	require.NoError(t, err)
	require.Equal(t, "configured", request.Invocation.Environment["DISCOVERY_SETTING"])
	require.Equal(t, "ambient", request.Invocation.Environment["DISCOVERY_AMBIENT"])
	require.Equal(t, "tofu", request.Invocation.Environment["ATMOS_TERRAFORM_BINARY"])
}

// A provider may depend only on its own components: a target owned by another provider is a protocol violation.
func TestDependencyOnAnotherProvidersUnitIsRejected(t *testing.T) {
	foreign := unit(t, "network")
	foreign.Provider = "other"
	own := unit(t, "db")
	tests := []struct {
		name    string
		target  *pluginv1.DiscoveredComponent
		address *pluginv1.ComponentAddress
		wantErr error
		hints   []string
		details []string
	}{
		{name: "foreign provider", target: foreign, address: foreign.Address, wantErr: errUtils.ErrPluginProtocol, hints: []string{"A provider may depend only on its own components."}, details: []string{"`terragrunt`", "`other`", "`live/network`", "`app`"}},
		{name: "same provider", target: own, address: own.Address},
		{name: "missing target", address: &pluginv1.ComponentAddress{Stack: "live", Component: "ghost", ComponentType: "terraform"}, wantErr: errUtils.ErrPluginInvalidConfig},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app := unit(t, "app")
			app.Dependencies = []*pluginv1.ComponentDependency{{Target: tt.address}}
			instances := map[[3]string]*pluginv1.DiscoveredComponent{addressKey(app.Address): app}
			if tt.target != nil {
				instances[addressKey(tt.target.Address)] = tt.target
			}
			err := brokenDependency(app, instances, map[failedKey]*failedUnit{})
			if tt.wantErr == nil {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, tt.wantErr)
			if tt.target == nil {
				return
			}
			require.Equal(t, tt.hints, errUtils.AllHints(err))
			joined := strings.Join(errUtils.AllDetails(err), "\n")
			for _, want := range tt.details {
				require.Contains(t, joined, want)
			}
		})
	}
}

// A state request on a revision window carries the explicit provider options of the invocation, as the
// revision's discovery does, so a feature override reaches the unit the revision resolves.
func TestRevisionStateRequestsCarryTheInvocationProviderOptions(t *testing.T) {
	config := enabledConfig(t)
	config.ComponentProviderOptions = map[string]map[string]schema.ComponentProviderOption{"terragrunt": {
		"feature":      {Value: map[string]any{"alpha": "true"}, FromCLI: true},
		"download_dir": {Value: "/job-cache", FromCLI: true, Type: "string", EnvNames: []string{"TG_DOWNLOAD_DIR"}},
	}}
	head, err := New(t.Context(), config, "plan", func(context.Context, []string) (map[string]Provider, error) { return nil, nil })
	require.NoError(t, err)
	require.NoError(t, head.configErr)
	_, headOptions, err := head.providerOperation("terragrunt", map[string]string{})
	require.NoError(t, err)
	require.Contains(t, headOptions, "feature")

	runtime, err := head.ForRevision(t.TempDir())
	require.NoError(t, err)
	revision := runtime.(*Session)
	_, options, err := revision.providerOperation("terragrunt", map[string]string{})
	require.NoError(t, err)

	require.Len(t, options, len(headOptions))
	feature, err := adapter.DecodeValue(options["feature"])
	require.NoError(t, err)
	require.Equal(t, map[string]any{"alpha": "true"}, feature)
	downloadDir, err := adapter.DecodeValue(options["download_dir"])
	require.NoError(t, err)
	require.Equal(t, "/job-cache", downloadDir)

	// Neither session aliases the other's encoded options.
	options["download_dir"].SensitivePaths = []*pluginv1.ComponentValuePath{{}}
	_, again, err := head.providerOperation("terragrunt", map[string]string{})
	require.NoError(t, err)
	require.Empty(t, again["download_dir"].SensitivePaths)
}

// An uncached state reference resolved on a revision window reaches the provider with the explicit
// provider options of the invocation, exactly as on the HEAD window, so a feature override applies to
// the revision's state. A window with no explicit options sends none.
func TestRevisionResolveStateSendsTheInvocationProviderOptionsToTheProvider(t *testing.T) {
	tests := []struct {
		name    string
		options map[string]map[string]schema.ComponentProviderOption
		want    map[string]any
	}{
		{
			name: "explicit options",
			options: map[string]map[string]schema.ComponentProviderOption{"terragrunt": {
				"feature":      {Value: map[string]any{"alpha": "true"}, FromCLI: true},
				"download_dir": {Value: "/job-cache", FromCLI: true, Type: "string", EnvNames: []string{"TG_DOWNLOAD_DIR"}},
			}},
			want: map[string]any{"feature": map[string]any{"alpha": "true"}, "download_dir": "/job-cache"},
		},
		{name: "no explicit options", want: map[string]any{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config := enabledConfig(t)
			config.ComponentProviderOptions = tt.options
			provider := NewMockProvider(gomock.NewController(t))
			provider.EXPECT().ComponentType().Return("terraform").AnyTimes()
			network := unit(t, "network")
			provider.EXPECT().Discover(gomock.Any(), gomock.Any()).Return(&pluginv1.DiscoverComponentsResponse{Components: []*pluginv1.DiscoveredComponent{network}}, nil).AnyTimes()
			roots := map[string]map[string]*pluginv1.ComponentValue{}
			provider.EXPECT().ResolveState(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, request *pluginv1.ComponentRequest) (*pluginv1.ResolveComponentStateResponse, error) {
				require.Equal(t, "network", request.Address.Component)
				roots[request.RootDirectory] = request.Operation.Options
				return &pluginv1.ResolveComponentStateResponse{State: &pluginv1.ComponentStateIdentity{BackendType: "local", Workspace: "default"}}, nil
			}).Times(2)
			head, err := New(t.Context(), config, "plan", func(context.Context, []string) (map[string]Provider, error) {
				return map[string]Provider{"terragrunt": provider}, nil
			})
			require.NoError(t, err)
			revisionRoot := t.TempDir()
			runtime, err := head.ForRevision(revisionRoot)
			require.NoError(t, err)
			info := &schema.ConfigAndStacksInfo{Stack: "live", ComponentFromArg: "network", Command: "tofu", SubCommand: "output", TerraformWorkspace: "default", ComponentSettingsSection: map[string]any{"configuration": map[string]any{schema.ConfigurationOwnedKey: true}}}

			// Nothing is cached on either window, so each state reference reaches the provider.
			_, err = head.ResolveState(t.Context(), info)
			require.NoError(t, err)
			_, err = runtime.(*Session).ResolveState(t.Context(), info)
			require.NoError(t, err)

			require.Len(t, roots, 2, "the head and the revision window each resolve their own state")
			decode := func(options map[string]*pluginv1.ComponentValue) map[string]any {
				decoded := make(map[string]any, len(options))
				for name, value := range options {
					decoded[name], err = adapter.DecodeValue(value)
					require.NoError(t, err)
				}
				return decoded
			}
			require.Contains(t, roots, config.BasePathAbsolute)
			require.Contains(t, roots, revisionRoot)
			require.Equal(t, tt.want, decode(roots[config.BasePathAbsolute]), "the head window sends the explicit options")
			require.Equal(t, tt.want, decode(roots[revisionRoot]), "the revision window sends the same explicit options")
		})
	}
}
