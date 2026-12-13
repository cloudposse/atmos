package bootstrap

import (
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/term"
	"google.golang.org/protobuf/types/known/structpb"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/api"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/flags"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/plugin/bridge"
	pluginconfig "github.com/cloudposse/atmos/pkg/plugin/config"
	"github.com/cloudposse/atmos/pkg/plugin/extension"
	pluginv1 "github.com/cloudposse/atmos/pkg/plugin/proto/atmos/plugin/v1"
	"github.com/cloudposse/atmos/pkg/plugin/runtime/native"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/signals"
	"github.com/cloudposse/atmos/pkg/viperguard"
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
	alias, err = instanceAlias(ctx, atmos, alias, &activation, arguments)
	if err != nil {
		return err
	}
	declaration := atmos.Plugins.Packages[alias]
	settings, err := commandSettings(declaration.Config, activation.Metadata, viperguard.GetString("identity"))
	if err != nil {
		return err
	}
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
	// Pass the effective profile selection (including --profile) when the project
	// grants this variable to a native command's credential helper.
	if len(atmos.ActiveProfiles) > 0 && slices.Contains(declaration.CommandEnvironment, "ATMOS_PROFILE") {
		environment["ATMOS_PROFILE"] = strings.Join(atmos.ActiveProfiles, ",")
	}
	// Some native libraries read process settings before Commands.Run. Forward only
	// names requested by this export AND granted by the consumer.
	processEnv, err := commandProcessEnvironment(activation.Metadata["process_environment"], environment)
	if err != nil {
		return err
	}
	interactive, restore, err := commandTerminal(activation.Metadata, arguments)
	if err != nil {
		return err
	}
	defer restore()
	handle, err := native.Start(ctx, activation.Executable, native.WithForegroundTerminal(interactive), native.WithEnvironment(processEnv), native.WithDirectory(activation.Directory), native.WithDescription(activation.Description), native.WithCallTimeout(timeout))
	if err != nil {
		return err
	}
	defer handle.Close()
	if output.OnStart != nil {
		description, _ := activation.Metadata["description"].(string)
		output.OnStart(alias, activation.Name, description)
	}
	// Command execution receives HTTP but no auth provider's private credential namespace.
	return handle.Invoke(ctx, bridge.Invocation{Interactive: interactive, Namespace: activation.Package + ":command:" + activation.Name, HTTP: api.HTTPService{}}, func(ctx context.Context, invocation *pluginv1.Invocation) error {
		invocation.WorkingDirectory = directory
		if _, usesCallerIdentity := activation.Metadata["caller_identity_setting"].(string); usesCallerIdentity {
			// A sanitized plugin process need not inherit PATH to invoke an Atmos token helper.
			executable, err := os.Executable()
			if err != nil {
				return err
			}
			environment["ATMOS_HOST_EXECUTABLE"] = executable
		}
		invocation.Environment = environment
		return handle.Command(ctx, &pluginv1.CommandRequest{Invocation: invocation, Name: activation.Name, Arguments: arguments, Settings: values}, output.Stdout, output.Stderr)
	})
}

// An instance supplies configuration and grants. The host always starts the
// original command executable, and verifies that the instance selects the same release.
func instanceAlias(ctx context.Context, atmos *schema.AtmosConfiguration, alias string, activation *extension.Activation, args []string) (string, error) {
	flag, _ := activation.Metadata["instance_flag"].(string)
	if flag == "" {
		return alias, nil
	}
	selected, err := readInstanceFlag(args, flag, activation.Metadata)
	if err != nil {
		return "", err
	}
	if selected == "" || selected == alias {
		return alias, nil
	}
	target, ok := atmos.Plugins.Packages[selected]
	if !ok || target.Enabled != nil && !*target.Enabled {
		return "", fmt.Errorf("%w: unknown or disabled command instance %q", errUtils.ErrPluginInvalidConfig, selected)
	}
	other, err := commandSelection(ctx, atmos, selected)
	if err != nil {
		return "", err
	}
	original := atmos.Plugins.Packages[alias]
	if !sameCommandSource(&original, &target, activation, &other) {
		return "", fmt.Errorf("%w: instance %q must select the same plugin release and command as %q", errUtils.ErrPluginInvalidConfig, selected, alias)
	}
	return selected, nil
}

