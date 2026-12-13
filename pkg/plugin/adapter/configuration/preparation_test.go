package configuration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	charm "github.com/charmbracelet/log"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/function/yamlsource"
	log "github.com/cloudposse/atmos/pkg/logger"
	adapter "github.com/cloudposse/atmos/pkg/plugin/adapter/component"
	pluginv1 "github.com/cloudposse/atmos/pkg/plugin/proto/atmos/plugin/v1"
	"github.com/cloudposse/atmos/pkg/schema"
)

// preparationSession discovers one "app" component and returns the mock that will prepare it.
func preparationSession(t *testing.T) (*Session, *MockProvider, *schema.ConfigAndStacksInfo) {
	t.Helper()
	provider := NewMockProvider(gomock.NewController(t))
	provider.EXPECT().ComponentType().Return("terraform").AnyTimes()
	// The session discovers lazily, and Prepare rediscovers to revalidate dependencies.
	provider.EXPECT().Discover(gomock.Any(), gomock.Any()).Return(&pluginv1.DiscoverComponentsResponse{Components: []*pluginv1.DiscoveredComponent{unit(t, "app")}}, nil).AnyTimes()
	session, err := New(t.Context(), enabledConfig(t), "apply", func(context.Context, []string) (map[string]Provider, error) {
		return map[string]Provider{"terragrunt": provider}, nil
	})
	require.NoError(t, err)
	info := &schema.ConfigAndStacksInfo{Stack: "live", ComponentFromArg: "app", SubCommand: "apply", ComponentSettingsSection: map[string]any{"configuration": map[string]any{schema.ConfigurationOwnedKey: true}}}
	return session, provider, info
}

func TestPrepareTranslatesGeneratedArtifactsAndWatchedSources(t *testing.T) {
	session, provider, info := preparationSession(t)
	info.AdditionalArgsAndFlags = []string{"-var=a=1", "-lock=false"}
	backend, err := adapter.EncodeObject(map[string]any{"bucket": "state"})
	require.NoError(t, err)
	var sent *pluginv1.ComponentRequest
	provider.EXPECT().Prepare(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, request *pluginv1.ComponentRequest) (*pluginv1.PrepareComponentResponse, error) {
		sent = request
		return &pluginv1.PrepareComponentResponse{
			Engine: "opentofu", BackendGenerated: true,
			State: &pluginv1.ComponentStateIdentity{BackendType: "s3", Backend: backend, Workspace: "stage"},
			Files: []*pluginv1.ComponentGeneratedFile{
				{Path: "backend.tf.json", Content: []byte("{}"), IfExists: "overwrite", Sensitive: true},
				{Path: "provider.tf", Content: []byte("p"), IfExists: "skip"},
				{Path: ".terraform.lock.hcl", Content: []byte("pins"), IfExists: "overwrite", UnitFileCopy: true},
			},
			Sources: []*pluginv1.ComponentSource{
				{Path: "root.hcl", Kind: pluginv1.ComponentSource_FILE},
				{Path: "modules", Kind: pluginv1.ComponentSource_DIRECTORY},
			},
		}, nil
	})
	prepared, err := session.Prepare(t.Context(), info)
	require.NoError(t, err)

	require.True(t, prepared.BackendGenerated)
	require.Equal(t, []schema.ComponentConfigurationFile{
		{Path: "backend.tf.json", Content: []byte("{}"), IfExists: "overwrite", Sensitive: true},
		{Path: "provider.tf", Content: []byte("p"), IfExists: "skip"},
		{Path: ".terraform.lock.hcl", Content: []byte("pins"), IfExists: "overwrite", UnitFileCopy: true},
	}, prepared.Files)
	require.Equal(t, []schema.ComponentConfigurationSource{{Path: "root.hcl"}, {Path: "modules", Directory: true}}, prepared.Sources)

	require.Equal(t, []string{"-var=a=1", "-lock=false"}, sent.Operation.TerraformArguments)
	info.AdditionalArgsAndFlags[0] = "mutated"
	require.Equal(t, "-var=a=1", sent.Operation.TerraformArguments[0], "the request owns a copy of the arguments")
}

func TestPreparedConfigurationPreservesSensitiveEmptyInputKeys(t *testing.T) {
	inputs, err := adapter.EncodeObject(map[string]any{"password": "", "region": "us-east-1"})
	require.NoError(t, err)
	inputs.SensitivePaths = []*pluginv1.ComponentValuePath{{Steps: []*pluginv1.ComponentValueStep{{Selector: &pluginv1.ComponentValueStep_Attribute{Attribute: "password"}}}}}
	prepared, err := preparedConfiguration(&pluginv1.PrepareComponentResponse{
		Inputs: inputs, State: &pluginv1.ComponentStateIdentity{},
	})
	require.NoError(t, err)
	require.Equal(t, map[string]bool{"password": true}, prepared.SensitiveInputKeys)
	require.Equal(t, "", prepared.Inputs["password"])
}

func TestEngineMismatchNamesTheCommandAndBothEngines(t *testing.T) {
	session, _, info := preparationSession(t)
	info.Command = "terraform"

	_, err := session.Prepare(t.Context(), info)

	require.ErrorIs(t, err, errUtils.ErrConfigurationOverrideUnsupported)
	require.ErrorContains(t, err, `command "terraform" selects the terraform engine`)
	require.ErrorContains(t, err, "discovered for opentofu")
}

func TestPrepareRejectsDependenciesChangedSinceDiscovery(t *testing.T) {
	provider := NewMockProvider(gomock.NewController(t))
	provider.EXPECT().ComponentType().Return("terraform").AnyTimes()
	network, app := unit(t, "network"), unit(t, "app")
	moved := unit(t, "app")
	moved.Dependencies = []*pluginv1.ComponentDependency{{Target: network.Address, Kind: pluginv1.ComponentDependency_OUTPUT}}
	gomock.InOrder(
		provider.EXPECT().Discover(gomock.Any(), gomock.Any()).Return(&pluginv1.DiscoverComponentsResponse{Components: []*pluginv1.DiscoveredComponent{network, app}}, nil),
		provider.EXPECT().Discover(gomock.Any(), gomock.Any()).Return(&pluginv1.DiscoverComponentsResponse{Components: []*pluginv1.DiscoveredComponent{network, moved}}, nil),
	)
	session, err := New(t.Context(), enabledConfig(t), "apply", func(context.Context, []string) (map[string]Provider, error) {
		return map[string]Provider{"terragrunt": provider}, nil
	})
	require.NoError(t, err)
	info := &schema.ConfigAndStacksInfo{Stack: "live", ComponentFromArg: "app", SubCommand: "apply", ComponentSettingsSection: map[string]any{"configuration": map[string]any{schema.ConfigurationOwnedKey: true}}}

	prepared, err := session.Prepare(t.Context(), info)
	require.ErrorIs(t, err, errUtils.ErrPluginInvalidConfig)
	require.ErrorContains(t, err, "preparation changed discovered dependency paths")
	require.Nil(t, prepared, "Prepare must not run when dependencies changed")
}

