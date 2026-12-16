package cloudformation

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"al.essio.dev/pkg/shellescape"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"

	"github.com/cloudposse/atmos/cmd/internal"
	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/ci"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/filelock"
	"github.com/cloudposse/atmos/pkg/filesystem"
	"github.com/cloudposse/atmos/pkg/flags"
	"github.com/cloudposse/atmos/pkg/process"
	"github.com/cloudposse/atmos/pkg/reexec"
	"github.com/cloudposse/atmos/pkg/schema"
)

const (
	configFileMode        = 0o644
	configDirMode         = 0o755
	lockDirMode           = 0o700
	runtimeBasePathSource = "runtime"
)

const starterConfig = `base_path: ./
components:
  aws/cloudformation:
    base_path: .
stacks:
  base_path: stacks
  included_paths:
    - "*.yaml"
`

var (
	awsName      = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]{0,127}$`)
	manifestName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)
)

func newInitCommand() *cobra.Command {
	var names []string
	var apply bool
	cmd := &cobra.Command{
		Use: "init [template]", Short: "Choose a CloudFormation template and register one or more AWS stacks", Args: cobra.MaximumNArgs(1),
		Example: "  atmos aws cfn init\n  atmos aws cfn init templates/queue.yaml -s dev --name orders-blue --name orders-green",
	}
	flags.NewStandardParser(
		flags.WithIdentityFlag(),
		flags.WithBoolFlag("ci", "", false, "Use noninteractive CI mode."),
	).RegisterFlags(cmd)
	cmd.Flags().StringArrayVar(&names, "name", nil, "AWS stack and component name (repeatable, defaults to the template filename stem)")
	cmd.Flags().BoolVar(&apply, "apply", false, "Preview and interactively apply each requested component after initialization")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		info := buildConfigAndStacksInfo(cmd)
		interactive := flags.IsInteractive() && !ci.ModeEnabled(cmd)
		path, err := selectInitTemplate(cmd, args, interactive)
		if err != nil {
			return err
		}
		source, err := initDeployment(cmd, path, names, &info, interactive)
		if err != nil {
			return err
		}
		return initializeTemplate(cmd, source, &info, apply, interactive)
	}
	internal.RegisterCommandMetadata(cmd, internal.WithDocumentationURL("https://atmos.tools/cli/commands/aws/cloudformation/init"))
	return cmd
}

func initializeTemplate(cmd *cobra.Command, source templateSource, info *schema.ConfigAndStacksInfo, apply, interactive bool) error {
	config, fresh, err := initTemplateConfig(info)
	if err != nil {
		return err
	}
	register := func() error { return registerTemplate(cmd, config, fresh, info, source) }
	if info.DryRun {
		return register()
	}
	if err := withInitLock(cmd, config, register); err != nil {
		return err
	}
	if !apply {
		return nil
	}
	projectFlags := initProjectFlags(config, fresh)
	if !interactive {
		return savedApplyHelp(cmd, info.Stack, source.names, projectFlags...)
	}
	return applyInitialized(cmd, info.Stack, source.names, projectFlags...)
}

func initProjectFlags(config *schema.AtmosConfiguration, fresh bool) []string {
	if !fresh || config.BasePathSource != runtimeBasePathSource {
		return nil
	}
	// --base-path controls data paths, but does not select atmos.yaml.
	// Quote this single filename for the global string-slice flag's CSV parser.
	file := filepath.Join(config.BasePathAbsolute, "atmos.yaml")
	return []string{`--config="` + strings.ReplaceAll(file, `"`, `""`) + `"`}
}

func applyInitialized(cmd *cobra.Command, stackName string, names []string, projectFlags ...string) error {
	// Start apply with fresh project discovery. The current process may already
	// have cached both the old project configuration and the old stack inventory.
	binary, err := os.Executable()
	if err != nil {
		return fmt.Errorf(errUtils.ErrWrapFormat, errUtils.ErrResolveExecutablePath, err)
	}
	forwarded := append(initApplyFlags(cmd, false), projectFlags...)
	env := reexec.FilterChdirEnv(os.Environ())
	for _, name := range names {
		args := append([]string{"aws", "cfn", "apply", name, "-s", stackName}, forwarded...)
		result := process.NewDefaultRunner().Run(cmd.Context(), process.TaskSpec{
			Command: binary, Args: args, Env: env, Streams: process.Streams{Stdin: cmd.InOrStdin(), Stdout: cmd.OutOrStdout(), Stderr: cmd.ErrOrStderr()},
		})
		if err := result.Err; err != nil {
			return fmt.Errorf("apply %s: %w", name, err)
		}
	}
	return nil
}

// A printed command runs from the caller's original directory. The child already
// inherited the changed working directory and can forward other runtime options.
func initApplyFlags(cmd *cobra.Command, standalone bool) []string {
	forwarded := []string{}
	cmd.Flags().Visit(func(f *pflag.Flag) {
		switch f.Name {
		case "apply", "name", "stack":
			return
		case "chdir":
			if !standalone {
				return
			}
		case "base-path", "config", "config-path", "profile", "identity":
		// Keep project and identity selection in printed deployment commands.
		default:
			if standalone {
				return
			}
		}
		if f.Value.Type() == "stringSlice" {
			// pflag renders slices as bracketed CSV. Keep the CSV quoting so a
			// config path containing a comma round-trips as one value.
			csv := strings.TrimSuffix(strings.TrimPrefix(f.Value.String(), "["), "]")
			forwarded = append(forwarded, "--"+f.Name+"="+csv)
			return
		}
		if values, ok := f.Value.(pflag.SliceValue); ok {
			for _, value := range values.GetSlice() {
				forwarded = append(forwarded, "--"+f.Name+"="+value)
			}
			return
		}
		forwarded = append(forwarded, "--"+f.Name+"="+f.Value.String())
	})
	return forwarded
}