func sameCommandSource(original, target *schema.PluginPackage, command, other *extension.Activation) bool {
	if command.Package != other.Package || command.Name != other.Name || command.Description.GetManifestDigest() != other.Description.GetManifestDigest() {
		return false
	}
	if original.Path != "" || target.Path != "" {
		return original.Path != "" && target.Path != "" && command.Directory == other.Directory
	}
	return original.Source == target.Source && command.Executable == other.Executable
}

func consumesFlagValue(name string, inline bool, flags []any) bool {
	return !inline && slices.Contains(flags, any(name))
}

func readInstanceFlag(args []string, flag string, metadata map[string]any) (string, error) {
	var selected string
	valueFlags, _ := metadata["terminal_value_flags"].([]any)
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			break
		}
		name, value, inline := strings.Cut(arg, "=")
		if name != flag {
			if consumesFlagValue(name, inline, valueFlags) {
				i++
			}
			continue
		}
		if selected != "" {
			return "", fmt.Errorf("%w: specify %s only once", errUtils.ErrInvalidArguments, flag)
		}
		if !inline && i+1 < len(args) {
			i++
			value = args[i]
		}
		if value == "" || strings.HasPrefix(value, "-") {
			return "", fmt.Errorf("%w: %s requires a package alias", errUtils.ErrInvalidArguments, flag)
		}
		selected = value
	}
	return selected, nil
}

// A command may consume the caller's selected identity name as a configuration
// default. The native plugin does not receive the host credential store.
func commandSettings(config, metadata map[string]any, identity string) (map[string]any, error) {
	key, _ := metadata["caller_identity_setting"].(string)
	if key == "" || identity == "" {
		return config, nil
	}
	identity = cfg.NormalizeIdentityValue(identity)
	if identity == cfg.IdentityFlagSelectValue {
		return nil, fmt.Errorf("%w: select a named caller identity with --identity=NAME", errUtils.ErrInvalidArguments)
	}
	settings := maps.Clone(config)
	if identity == cfg.IdentityFlagDisabledValue {
		delete(settings, key)
		return settings, nil
	}
	if settings == nil {
		settings = map[string]any{}
	}
	settings[key] = identity
	return settings, nil
}

func commandTerminal(metadata map[string]any, arguments []string) (bool, func(), error) {
	interactive := requestsTerminal(metadata, arguments) && flags.IsInteractive() && term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
	if !interactive {
		return false, func() {}, nil
	}
	fd := int(os.Stdin.Fd())
	state, err := term.GetState(fd)
	if err != nil {
		return false, nil, err
	}
	restore := func() {
		// A fully specified command may finish without touching the terminal.
		// tcsetattr on a background job would suspend it with SIGTTOU.
		if current, err := term.GetState(fd); err == nil && *current != *state {
			_ = term.Restore(fd, state)
		}
	}
	unregister := signals.RegisterExitCleanup(restore)
	return true, func() { unregister(); restore() }, nil
}

// Only skip declared value-taking flags. A command argument named "shell" must
// never grant terminal access to an unrelated operation.
func requestsTerminal(metadata map[string]any, arguments []string) bool {
	verbs, _ := metadata["prompt_subcommands"].([]any)
	name, _ := metadata["terminal_subcommand"].(string)
	verb := terminalVerb(metadata, arguments)
	return verb != "" && (verb == name || slices.Contains(verbs, any(verb)))
}

func terminalVerb(metadata map[string]any, arguments []string) string {
	flags, _ := metadata["terminal_value_flags"].([]any)
	flags = slices.Concat(flags, []any{metadata["instance_flag"]})
	for len(arguments) > 0 {
		arg := arguments[0]
		switch arg {
		case "--interactive", "--interactive=true":
			arguments = arguments[1:]
			continue
		}
		if !strings.HasPrefix(arg, "-") {
			return arg
		}
		flag, _, inline := strings.Cut(arg, "=")
		if !slices.Contains(flags, any(flag)) {
			// Cobra accepts an attached value for a single shorthand (e.g. -nprod).
			if len(arg) > 2 && !strings.HasPrefix(arg, "--") && slices.Contains(flags, any(arg[:2])) {
				arguments = arguments[1:]
				continue
			}
			return ""
		}
		arguments = arguments[1:]
		if !inline {
			if len(arguments) == 0 {
				return ""
			}
			arguments = arguments[1:]
		}
	}
	return ""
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