func TestPrepareFailsClosed(t *testing.T) {
	failure := errors.New("provider crashed")
	for _, test := range []struct {
		name  string
		setup func(*MockProvider, *schema.ConfigAndStacksInfo)
		want  error
	}{
		{"undiscovered component", func(_ *MockProvider, info *schema.ConfigAndStacksInfo) { info.ComponentFromArg = "absent" }, errUtils.ErrPluginInvalidConfig},
		{"provider failure", func(p *MockProvider, _ *schema.ConfigAndStacksInfo) {
			p.EXPECT().Prepare(gomock.Any(), gomock.Any()).Return(nil, failure)
		}, failure},
		{"provider returns an unexpected engine", func(p *MockProvider, _ *schema.ConfigAndStacksInfo) {
			p.EXPECT().Prepare(gomock.Any(), gomock.Any()).Return(&pluginv1.PrepareComponentResponse{Engine: "terraform", State: &pluginv1.ComponentStateIdentity{}}, nil)
		}, errUtils.ErrPluginProtocol},
		{"saved plan", func(_ *MockProvider, info *schema.ConfigAndStacksInfo) { info.UseTerraformPlan = true }, errUtils.ErrPluginUnsupportedExtension},
	} {
		t.Run(test.name, func(t *testing.T) {
			session, provider, info := preparationSession(t)
			test.setup(provider, info)
			prepared, err := session.Prepare(t.Context(), info)
			require.ErrorIs(t, err, test.want)
			require.Nil(t, prepared)
		})
	}
}

func TestPrepareAcceptsTheEngineOfTheSelectedCommand(t *testing.T) {
	for _, test := range []struct {
		name, command, engine string
		want                  error
	}{
		{"command override selects OpenTofu", "/opt/bin/tofu", "opentofu", nil},
		{"versioned OpenTofu binary", "/opt/bin/TOFU-1.8", "opentofu", nil},
		{"command override selects Terraform", "/opt/bin/terraform", "terraform", nil},
		{"provider disagrees with the command", "/opt/bin/terraform", "opentofu", errUtils.ErrPluginProtocol},
	} {
		t.Run(test.name, func(t *testing.T) {
			session, provider, info := preparationSession(t)
			info.Command, info.ComponentCommand = test.command, test.command
			provider.EXPECT().Prepare(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, request *pluginv1.ComponentRequest) (*pluginv1.PrepareComponentResponse, error) {
				require.Equal(t, test.command, request.Invocation.Environment["ATMOS_TERRAFORM_BINARY"])
				return &pluginv1.PrepareComponentResponse{Engine: test.engine, State: &pluginv1.ComponentStateIdentity{}}, nil
			})
			_, err := session.Prepare(t.Context(), info)
			if test.want == nil {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, test.want)
		})
	}
}

func TestPreparedExecutionRejectsNilEntriesInEveryList(t *testing.T) {
	for _, test := range []struct {
		name      string
		execution *pluginv1.ComponentExecutionConfiguration
	}{
		{"extra arguments", &pluginv1.ComponentExecutionConfiguration{ExtraArguments: []*pluginv1.ComponentExtraArguments{nil}}},
		{"before hooks", &pluginv1.ComponentExecutionConfiguration{BeforeHooks: []*pluginv1.ComponentHook{nil}}},
		{"after hooks", &pluginv1.ComponentExecutionConfiguration{AfterHooks: []*pluginv1.ComponentHook{nil}}},
		{"error hooks", &pluginv1.ComponentExecutionConfiguration{ErrorHooks: []*pluginv1.ComponentHook{nil}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			execution, err := preparedExecution(test.execution)
			require.ErrorIs(t, err, errUtils.ErrPluginProtocol)
			require.Nil(t, execution)
		})
	}
}

func TestPrepareRejectsAnotherModuleSourceButAllowsOtherSourceSettings(t *testing.T) {
	for _, test := range []struct {
		name     string
		source   any
		want     bool
		redacted []string
	}{
		{name: "no source in the section"},
		{name: "same string", source: "./modules/unit"},
		{name: "same uri", source: map[string]any{"uri": "./modules/unit", "version": "1.2.3"}},
		{name: "settings without a uri", source: map[string]any{"version": "1.2.3"}},
		{name: "another uri", source: map[string]any{"uri": "./modules/other"}, want: true},
		{name: "another string", source: "./modules/other", want: true},
		{name: "unsupported shape", source: 42},
		{name: "credentials in another uri", source: "git::https://user:token-4f2a@example.com/org/modules.git?ref=v1&sshkey=key-9c1e", want: true, redacted: []string{"token-4f2a", "key-9c1e"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			session, provider, info := preparationSession(t)
			info.ComponentSection = map[string]any{"source": test.source}
			if test.want {
				_, err := session.Prepare(t.Context(), info)
				require.ErrorIs(t, err, errUtils.ErrConfigurationOverrideUnsupported)
				require.ErrorContains(t, err, "./modules/unit")
				for _, secret := range test.redacted {
					require.NotContains(t, err.Error(), secret)
				}
				if test.redacted == nil {
					require.ErrorContains(t, err, "./modules/other")
				}
				return
			}
			provider.EXPECT().Prepare(gomock.Any(), gomock.Any()).Return(&pluginv1.PrepareComponentResponse{Engine: "opentofu", State: &pluginv1.ComponentStateIdentity{}}, nil)
			_, err := session.Prepare(t.Context(), info)
			require.NoError(t, err)
		})
	}
}

