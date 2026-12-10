package bootstrap

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"

	"google.golang.org/protobuf/types/known/structpb"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/api"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/plugin/bridge"
	pluginconfig "github.com/cloudposse/atmos/pkg/plugin/config"
	"github.com/cloudposse/atmos/pkg/plugin/extension"
	pluginv1 "github.com/cloudposse/atmos/pkg/plugin/proto/atmos/plugin/v1"
	"github.com/cloudposse/atmos/pkg/plugin/runtime/native"
	"github.com/cloudposse/atmos/pkg/schema"
)

// Output selects command data and diagnostic streams.
type Output struct {
	Stdout, Stderr io.Writer
	// Export binds a shortcut to the command that was discovered at startup.
	Export string
	// OnStart identifies the selected command before invoking the plugin.
	OnStart func(alias, name, description string)
}

// Run executes the selected command export of an installed package.
func Run(ctx context.Context, atmos *schema.AtmosConfiguration, alias string, arguments []string, output Output) error {
	defer perf.Track(atmos, "pluginbootstrap.Run")()
	activation, err := commandSelection(ctx, atmos, alias)
	if err != nil {
		return err
	}
	if output.Export != "" && activation.Name != output.Export {
		return errUtils.ErrPluginInvalidConfig
	}
	declaration := atmos.Plugins.Packages[alias]
	settings := declaration.Config
	if path, ok := activation.Metadata["schema"].(string); ok {
		compiled, err := extension.CompileSchema(activation.Directory, path)
		if err != nil {
			return err
		}
		if settings == nil {
			settings = map[string]any{}
		}
		if err := compiled.Validate(settings); err != nil {
			return errUtils.ErrPluginInvalidConfig
		}
	}
	values, err := structpb.NewStruct(settings)
	if err != nil {
		return errUtils.ErrPluginInvalidConfig
	}
	timeout, err := pluginconfig.PackageTimeout(atmos.Plugins.Packages[alias])
	if err != nil {
		return err
	}
	directory, err := os.Getwd()
	if err != nil {
		return err
	}
	environment, err := commandEnvironment(declaration.CommandEnvironment)
	if err != nil {
		return err
	}
	// Some native libraries read process settings before Commands.Run. Forward only
	// names requested by this export AND granted by the consumer.
	processEnv, err := commandProcessEnvironment(activation.Metadata["process_environment"], environment)
	if err != nil {
		return err
	}
	handle, err := native.Start(ctx, activation.Executable, native.WithEnvironment(processEnv), native.WithDirectory(activation.Directory), native.WithDescription(activation.Description), native.WithCallTimeout(timeout))
	if err != nil {
		return err
	}
	defer handle.Close()
	if output.OnStart != nil {
		description, _ := activation.Metadata["description"].(string)
		output.OnStart(alias, activation.Name, description)
	}
	// Command execution receives HTTP but no auth provider's private credential namespace.
	return handle.Invoke(ctx, bridge.Invocation{Namespace: activation.Package + ":command:" + activation.Name, HTTP: api.HTTPService{}}, func(ctx context.Context, invocation *pluginv1.Invocation) error {
		invocation.WorkingDirectory = directory
		invocation.Environment = environment
		return handle.Command(ctx, &pluginv1.CommandRequest{Invocation: invocation, Name: activation.Name, Arguments: arguments, Settings: values}, output.Stdout, output.Stderr)
	})
}

func commandSelection(ctx context.Context, atmos *schema.AtmosConfiguration, alias string) (extension.Activation, error) {
	state, err := selectedPackages(ctx, atmos, alias)
	if err != nil {
		return extension.Activation{}, err
	}
	entry, exists := state.Packages[alias]
	if !exists {
		return extension.Activation{}, fmt.Errorf("%w: %s", errUtils.ErrPluginNotInstalled, alias)
	}
	announceLocal(atmos, state)
	definition, err := loadLocalManifest(alias, &entry)
	if err != nil {
		return extension.Activation{}, err
	}
	registry, err := Descriptors()
	if err != nil {
		return extension.Activation{}, err
	}
	bindings, err := registry.Validate(entry.Path, definition.Spec.Capabilities)
	if err != nil {
		return extension.Activation{}, repairLocal(alias, &entry, err)
	}
	expected, err := DescribePackage(entry.Path, definition, bindings)
	if err != nil {
		return extension.Activation{}, repairLocal(alias, &entry, err)
	}
	executable := selectedExecutable(&entry, definition)
	if err := validateExecutable(entry.Path, executable); err != nil {
		return extension.Activation{}, repairLocal(alias, &entry, err)
	}
	binding, err := selectCommand(bindings, atmos.Plugins.Packages[alias].Command)
	if err != nil {
		return extension.Activation{}, err
	}
	return extension.Activation{Binding: binding, Package: definition.Metadata.Name, Executable: filepath.Join(entry.Path, executable), Description: expected}, nil
}

func selectCommand(bindings []extension.Binding, selected string) (extension.Binding, error) {
	var candidates []extension.Binding
	for _, binding := range bindings {
		if binding.Capability == "command" && (selected == "" || selected == binding.Name) {
			candidates = append(candidates, binding)
		}
	}
	if len(candidates) != 1 {
		return extension.Binding{}, fmt.Errorf("%w: select one exported command with plugins.packages.<alias>.command", errUtils.ErrPluginInvalidConfig)
	}
	return candidates[0], nil
}

// The consumer grants exact variable names to a command.
var commandEnvName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func commandEnvironment(names []string) (map[string]string, error) {
	environment := make(map[string]string, len(names))
	for _, name := range names {
		if !commandEnvName.MatchString(name) {
			return nil, fmt.Errorf("%w: invalid command_environment name %q", errUtils.ErrPluginInvalidConfig, name)
		}
		if value, ok := os.LookupEnv(name); ok {
			environment[name] = value
		}
	}
	return environment, nil
}

func commandProcessEnvironment(request any, granted map[string]string) ([]string, error) {
	if request == nil {
		return nil, nil
	}
	names, ok := request.([]any)
	if !ok {
		return nil, fmt.Errorf("%w: process_environment must be a list of variable names", errUtils.ErrPluginInvalidConfig)
	}
	var values []string
	for _, raw := range names {
		name, ok := raw.(string)
		if !ok || !commandEnvName.MatchString(name) {
			return nil, fmt.Errorf("%w: invalid process_environment name", errUtils.ErrPluginInvalidConfig)
		}
		if value, allowed := granted[name]; allowed {
			values = append(values, name+"="+value)
		}
	}
	return values, nil
}