func savedApplyHelp(cmd *cobra.Command, stackName string, names []string, projectFlags ...string) error {
	reason := errUtils.Build(errUtils.ErrInteractiveModeNotAvailable).
		WithExplanationf("Saved %s in Atmos stack %s. Deployment requires explicit approval. Run the following commands to deploy.", strings.Join(names, ", "), stackName)
	options := append([]string{"--auto-approve"}, initApplyFlags(cmd, true)...)
	options = append(options, projectFlags...)
	for _, name := range names {
		reason.WithHint(formatApplyCommand(stackName, name, options))
	}
	return reason.Err()
}

func formatApplyCommand(stackName, name string, options []string) string {
	args := []string{"atmos", "aws", "cfn", "apply", name, "-s", stackName}
	return shellescape.QuoteCommand(append(args, options...))
}

func initNames(path string, names []string) ([]string, error) {
	if len(names) == 0 {
		base := filepath.Base(path)
		names = []string{strings.TrimSuffix(base, filepath.Ext(base))}
	}
	distinct := make([]string, 0, len(names))
	for _, name := range names {
		if !awsName.MatchString(name) {
			return nil, fmt.Errorf("%w: invalid AWS stack name %q: use --name with a letter followed by up to 127 letters, digits or hyphens", errUtils.ErrInvalidFlagValue, name)
		}
		if !slices.Contains(distinct, name) {
			distinct = append(distinct, name)
		}
	}
	return distinct, nil
}

func templatePath(template string) (string, error) {
	path, err := filepath.Abs(template)
	if err != nil {
		return "", fmt.Errorf(errUtils.ErrWrapFormat, errUtils.ErrPathResolution, err)
	}
	stat, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf(errUtils.ErrWrapFormat, errUtils.ErrStatFile, err)
	}
	if !stat.Mode().IsRegular() {
		return "", fmt.Errorf("%w: template must be a regular file: %s", errUtils.ErrInvalidFlagValue, template)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf(errUtils.ErrWrapFormat, errUtils.ErrReadFile, err)
	}
	if err := validateTemplateShape(data); err != nil {
		return "", fmt.Errorf("%s: %w", template, err)
	}
	return path, nil
}

func initTemplateConfig(info *schema.ConfigAndStacksInfo) (*schema.AtmosConfiguration, bool, error) {
	config, err := cfg.InitCliConfig(*info, false)
	if err != nil {
		return nil, false, err
	}
	fresh := len(cfg.LoadedConfigFiles()) == 0
	if fresh {
		if err := configureStarterPaths(&config); err != nil {
			return nil, false, err
		}
	}
	return &config, fresh, nil
}

func configureStarterPaths(config *schema.AtmosConfiguration) error {
	root := config.BasePathAbsolute
	if config.BasePathSource != runtimeBasePathSource {
		wd, err := os.Getwd()
		if err != nil {
			return fmt.Errorf(errUtils.ErrWrapFormat, errUtils.ErrWorkingDirAccessFailed, err)
		}
		root = wd
	}
	env := viper.New()
	env.AutomaticEnv()
	// The starter uses standalone manifests instead of the organization-layout defaults.
	if env.GetString("ATMOS_STACKS_INCLUDED_PATHS") == "" {
		config.Stacks.IncludedPaths = []string{"*.yaml"}
	}
	if env.GetString("ATMOS_STACKS_EXCLUDED_PATHS") == "" {
		config.Stacks.ExcludedPaths = nil
	}
	config.Stacks.NamePattern = env.GetString("ATMOS_STACKS_NAME_PATTERN")
	config.BasePath = root
	if err := cfg.AtmosConfigAbsolutePaths(config); err != nil {
		return err
	}
	config.CloudFormationDirAbsolutePath = root
	return nil
}

func withInitLock(cmd *cobra.Command, config *schema.AtmosConfiguration, register func() error) error {
	cacheDir, err := os.UserCacheDir()
	if err != nil {
		return fmt.Errorf(errUtils.ErrWrapFormat, errUtils.ErrCacheDir, err)
	}
	lockDir := filepath.Join(cacheDir, "atmos", "locks")
	if err := os.MkdirAll(lockDir, lockDirMode); err != nil {
		return fmt.Errorf(errUtils.ErrWrapFormat, errUtils.ErrCreateDirectory, err)
	}
	stackDir, err := filesystem.CanonicalPath(config.StacksBaseAbsolutePath)
	if err != nil {
		return fmt.Errorf(errUtils.ErrWrapFormat, errUtils.ErrPathResolution, err)
	}
	lock := filelock.New(filepath.Join(lockDir, fmt.Sprintf("cfn-init-%x.lock", sha256.Sum256([]byte(stackDir)))))
	if err := lock.WithExclusive(cmd.Context(), register); err != nil {
		return err
	}
	return nil
}