func TestPrepareTranslatesErrorsExclusionAndFeatures(t *testing.T) {
	session, provider, info := preparationSession(t)
	signal, err := adapter.EncodeObject(map[string]any{"flag": true})
	require.NoError(t, err)
	provider.EXPECT().Prepare(gomock.Any(), gomock.Any()).Return(&pluginv1.PrepareComponentResponse{
		Engine: "opentofu", State: &pluginv1.ComponentStateIdentity{Backend: signal},
		Errors: &pluginv1.ComponentErrorsConfiguration{
			Retry:  []*pluginv1.ComponentRetryPolicy{{Name: "net", RetryableErrors: []string{"timeout", "!fatal"}, MaxAttempts: 3, SleepIntervalSeconds: 4}},
			Ignore: []*pluginv1.ComponentIgnorePolicy{{Name: "known", IgnorableErrors: []string{"exists"}, Message: "fine", Signals: map[string]*pluginv1.ComponentValue{"alert": signal}}},
		},
		Exclude:      &pluginv1.ComponentExclude{Condition: true, Actions: []string{"plan"}},
		FeatureFlags: map[string]string{"flag": "true"},
		Diagnostics:  []*pluginv1.Diagnostic{{Detail: &pluginv1.ErrorDetail{Code: "read_config_before_hook_ignored", Summary: "never runs", Severity: pluginv1.Severity_SEVERITY_WARNING}}},
	}, nil)
	prepared, err := session.Prepare(t.Context(), info)
	require.NoError(t, err)

	require.NotNil(t, prepared.Execution, "error handling alone still produces execution metadata")
	require.Equal(t, []schema.ComponentRetryPolicy{{Name: "net", Patterns: []string{"timeout", "!fatal"}, MaxAttempts: 3, SleepInterval: 4 * time.Second}}, prepared.Execution.Errors.Retry)
	require.Equal(t, "known", prepared.Execution.Errors.Ignore[0].Name)
	require.Equal(t, "fine", prepared.Execution.Errors.Ignore[0].Message)
	require.Equal(t, map[string]any{"flag": true}, prepared.Execution.Errors.Ignore[0].Signals["alert"])
	require.Equal(t, &schema.ComponentExclusion{Actions: []string{"plan"}}, prepared.Exclusion)
	require.Equal(t, map[string]string{"flag": "true"}, prepared.FeatureFlags)
}

func TestPrepareTranslatesAnIgnoredRun(t *testing.T) {
	for name, test := range map[string]struct {
		response *pluginv1.PrepareComponentResponse
		want     *schema.ComponentIgnoredRun
	}{
		"ignored":           {&pluginv1.PrepareComponentResponse{RunIgnored: true, IgnoredPolicy: "registry", IgnoredMessage: "down"}, &schema.ComponentIgnoredRun{Policy: "registry", Message: "down"}},
		"ignored, no text":  {&pluginv1.PrepareComponentResponse{RunIgnored: true}, &schema.ComponentIgnoredRun{}},
		"text without flag": {&pluginv1.PrepareComponentResponse{IgnoredPolicy: "registry", IgnoredMessage: "down"}, nil},
		"not ignored":       {&pluginv1.PrepareComponentResponse{}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			session, provider, info := preparationSession(t)
			response := test.response
			response.Engine, response.State = "opentofu", &pluginv1.ComponentStateIdentity{}
			provider.EXPECT().Prepare(gomock.Any(), gomock.Any()).Return(response, nil)
			prepared, err := session.Prepare(t.Context(), info)
			require.NoError(t, err)
			require.Equal(t, test.want, prepared.IgnoredRun)
		})
	}
}

// A provider leaves a registry source as written when the unit has read-config after hooks, which the
// host runs after preparation. Only that case is deferred: an excluded operation and an ignored run
// end the unit's run, and any other source is final.
func TestPrepareMarksAnUnresolvedRegistrySourceAsDeferred(t *testing.T) {
	const registry = "tfr://registry.example/acme/vpc/aws?version=1.0.0"
	for name, test := range map[string]struct {
		response *pluginv1.PrepareComponentResponse
		want     bool
	}{
		"registry source as written": {&pluginv1.PrepareComponentResponse{ModuleSource: registry}, true},
		"excluded operation":         {&pluginv1.PrepareComponentResponse{ModuleSource: registry, Exclude: &pluginv1.ComponentExclude{Condition: true, Actions: []string{"apply"}}}, false},
		"ignored run":                {&pluginv1.PrepareComponentResponse{ModuleSource: registry, RunIgnored: true}, false},
		"resolved source":            {&pluginv1.PrepareComponentResponse{ModuleSource: "git::https://github.com/acme/terraform-aws-vpc.git?ref=v1.0.0"}, false},
		"local source":               {&pluginv1.PrepareComponentResponse{ModuleSource: "/project/modules/vpc"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			session, provider, info := preparationSession(t)
			response := test.response
			response.Engine, response.State = "opentofu", &pluginv1.ComponentStateIdentity{}
			var sent *pluginv1.ComponentRequest
			provider.EXPECT().Prepare(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, request *pluginv1.ComponentRequest) (*pluginv1.PrepareComponentResponse, error) {
				sent = request
				return response, nil
			})
			prepared, err := session.Prepare(t.Context(), info)
			require.NoError(t, err)
			require.Equal(t, test.want, prepared.SourceDeferred)
			require.Empty(t, sent.Operation.Options, "the first preparation never claims that the hooks have run")
		})
	}
}

// Once the host has run the read-config hooks it prepares the unit again and says so with an
// operation option, so the provider resolves the registry source on that call.
func TestResolveDeferredSourceTellsTheProviderThatHooksHaveRun(t *testing.T) {
	session, provider, info := preparationSession(t)
	var sent *pluginv1.ComponentRequest
	provider.EXPECT().Prepare(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, request *pluginv1.ComponentRequest) (*pluginv1.PrepareComponentResponse, error) {
		sent = request
		return &pluginv1.PrepareComponentResponse{Engine: "opentofu", State: &pluginv1.ComponentStateIdentity{}, ModuleSource: "git::https://github.com/acme/terraform-aws-vpc.git?ref=v1.0.0"}, nil
	}).Times(1)
	prepared, err := session.ResolveDeferredSource(t.Context(), info)
	require.NoError(t, err)
	require.Equal(t, "git::https://github.com/acme/terraform-aws-vpc.git?ref=v1.0.0", prepared.Source)
	require.False(t, prepared.SourceDeferred)
	require.Len(t, sent.Operation.Options, 1)
	completed, err := adapter.DecodeValue(sent.Operation.Options["source_hooks_completed"])
	require.NoError(t, err)
	require.Equal(t, true, completed)
	require.Equal(t, "apply", sent.Operation.Command)
	require.True(t, sent.Effects.Network, "resolving the registry source needs the same effects as a preparation")
}

// The host executes against the backend of the first preparation, so the state identity cached for
// dependency checks stays that one when a read-config hook makes the second preparation report another.
func TestResolveDeferredSourceKeepsTheFirstStateIdentity(t *testing.T) {
	session, provider, info := preparationSession(t)
	states := []*pluginv1.ComponentStateIdentity{{BackendType: "s3", Workspace: "first"}, {BackendType: "local", Workspace: "second"}}
	sources := []string{"tfr://registry.example/acme/vpc/aws?version=1.0.0", "git::https://github.com/acme/terraform-aws-vpc.git?ref=v1.0.0"}
	calls := 0
	provider.EXPECT().Prepare(gomock.Any(), gomock.Any()).DoAndReturn(func(context.Context, *pluginv1.ComponentRequest) (*pluginv1.PrepareComponentResponse, error) {
		calls++
		return &pluginv1.PrepareComponentResponse{Engine: "opentofu", State: states[calls-1], ModuleSource: sources[calls-1]}, nil
	}).Times(2)
	cached := func() *pluginv1.ComponentStateIdentity {
		var found *pluginv1.ComponentStateIdentity
		session.prepared.Range(func(_, value any) bool {
			found = value.(*pluginv1.ComponentStateIdentity)
			return false
		})
		return found
	}
	prepared, err := session.Prepare(t.Context(), info)
	require.NoError(t, err)
	require.True(t, prepared.SourceDeferred)
	require.Equal(t, "first", cached().GetWorkspace())

	resolved, err := session.ResolveDeferredSource(t.Context(), info)
	require.NoError(t, err)
	require.Equal(t, sources[1], resolved.Source)
	require.Equal(t, "first", cached().GetWorkspace(), "the deferred-source call must not replace the cached state identity")
	require.Equal(t, "s3", cached().GetBackendType())
}

// The second preparation keeps what a single one returns for a run that ends, and rejects a provider
// that leaves the source unresolved again, because the host could neither fetch it nor ask a third time.
func TestResolveDeferredSourceKeepsRunEndingResultsAndRejectsAnUnresolvedSource(t *testing.T) {
	const registry = "tfr://registry.example/acme/vpc/aws?version=1.0.0"
	respond := func(t *testing.T, response *pluginv1.PrepareComponentResponse) (*schema.PreparedComponentConfiguration, error) {
		t.Helper()
		session, provider, info := preparationSession(t)
		response.Engine, response.State, response.ModuleSource = "opentofu", &pluginv1.ComponentStateIdentity{}, registry
		provider.EXPECT().Prepare(gomock.Any(), gomock.Any()).Return(response, nil)
		return session.ResolveDeferredSource(t.Context(), info)
	}

	ignored, err := respond(t, &pluginv1.PrepareComponentResponse{RunIgnored: true, IgnoredPolicy: "private"})
	require.NoError(t, err)
	require.Equal(t, &schema.ComponentIgnoredRun{Policy: "private"}, ignored.IgnoredRun)

	excluded, err := respond(t, &pluginv1.PrepareComponentResponse{Exclude: &pluginv1.ComponentExclude{Condition: true, Actions: []string{"apply"}}})
	require.NoError(t, err)
	require.Equal(t, &schema.ComponentExclusion{Actions: []string{"apply"}}, excluded.Exclusion)

	_, err = respond(t, &pluginv1.PrepareComponentResponse{})
	require.ErrorIs(t, err, errUtils.ErrPluginProtocol)
}

func TestPreparedErrorsRejectsPoliciesTheHostCannotHonor(t *testing.T) {
	empty, err := preparedErrors(&pluginv1.ComponentErrorsConfiguration{})
	require.NoError(t, err)
	require.Nil(t, empty)
	for name, source := range map[string]*pluginv1.ComponentErrorsConfiguration{
		"no attempts":         {Retry: []*pluginv1.ComponentRetryPolicy{{Name: "x", RetryableErrors: []string{"a"}}}},
		"nil retry":           {Retry: []*pluginv1.ComponentRetryPolicy{nil}},
		"bad retry pattern":   {Retry: []*pluginv1.ComponentRetryPolicy{{Name: "x", RetryableErrors: []string{"("}, MaxAttempts: 1}}},
		"bad ignore pattern":  {Ignore: []*pluginv1.ComponentIgnorePolicy{{Name: "x", IgnorableErrors: []string{"!("}}}},
		"nil ignore":          {Ignore: []*pluginv1.ComponentIgnorePolicy{nil}},
		"undecodable signals": {Ignore: []*pluginv1.ComponentIgnorePolicy{{Name: "x", Signals: map[string]*pluginv1.ComponentValue{"s": {TypeJson: []byte("nope")}}}}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := preparedErrors(source)
			require.Error(t, err)
		})
	}
}

func TestPreparedExclusionNeedsItsCondition(t *testing.T) {
	require.Nil(t, preparedExclusion(nil))
	require.Nil(t, preparedExclusion(&pluginv1.ComponentExclude{Actions: []string{"plan"}}))
	require.Equal(t, &schema.ComponentExclusion{Actions: []string{"plan"}}, preparedExclusion(&pluginv1.ComponentExclude{Condition: true, Actions: []string{"plan"}}))
}

func TestTerraformBinaryMustMatchDiscovery(t *testing.T) {
	info := &schema.ConfigAndStacksInfo{ComponentFromArg: "app", Stack: "live"}
	configuration, err := adapter.EncodeObject(map[string]any{"command": "tofu"})
	require.NoError(t, err)
	discovered := &pluginv1.DiscoveredComponent{Configuration: configuration}

	require.NoError(t, checkTerraformBinary(info, discovered, "tofu"))
	plain, err := adapter.EncodeObject(map[string]any{})
	require.NoError(t, err)
	require.NoError(t, checkTerraformBinary(info, &pluginv1.DiscoveredComponent{Configuration: plain}, ""), "a unit without terraform_binary has nothing to compare")
	removed := checkTerraformBinary(info, discovered, "")
	require.ErrorIs(t, removed, errUtils.ErrComponentBinaryChanged, "removing terraform_binary after discovery is a change")
	require.ErrorContains(t, removed, `discovered with "tofu"`)
	err = checkTerraformBinary(info, discovered, "terraform")
	require.ErrorIs(t, err, errUtils.ErrComponentBinaryChanged)
	require.ErrorContains(t, err, `now selects "terraform"`)
	require.ErrorContains(t, err, `discovered with "tofu"`)
}

func TestPrepareRejectsAnExecutableChangeSinceDiscovery(t *testing.T) {
	session, provider, info := preparationSession(t)
	provider.EXPECT().Prepare(gomock.Any(), gomock.Any()).Return(&pluginv1.PrepareComponentResponse{Engine: "opentofu", TerraformBinary: "tofu", State: &pluginv1.ComponentStateIdentity{}}, nil)
	_, err := session.Prepare(t.Context(), info)
	require.ErrorIs(t, err, errUtils.ErrComponentBinaryChanged)
}

// Compile-time sentinels for the schema fields the option tests depend on.
var (
	_ = schema.ComponentProviderOption{Value: "", Sensitive: true}
	_ = schema.AtmosConfiguration{ComponentProviderOptions: nil}
	_ = schema.ConfigAndStacksInfo{ComponentProviderOptions: nil}
)

func optionsConfig(t *testing.T, mode string) *schema.AtmosConfiguration {
	t.Helper()
	config := enabledConfig(t)
	settings := config.Components.Terraform.ConfigurationProviders["terragrunt"]
	settings.Mode = mode
	config.Components.Terraform.ConfigurationProviders["terragrunt"] = settings
	config.ComponentProviderOptions = map[string]map[string]schema.ComponentProviderOption{"terragrunt": {
		"quiet":    {Value: false},
		"retries":  {Value: 0},
		"feature":  {Value: map[string]any{"alpha": "true"}},
		"password": {Value: "s3cret", Sensitive: true},
	}}
	return config
}

func TestExplicitOptionsAndModeReachDiscoveryAndPreparation(t *testing.T) {
	for _, mode := range []string{"", "native", "executable"} {
		t.Run("mode "+mode, func(t *testing.T) {
			wantMode := mode
			if wantMode == "" {
				wantMode = "native"
			}
			check := func(operation *pluginv1.ComponentOperation) {
				require.Equal(t, wantMode, operation.Mode)
				require.Len(t, operation.Options, 4)
				quiet, err := adapter.DecodeValue(operation.Options["quiet"])
				require.NoError(t, err)
				require.Equal(t, false, quiet, "an explicit false is sent, not dropped")
				retries, err := adapter.DecodeValue(operation.Options["retries"])
				require.NoError(t, err)
				require.Equal(t, json.Number("0"), retries, "an explicit zero is sent, not dropped")
				require.Empty(t, operation.Options["quiet"].SensitivePaths)
				require.Len(t, operation.Options["password"].SensitivePaths, 1, "a sensitive option is marked at its root")
			}
			provider := NewMockProvider(gomock.NewController(t))
			provider.EXPECT().ComponentType().Return("terraform").AnyTimes()
			provider.EXPECT().Discover(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, request *pluginv1.DiscoverComponentsRequest) (*pluginv1.DiscoverComponentsResponse, error) {
				check(request.Operation)
				return &pluginv1.DiscoverComponentsResponse{Components: []*pluginv1.DiscoveredComponent{unit(t, "app")}}, nil
			}).MinTimes(1)
			if wantMode != "executable" {
				provider.EXPECT().Prepare(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, request *pluginv1.ComponentRequest) (*pluginv1.PrepareComponentResponse, error) {
					check(request.Operation)
					return &pluginv1.PrepareComponentResponse{Engine: "opentofu", State: &pluginv1.ComponentStateIdentity{}}, nil
				})
			}
			session, err := New(t.Context(), optionsConfig(t, mode), "plan", func(context.Context, []string) (map[string]Provider, error) {
				return map[string]Provider{"terragrunt": provider}, nil
			})
			require.NoError(t, err)
			info := &schema.ConfigAndStacksInfo{Stack: "live", ComponentFromArg: "app", SubCommand: "plan", ComponentSettingsSection: map[string]any{"configuration": map[string]any{schema.ConfigurationOwnedKey: true}}}
			if wantMode == "executable" {
				// The host never prepares an executable-mode unit; only discovery needs the plugin.
				_, err = session.Discover(t.Context())
				require.NoError(t, err)
				return
			}
			_, err = session.Prepare(t.Context(), info)
			require.NoError(t, err)
		})
	}
}

func TestPrepareForwardsBindingsFromTheSelectedImport(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"no provider options", "with provider options"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			config := importOnlyConfig(t)
			if name == "with provider options" {
				config.ComponentProviderOptions = map[string]map[string]schema.ComponentProviderOption{
					"terragrunt": {"level": {Value: "debug"}},
				}
			}
			check := func(op *pluginv1.ComponentOperation, color string) {
				t.Helper()
				bindings, err := adapter.DecodeObject(op.GetOptions()["import_bindings"])
				require.NoError(t, err)
				require.Equal(t, map[string]any{"inputs": map[string]any{"color": color}}, bindings)
				if name == "with provider options" {
					level, err := adapter.DecodeValue(op.GetOptions()["level"])
					require.NoError(t, err)
					require.Equal(t, "debug", level)
				}
			}
			provider := NewMockProvider(gomock.NewController(t))
			provider.EXPECT().ComponentType().Return("terraform").AnyTimes()
			session, err := New(t.Context(), config, "list", func(context.Context, []string) (map[string]Provider, error) {
				return map[string]Provider{"terragrunt": importInputsProvider{provider}}, nil
			})
			require.NoError(t, err)

			const uri = "terragrunt://live"
			expectDiscovery := func(color string) {
				provider.EXPECT().Discover(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, req *pluginv1.DiscoverComponentsRequest) (*pluginv1.DiscoverComponentsResponse, error) {
					require.Equal(t, []string{uri}, req.Imports)
					check(req.Operation, color)
					return &pluginv1.DiscoverComponentsResponse{Components: []*pluginv1.DiscoveredComponent{unit(t, color)}}, nil
				})
			}
			// Cache both imports before preparation, so each recheck must select its own baseline.
			for _, color := range []string{"blue", "green"} {
				expectDiscovery(color)
				components, handled, err := session.ImportWithBindings(t.Context(), uri, "", map[string]any{"color": color})
				require.NoError(t, err)
				require.True(t, handled)
				require.Contains(t, components, color)
			}
			for _, color := range []string{"green", "blue"} {
				expectDiscovery(color)
				source := unit(t, color).Source
				provider.EXPECT().Prepare(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, req *pluginv1.ComponentRequest) (*pluginv1.PrepareComponentResponse, error) {
					require.Equal(t, source, req.Source)
					check(req.Operation, color)
					return &pluginv1.PrepareComponentResponse{Engine: "opentofu", State: &pluginv1.ComponentStateIdentity{}}, nil
				})
				_, err := session.Prepare(t.Context(), &schema.ConfigAndStacksInfo{
					Stack: "dev", ComponentFromArg: color, SubCommand: "plan",
					ComponentSettingsSection: map[string]any{"configuration": map[string]any{schema.ConfigurationOwnedKey: true, "source": source}},
				})
				require.NoError(t, err)
			}
		})
	}
}

func TestOptionsAreAbsentWhenNoneWereSet(t *testing.T) {
	session, provider, info := preparationSession(t)
	provider.EXPECT().Prepare(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, request *pluginv1.ComponentRequest) (*pluginv1.PrepareComponentResponse, error) {
		require.Empty(t, request.Operation.Options)
		require.Equal(t, "native", request.Operation.Mode)
		return &pluginv1.PrepareComponentResponse{Engine: "opentofu", State: &pluginv1.ComponentStateIdentity{}}, nil
	})
	_, err := session.Prepare(t.Context(), info)
	require.NoError(t, err)
}

func TestPlanIdentityIncludesTheEffectiveOptions(t *testing.T) {
	identity := func(value string) string {
		config := enabledConfig(t)
		config.ComponentProviderOptions = map[string]map[string]schema.ComponentProviderOption{"terragrunt": {"level": {Value: value}}}
		mock := NewMockIdentifiedProvider(gomock.NewController(t))
		mock.EXPECT().ComponentType().Return("terraform").AnyTimes()
		mock.EXPECT().Discover(gomock.Any(), gomock.Any()).Return(&pluginv1.DiscoverComponentsResponse{Components: []*pluginv1.DiscoveredComponent{unit(t, "app")}}, nil)
		mock.EXPECT().Identity(gomock.Any()).Return("v1", nil).AnyTimes()
		provider := Provider(mock)
		session, err := New(t.Context(), config, "plan", func(context.Context, []string) (map[string]Provider, error) {
			return map[string]Provider{"terragrunt": provider}, nil
		})
		require.NoError(t, err)
		info := &schema.ConfigAndStacksInfo{Stack: "live", ComponentFromArg: "app", SubCommand: "plan", ComponentSettingsSection: map[string]any{"configuration": map[string]any{schema.ConfigurationOwnedKey: true}}}
		sum, err := session.PlanIdentity(t.Context(), info, nil)
		require.NoError(t, err)
		return sum
	}
	require.Equal(t, identity("debug"), identity("debug"))
	require.NotEqual(t, identity("debug"), identity("info"), "applying a plan reviewed with other options must be refused")
}

type stateProviderFixture struct {
	Provider
	resolve func(context.Context, *pluginv1.ComponentRequest) (*pluginv1.ResolveComponentStateResponse, error)
}

func (p *stateProviderFixture) ResolveState(ctx context.Context, req *pluginv1.ComponentRequest) (*pluginv1.ResolveComponentStateResponse, error) {
	return p.resolve(ctx, req)
}

func TestPrepareRefusesAnExecutableModeUnit(t *testing.T) {
	session, _, info := preparationSession(t)
	info.ComponentSettingsSection = map[string]any{"configuration": map[string]any{"engine": "terragrunt", schema.ConfigurationOwnedKey: true}}
	_, err := session.Prepare(t.Context(), info)
	require.ErrorIs(t, err, errUtils.ErrExecutableModeUnsupported)
}

func TestHostOutputBindingPreservesReference(t *testing.T) {
	app := unit(t, "app")
	app.Dependencies = []*pluginv1.ComponentDependency{{Target: unit(t, "network").Address, Kind: pluginv1.ComponentDependency_OUTPUT, HostReadsOutput: true}}
	config := map[string]any{
		"component_output_inputs": map[string]any{"range": map[string]any{"component": "network", "output": "cidr"}},
	}
	require.NoError(t, bindComponentOutputs(app, config))
	source, ok := yamlsource.Decode(config["vars"].(map[string]any)["range"].(string))
	require.True(t, ok)
	require.Equal(t, yamlsource.Source{Tag: "!terraform.state", Argument: "network .cidr", ComponentOutput: true}, source)
}

func TestExecutableDiscoveryEngineIsListed(t *testing.T) {
	instance := unit(t, "app")
	instance.Engine = "terragrunt"
	config, err := instanceConfig(instance, false)
	require.NoError(t, err)
	require.Equal(t, "terragrunt", config["settings"].(map[string]any)["configuration"].(map[string]any)["engine"])

	instance.Engine = "pulumi"
	_, err = instanceConfig(instance, false)
	require.ErrorIs(t, err, errUtils.ErrPluginUnsupportedExtension)
}

func TestSettingsValidationAcceptsBothModes(t *testing.T) {
	for _, mode := range []string{"", "native", "executable"} {
		require.NoError(t, validateSettings("terragrunt", &schema.ComponentConfiguration{Mode: mode}), mode)
	}
	require.ErrorIs(t, validateSettings("terragrunt", &schema.ComponentConfiguration{Mode: "cli"}), errUtils.ErrPluginInvalidConfig)
}

// captureAtmosLogs sends the Atmos logger to a buffer at debug level for one test.
func captureAtmosLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var output bytes.Buffer
	previous := log.GetLevel()
	log.SetOutput(&output)
	log.SetLevel(charm.DebugLevel)
	t.Cleanup(func() {
		log.SetOutput(os.Stderr)
		log.SetLevel(previous)
	})
	return &output
}

func TestPrepareAsksForTheAtmosLogLevelAndRendersEngineLogsScoped(t *testing.T) {
	session, provider, info := preparationSession(t)
	var sent *pluginv1.ComponentRequest
	provider.EXPECT().Prepare(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, request *pluginv1.ComponentRequest) (*pluginv1.PrepareComponentResponse, error) {
		sent = request
		return &pluginv1.PrepareComponentResponse{
			Engine: "opentofu", State: &pluginv1.ComponentStateIdentity{BackendType: "local"},
			Logs: []*pluginv1.LogEntry{
				{Level: pluginv1.LogLevel_LOG_LEVEL_DEBUG, Message: "reading include", Fields: map[string]string{"file": "root.hcl"}},
				{Level: pluginv1.LogLevel_LOG_LEVEL_TRACE, Message: "very detailed"},
			},
		}, nil
	})
	output := captureAtmosLogs(t)

	_, err := session.Prepare(t.Context(), info)

	require.NoError(t, err)
	require.Equal(t, "debug", sent.Invocation.LogLevel, "the plugin is told the Atmos log level")
	require.Contains(t, output.String(), "reading include")
	require.Contains(t, output.String(), "component=app")
	require.Contains(t, output.String(), "stack=live")
	require.Contains(t, output.String(), "file=root.hcl")
	require.NotContains(t, output.String(), "very detailed", "the Atmos level still decides what is visible")
}

// A debug event can quote a sensitive input, for example the output of sensitive(run_cmd(...)). The input
// is registered for masking before the events of the same response are rendered.
func TestPrepareMasksSensitiveInputsInTheLogsOfTheSameResponse(t *testing.T) {
	session, provider, info := preparationSession(t)
	inputs, err := adapter.EncodeObject(map[string]any{"token": "prep-log-secret-9f3c"})
	require.NoError(t, err)
	inputs.SensitivePaths = []*pluginv1.ComponentValuePath{{}}
	provider.EXPECT().Prepare(gomock.Any(), gomock.Any()).Return(&pluginv1.PrepareComponentResponse{
		Engine: "opentofu", Inputs: inputs, State: &pluginv1.ComponentStateIdentity{BackendType: "local"},
		Logs: []*pluginv1.LogEntry{{Level: pluginv1.LogLevel_LOG_LEVEL_DEBUG, Message: "run_cmd output: prep-log-secret-9f3c", Fields: map[string]string{"stdout": "prep-log-secret-9f3c"}}},
	}, nil)
	output := captureAtmosLogs(t)

	_, err = session.Prepare(t.Context(), info)

	require.NoError(t, err)
	require.Contains(t, output.String(), "run_cmd output")
	require.NotContains(t, output.String(), "prep-log-secret-9f3c")
}

func TestPrepareNamesAnUnknownInput(t *testing.T) {
	session, provider, info := preparationSession(t)
	inputs := &pluginv1.ComponentValue{TypeJson: []byte(`["object",{"zone":"string"}]`), Msgpack: []byte{0x81, 0xa4, 'z', 'o', 'n', 'e', 0xd4, 0x00, 0x00}}
	provider.EXPECT().Prepare(gomock.Any(), gomock.Any()).Return(&pluginv1.PrepareComponentResponse{Engine: "opentofu", Inputs: inputs, State: &pluginv1.ComponentStateIdentity{}, Logs: []*pluginv1.LogEntry{{Level: pluginv1.LogLevel_LOG_LEVEL_DEBUG, Message: "unregistered-secret"}}}, nil)
	output := captureAtmosLogs(t)

	_, err := session.Prepare(t.Context(), info)

	require.ErrorIs(t, err, errUtils.ErrPluginProtocol)
	require.Contains(t, err.Error()+strings.Join(errUtils.AllDetails(err), "\n"), "`zone`")
	require.NotContains(t, output.String(), "unregistered-secret")
}

func TestPrepareSuppressesLogsForMalformedInputs(t *testing.T) {
	session, provider, info := preparationSession(t)
	provider.EXPECT().Prepare(gomock.Any(), gomock.Any()).Return(&pluginv1.PrepareComponentResponse{
		Inputs: &pluginv1.ComponentValue{TypeJson: []byte("invalid")},
		Logs:   []*pluginv1.LogEntry{{Level: pluginv1.LogLevel_LOG_LEVEL_DEBUG, Message: "unregistered-secret"}},
	}, nil)
	output := captureAtmosLogs(t)
	_, err := session.Prepare(t.Context(), info)
	require.ErrorIs(t, err, errUtils.ErrPluginProtocol)
	require.NotContains(t, output.String(), "unregistered-secret")
}

func TestDiscoveryAndStateRenderEngineLogs(t *testing.T) {
	// The request is built when the session starts, so the level must be set before it.
	output := captureAtmosLogs(t)
	config := enabledConfig(t)
	mock := NewMockProvider(gomock.NewController(t))
	mock.EXPECT().ComponentType().Return("terraform")
	var sent *pluginv1.DiscoverComponentsRequest
	mock.EXPECT().Discover(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, request *pluginv1.DiscoverComponentsRequest) (*pluginv1.DiscoverComponentsResponse, error) {
		sent = request
		return &pluginv1.DiscoverComponentsResponse{
			Components: []*pluginv1.DiscoveredComponent{unit(t, "network")},
			Logs:       []*pluginv1.LogEntry{{Level: pluginv1.LogLevel_LOG_LEVEL_DEBUG, Message: "scanning live"}},
		}, nil
	})
	provider := &stateProviderFixture{Provider: mock, resolve: func(context.Context, *pluginv1.ComponentRequest) (*pluginv1.ResolveComponentStateResponse, error) {
		return &pluginv1.ResolveComponentStateResponse{
			State: &pluginv1.ComponentStateIdentity{BackendType: "local"},
			Logs:  []*pluginv1.LogEntry{{Level: pluginv1.LogLevel_LOG_LEVEL_DEBUG, Message: "resolving backend"}},
		}, nil
	}}
	session, err := New(t.Context(), config, "describe", func(context.Context, []string) (map[string]Provider, error) {
		return map[string]Provider{"terragrunt": provider}, nil
	})
	require.NoError(t, err)

	_, err = session.Discover(t.Context())
	require.NoError(t, err)
	_, err = session.ResolveState(t.Context(), &schema.ConfigAndStacksInfo{Stack: "live", ComponentFromArg: "network", SubCommand: "output", ComponentSettingsSection: map[string]any{"configuration": map[string]any{schema.ConfigurationOwnedKey: true}}})
	require.NoError(t, err)

	require.Equal(t, "debug", sent.Invocation.LogLevel)
	require.Contains(t, output.String(), "scanning live")
	require.Contains(t, output.String(), "resolving backend")
	require.Contains(t, output.String(), "component=network")
}

func TestEnvironmentOptionsUseProjectAndPreparationEnvironment(t *testing.T) {
	for _, fromCLI := range []bool{false, true} {
		t.Run(fmt.Sprint(fromCLI), func(t *testing.T) {
			t.Setenv("TG_DOWNLOAD_DIR", "/job-cache")
			config := enabledConfig(t)
			config.Env = map[string]string{"TG_DOWNLOAD_DIR": "/project-cache"}
			config.ComponentProviderOptions = map[string]map[string]schema.ComponentProviderOption{"terragrunt": {
				"download_dir": {Value: "/job-cache", FromCLI: fromCLI, Type: "string", EnvNames: []string{"TG_DOWNLOAD_DIR"}},
			}}
			session, err := New(t.Context(), config, "plan", func(context.Context, []string) (map[string]Provider, error) { return nil, nil })
			require.NoError(t, err)
			require.NoError(t, session.configErr)
			value, err := adapter.DecodeValue(session.requests[0].Operation.Options["download_dir"])
			require.NoError(t, err)
			want := "/project-cache"
			if fromCLI {
				want = "/job-cache"
			}
			require.Equal(t, want, value)
			// Later caller mutations must not change the invocation's declarations.
			config.ComponentProviderOptions["terragrunt"]["download_dir"].EnvNames[0] = "POISONED"
			_, absent, err := session.providerOperation("terragrunt", map[string]string{})
			require.NoError(t, err)
			if fromCLI {
				require.Contains(t, absent, "download_dir")
			} else {
				require.NotContains(t, absent, "download_dir", "sanitized identity must not restore an ambient option")
			}
			for _, current := range []string{"/component-cache", ""} {
				_, options, err := session.providerOperation("terragrunt", map[string]string{"TG_DOWNLOAD_DIR": current})
				require.NoError(t, err)
				value, err := adapter.DecodeValue(options["download_dir"])
				require.NoError(t, err)
				if fromCLI {
					require.Equal(t, "/job-cache", value)
				} else {
					require.Equal(t, current, value)
				}
			}
			session.providerOptionValues["terragrunt"]["download_dir"].EnvNames[0] = "SESSION_ONLY"
			require.Equal(t, "POISONED", config.ComponentProviderOptions["terragrunt"]["download_dir"].EnvNames[0])
		})
	}
}

func TestCommandOverrideKeepsDiscoveryEngineAndValidatesPreparation(t *testing.T) {
	for _, returnedEngine := range []string{"opentofu", "terraform"} {
		t.Run(returnedEngine, func(t *testing.T) {
			config := enabledConfig(t)
			config.Components.Terraform.Command = "terraform"
			provider := NewMockProvider(gomock.NewController(t))
			provider.EXPECT().ComponentType().Return("terraform")
			provider.EXPECT().Discover(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, request *pluginv1.DiscoverComponentsRequest) (*pluginv1.DiscoverComponentsResponse, error) {
				component := unit(t, "app")
				component.Engine = "terraform"
				if request.Invocation.Environment["ATMOS_TERRAFORM_BINARY"] == "tofu" {
					component.Engine = "opentofu"
				}
				return &pluginv1.DiscoverComponentsResponse{Components: []*pluginv1.DiscoveredComponent{component}}, nil
			}).Times(2)
			provider.EXPECT().Prepare(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, request *pluginv1.ComponentRequest) (*pluginv1.PrepareComponentResponse, error) {
				require.Equal(t, "tofu", request.Invocation.Environment["ATMOS_TERRAFORM_BINARY"])
				return &pluginv1.PrepareComponentResponse{Engine: returnedEngine, State: &pluginv1.ComponentStateIdentity{}}, nil
			})
			session, err := New(t.Context(), config, "plan", func(context.Context, []string) (map[string]Provider, error) {
				return map[string]Provider{"terragrunt": provider}, nil
			})
			require.NoError(t, err)
			info := &schema.ConfigAndStacksInfo{Stack: "live", ComponentFromArg: "app", SubCommand: "plan", Command: "tofu", ComponentCommand: "tofu", ComponentSettingsSection: map[string]any{"configuration": map[string]any{schema.ConfigurationOwnedKey: true}}}
			prepared, err := session.Prepare(t.Context(), info)
			if returnedEngine == "terraform" {
				require.ErrorIs(t, err, errUtils.ErrPluginProtocol)
				require.Nil(t, prepared)
			} else {
				require.NoError(t, err)
				require.NotNil(t, prepared)
			}
		})
	}
}

func TestPreparationDoesNotRediscoverEveryIndependentUnit(t *testing.T) {
	provider := NewMockProvider(gomock.NewController(t))
	provider.EXPECT().ComponentType().Return("terraform")
	var units []*pluginv1.DiscoveredComponent
	for i := range 200 {
		units = append(units, unit(t, fmt.Sprintf("unit-%d", i)))
	}
	evaluated := 0
	provider.EXPECT().Discover(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, request *pluginv1.DiscoverComponentsRequest) (*pluginv1.DiscoverComponentsResponse, error) {
		var selected []*pluginv1.DiscoveredComponent
		for _, candidate := range units {
			if slices.Contains(request.IncludePaths, "live/**") || slices.Contains(request.IncludePaths, candidate.Source) {
				selected = append(selected, candidate)
			}
		}
		evaluated += len(selected)
		return &pluginv1.DiscoverComponentsResponse{Components: selected}, nil
	}).Times(201)
	provider.EXPECT().Prepare(gomock.Any(), gomock.Any()).Return(&pluginv1.PrepareComponentResponse{Engine: "opentofu", State: &pluginv1.ComponentStateIdentity{}}, nil).Times(200)
	session, err := New(t.Context(), enabledConfig(t), "plan", func(context.Context, []string) (map[string]Provider, error) {
		return map[string]Provider{"terragrunt": provider}, nil
	})
	require.NoError(t, err)
	for _, candidate := range units {
		prepared, err := session.Prepare(t.Context(), &schema.ConfigAndStacksInfo{Stack: "live", ComponentFromArg: candidate.Address.Component, SubCommand: "plan", ComponentSettingsSection: map[string]any{"configuration": map[string]any{schema.ConfigurationOwnedKey: true}}})
		require.NoError(t, err)
		require.NotNil(t, prepared)
	}
	require.Equal(t, 400, evaluated, "one initial inventory plus one unit per preparation")
}
