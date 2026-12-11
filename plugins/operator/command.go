package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	gogit "github.com/go-git/go-git/v5"
	"github.com/spf13/cobra"
	"golang.org/x/term"
	core "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes/scheme"
	typedcore "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
	"k8s.io/client-go/tools/remotecommand"
	utilexec "k8s.io/client-go/util/exec"
	"sigs.k8s.io/controller-runtime/pkg/client"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/operator"
	"github.com/cloudposse/atmos/pkg/perf"
)

type (
	operatorAction         func(*cobra.Command, []string, operator.Cluster) error
	operatorCommandFactory func(string, string, cobra.PositionalArgs, operatorAction) *cobra.Command
)

func operatorCommands(directory string, environment map[string]string, interactive bool, connect func(string, *operatorSettings, map[string]string) (operator.Cluster, error), settings *operatorSettings) *cobra.Command {
	var image string
	var allowPrompt bool
	var previewOptions operator.PreviewOptions
	var planFormat string
	var statusOnly bool
	var diff, upgrade bool
	group := &cobra.Command{Use: "operator", Short: "Manage Atmos components on Kubernetes"}
	group.PersistentFlags().String("instance", "", "Use a sibling package alias configured for the same Atmos operator plugin")
	group.PersistentFlags().StringVarP(&settings.namespace, "namespace", "n", settings.namespace, "Kubernetes namespace (defaults to operator config or kube context)")
	group.PersistentFlags().StringVar(&settings.kubeconfig, "kubeconfig", settings.kubeconfig, "Kubeconfig file")
	group.PersistentFlags().StringVar(&settings.context, "context", settings.context, "Kubeconfig context")
	group.PersistentFlags().StringVar(&settings.identity, "identity", settings.identity, "Atmos caller identity for the kubeconfig token command")
	group.PersistentFlags().BoolVar(&allowPrompt, "interactive", true, "Prompt for missing required inputs on an interactive terminal")
	build := commandBuilder{group: group, cluster: func() (operator.Cluster, error) { return connect(directory, settings, environment) }, prompt: func() bool { return interactive && allowPrompt }, diff: &diff}
	add := build.add
	install := add("install", "Install the operator or report its installed version", cobra.NoArgs, func(cmd *cobra.Command, _ []string, c operator.Cluster) error {
		changed, err := c.Install(cmd.Context(), cmd.OutOrStdout(), image, upgrade, diff)
		if err != nil && diff {
			return errUtils.WithExitCode(err, 2)
		}
		if changed {
			return errUtils.ExitCodeError{Code: 1, Silent: true}
		}
		return err
	})
	install.Flags().StringVar(&image, "image", operator.Image, "Atmos image containing this operator release")
	install.Flags().BoolVar(&diff, "diff", false, "Preview manifest changes (exit 0 for a match, 1 for differences)")
	install.Flags().BoolVar(&upgrade, "upgrade", false, "Upgrade an existing installation")
	add("uninstall", "Remove the namespace controller and its installation resources", cobra.NoArgs, func(cmd *cobra.Command, _ []string, c operator.Cluster) error { return c.Uninstall(cmd.Context()) })
	get := add("get [name]", "Inspect component status", cobra.MaximumNArgs(1), func(cmd *cobra.Command, args []string, c operator.Cluster) error {
		if statusOnly {
			return c.ListStatus(cmd.Context(), cmd.OutOrStdout(), args)
		}
		return c.List(cmd.Context(), cmd.OutOrStdout(), args)
	})
	get.Flags().BoolVar(&statusOnly, "status", false, "Show component status without revision and plan identifiers")
	add("delete NAME", "Delete a component and wait for finalization", cobra.ExactArgs(1), func(cmd *cobra.Command, args []string, c operator.Cluster) error {
		return c.Delete(cmd.Context(), args[0])
	})
	addOperatorActions(add)
	add("reconcile NAME", "Request a fresh run using the component's current approval policy", cobra.ExactArgs(1), func(cmd *cobra.Command, args []string, c operator.Cluster) error {
		return c.Change(cmd.Context(), args[0], map[string]any{"reconcileRequest": time.Now().UTC().Format(time.RFC3339Nano)})
	})
	preview := add("plan NAME | REPOSITORY REVISION STACK COMPONENT", "Plan a registered component or preview an exact Git commit", planArgs, func(cmd *cobra.Command, args []string, c operator.Cluster) error {
		if len(args) == 1 {
			return c.Change(cmd.Context(), args[0], map[string]any{"approvePlan": "", "reconcileRequest": time.Now().UTC().Format(time.RFC3339Nano)})
		}
		human, err := humanPreview(planFormat, interactive || args[1] == "HEAD")
		if err != nil {
			return err
		}
		revision, err := previewRevision(directory, args[1])
		if err != nil {
			return err
		}
		args = slices.Clone(args)
		args[1] = revision
		opts := previewOptions
		opts.Human = human
		opts.SummaryFile = callerPath(directory, opts.SummaryFile)
		return c.PreviewComponent(cmd.Context(), cmd.OutOrStdout(), args, opts)
	})
	preview.Long = "With NAME, clear the registered component's approval and request a plan. With REPOSITORY REVISION STACK COMPONENT, run an isolated plan-only preview of a full commit SHA or HEAD from the caller checkout and store its review receipt in the selected namespace. On an interactive terminal, choose a plan form and supply its missing inputs."
	preview.Example = "  atmos operator plan message -n payments\n  atmos operator plan source HEAD prod message"
	preview.Flags().StringVar(&previewOptions.SummaryFile, "summary-file", environment["GITHUB_STEP_SUMMARY"], "Write the Markdown plan to this file (defaults to GITHUB_STEP_SUMMARY)")
	preview.Flags().StringVar(&planFormat, "format", "auto", "Revision preview output: human, id, or auto (human for HEAD or interactive input)")
	preview.Flags().StringVar(&previewOptions.Kind, "kind", "terraform", "Atmos component kind to preview")
	preview.Flags().StringVar(&previewOptions.ServiceAccount, "service-account", settings.planner(), "Planner service account")
	addRunnerCommands(add, interactive)
	return group
}

func humanPreview(format string, humanDefault bool) (bool, error) {
	switch format {
	case "auto":
		return humanDefault, nil
	case "human":
		return true, nil
	case "id":
		return false, nil
	default:
		return false, fmt.Errorf("%w: plan format must be auto, human, or id", errUtils.ErrInvalidArguments)
	}
}

func previewRevision(directory, revision string) (string, error) {
	if revision != "HEAD" {
		return revision, nil
	}
	repo, err := gogit.PlainOpenWithOptions(directory, &gogit.PlainOpenOptions{DetectDotGit: true, EnableDotGitCommonDir: true})
	if err != nil {
		return "", fmt.Errorf("open caller checkout to resolve HEAD: %w", err)
	}
	head, err := repo.Head()
	if err != nil {
		return "", fmt.Errorf("resolve HEAD in caller checkout: %w", err)
	}
	return head.Hash().String(), nil
}

type commandBuilder struct {
	group   *cobra.Command
	cluster func() (operator.Cluster, error)
	prompt  func() bool
	diff    *bool
}

func (builder commandBuilder) shouldPrompt(cmd *cobra.Command, args []string) bool {
	return builder.prompt() && missingInputs(cmd, args)
}

func (builder commandBuilder) add(use, short string, args cobra.PositionalArgs, run operatorAction) *cobra.Command {
	cmd := &cobra.Command{Use: use, Short: short, Args: func(cmd *cobra.Command, supplied []string) error {
		if builder.shouldPrompt(cmd, supplied) {
			return nil
		}
		return args(cmd, supplied)
	}, RunE: func(cmd *cobra.Command, args []string) error {
		c, err := builder.cluster()
		if err != nil {
			if cmd.Name() == "install" && *builder.diff {
				return errUtils.WithExitCode(err, 2)
			}
			return err
		}
		if builder.shouldPrompt(cmd, args) {
			resolved, err := completeInputs(cmd, args, c, terminalPrompt)
			if err != nil {
				return err
			}
			args = resolved
		}
		return run(cmd, args, c)
	}}
	if canComplete(cmd.Name()) {
		cmd.Long = short + ". On an interactive terminal, Atmos prompts for missing required arguments in the selected context and namespace."
		cmd.ValidArgsFunction = func(cmd *cobra.Command, args []string, prefix string) ([]string, cobra.ShellCompDirective) {
			c, err := builder.cluster()
			if err != nil {
				return nil, cobra.ShellCompDirectiveError
			}
			return targetCompletion(cmd, args, prefix, c)
		}
	}
	builder.group.AddCommand(cmd)
	return cmd
}

func planArgs(cmd *cobra.Command, args []string) error {
	switch len(args) {
	case 4:
		return nil
	case 1:
		for _, flag := range []string{"kind", "summary-file", "service-account", "format"} {
			if cmd.Flags().Changed(flag) {
				return fmt.Errorf("%w: --%s requires REPOSITORY REVISION STACK COMPONENT", errUtils.ErrInvalidArguments, flag)
			}
		}
		return nil
	default:
		return fmt.Errorf("%w: supply NAME or REPOSITORY REVISION STACK COMPONENT", errUtils.ErrInvalidArguments)
	}
}

func addOperatorActions(add operatorCommandFactory) {
	var targetStack bool
	var plan string
	for _, verb := range []string{"approve", "suspend", "resume"} {
		cmd := add(verb+" NAME", "Update component reconciliation", cobra.ExactArgs(1), func(cmd *cobra.Command, args []string, c operator.Cluster) error {
			spec := map[string]any{}
			switch cmd.Name() {
			case "approve":
				return c.Approve(cmd.Context(), args[0], plan)
			case "suspend", "resume":
				if targetStack {
					return c.SuspendStack(cmd.Context(), args[0], cmd.Name() == "suspend")
				}
				spec["suspend"] = cmd.Name() == "suspend"
			}
			return c.Change(cmd.Context(), args[0], spec)
		})
		if verb == "suspend" || verb == "resume" {
			cmd.Flags().BoolVar(&targetStack, "stack", false, "Target an AtmosStack by Kubernetes object name")
		}
		if verb == "approve" {
			cmd.Flags().StringVar(&plan, "plan", "", "Reviewed plan ID (defaults to the current pending plan)")
		}
	}
}

func loadingRules(directory, kubeconfig, pathList string) *clientcmd.ClientConfigLoadingRules {
	rules := clientcmd.NewDefaultClientConfigLoadingRules()
	rules.ExplicitPath = callerPath(directory, kubeconfig)
	if pathList != "" {
		rules.Precedence = nil
		rules.WarnIfAllMissing = true
		for _, path := range filepath.SplitList(pathList) {
			resolved := callerPath(directory, path)
			if resolved != "" && !slices.Contains(rules.Precedence, resolved) {
				rules.Precedence = append(rules.Precedence, resolved)
			}
		}
	} else if !filepath.IsAbs(clientcmd.RecommendedHomeFile) {
		// Native plugins start without HOME unless explicitly granted. Preserve the
		// conventional kubeconfig for the account running Atmos.
		if account, err := user.Current(); err == nil && filepath.IsAbs(account.HomeDir) {
			rules.Precedence = []string{filepath.Join(account.HomeDir, clientcmd.RecommendedHomeDir, clientcmd.RecommendedFileName)}
		}
	}
	return rules
}

func operatorCluster(directory string, settings *operatorSettings, environment map[string]string) (operator.Cluster, error) {
	rules := loadingRules(directory, settings.kubeconfig, environment["KUBECONFIG"])
	cfg := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(rules, &clientcmd.ConfigOverrides{CurrentContext: settings.context})
	if settings.kubeconfig != "" || environment["KUBECONFIG"] != "" {
		raw, err := cfg.RawConfig()
		if err != nil {
			return operator.Cluster{}, err
		}
		if clientcmdapi.IsConfigEmpty(&raw) {
			return operator.Cluster{}, clientcmd.ErrEmptyConfig
		}
	}
	rc, err := cfg.ClientConfig()
	if err != nil {
		return operator.Cluster{}, err
	}
	namespace := settings.namespace
	if namespace == "" {
		namespace, _, err = cfg.Namespace()
		if err != nil {
			return operator.Cluster{}, err
		}
	}
	if err := configureCredentialHelper(rc, settings.identity, directory, environment); err != nil {
		return operator.Cluster{}, err
	}
	c, err := client.New(rc, client.Options{})
	return operator.Cluster{Client: c, Config: rc, Namespace: namespace}, err
}

func configureCredentialHelper(rc *rest.Config, identity, directory string, environment map[string]string) error {
	if rc.ExecProvider != nil {
		// Kubeconfig-specified env overrides the caller, as in client-go.
		var granted []clientcmdapi.ExecEnvVar
		for _, name := range slices.Sorted(maps.Keys(environment)) {
			if name != "GITHUB_STEP_SUMMARY" && name != "ATMOS_HOST_EXECUTABLE" {
				granted = append(granted, clientcmdapi.ExecEnvVar{Name: name, Value: environment[name]})
			}
		}
		rc.ExecProvider.Env = append(granted, rc.ExecProvider.Env...)
	}
	if identity != "" {
		if err := bindCallerIdentity(rc, identity, directory, environment["ATMOS_PROFILE"]); err != nil {
			return err
		}
		if host := environment["ATMOS_HOST_EXECUTABLE"]; rc.ExecProvider.Command == "atmos" && filepath.IsAbs(host) {
			rc.ExecProvider.Command = host
		}
	}
	return nil
}

// callerPath resolves a user-supplied path relative to the invoking project.
func callerPath(directory, path string) string {
	if directory == "" || path == "" || filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(directory, path)
}

// reconciliationEvents receives complete prefixed lines from podlogs.Stream.
type reconciliationEvents struct{ out io.Writer }

func (w reconciliationEvents) Write(line []byte) (int, error) {
	prefix, data, ok := bytes.Cut(line, []byte("] "))
	if ok {
		var event struct{ Msg, Kind, Name, Reason string }
		if json.Unmarshal(data, &event) == nil && event.Msg == "Reconciled" {
			if _, err := fmt.Fprintf(w.out, "%s] %s/%s  %s\n", prefix, event.Kind, event.Name, event.Reason); err != nil {
				return 0, err
			}
		}
	}
	return len(line), nil
}

func addRunnerCommands(add operatorCommandFactory, interactive bool) {
	var tail int64
	var follow, events bool
	logArgs := cobra.MatchAll(cobra.NoArgs, func(_ *cobra.Command, _ []string) error {
		if tail < 0 {
			return fmt.Errorf("%w: --tail must be nonnegative", errUtils.ErrInvalidArguments)
		}
		return nil
	})
	logs := add("logs", "Read logs from the Atmos operator controller in the selected namespace", logArgs, func(cmd *cobra.Command, args []string, c operator.Cluster) error {
		var lines *int64
		if cmd.Flags().Changed("tail") {
			lines = &tail
		}
		out := cmd.OutOrStdout()
		if events {
			out = reconciliationEvents{out: out}
		}
		return c.Logs(cmd.Context(), lines, follow, out)
	})
	logs.Flags().BoolVar(&events, "events", false, "Show the source, target and outcome of controller reconciliation events")
	logs.Flags().Int64Var(&tail, "tail", 0, "Read the last N lines (omit to read all)")
	logs.Flags().BoolVarP(&follow, "follow", "f", false, "Follow controller Pods across Deployment rollouts until canceled")

	execCmd := add("exec TARGET -- COMMAND [ARGS...]", "Execute a command in the live runner", func(cmd *cobra.Command, args []string) error {
		if cmd.ArgsLenAtDash() != 1 || len(args) < 2 {
			return fmt.Errorf("%w: exec requires TARGET -- COMMAND [ARGS...]", errUtils.ErrInvalidArguments)
		}
		return nil
	}, executeRunner(false))
	shell := add("shell TARGET", "Open an interactive /bin/sh in the live runner", cobra.ExactArgs(1), executeRunner(interactive))
	for _, cmd := range []*cobra.Command{execCmd, shell} {
		cmd.Flags().String("run", "", "Select a runner by Pod name")
	}
}

// runnerExec passes argv directly to the runner using the caller's pods/exec authorization.
func runnerExec(ctx context.Context, c operator.Cluster, p *core.Pod, argv []string, streams remotecommand.StreamOptions) error {
	if p.Status.Phase != core.PodRunning {
		return fmt.Errorf("%w: run %s is %s; exec requires a live runner", errUtils.ErrInvalidArguments, p.Name, p.Status.Phase)
	}
	k, err := typedcore.NewForConfig(c.Config)
	if err != nil {
		return err
	}
	request := k.RESTClient().Post().Namespace(c.Namespace).Resource("pods").Name(p.Name).SubResource("exec").VersionedParams(&core.PodExecOptions{
		Container: "runner", Command: argv, Stdin: streams.Stdin != nil, Stdout: streams.Stdout != nil, Stderr: streams.Stderr != nil, TTY: streams.Tty,
	}, scheme.ParameterCodec)
	executor, err := remotecommand.NewSPDYExecutor(c.Config, "POST", request.URL())
	if err != nil {
		return err
	}
	return executor.StreamWithContext(ctx, streams)
}

func executeRunner(interactive bool) operatorAction {
	return func(cmd *cobra.Command, args []string, c operator.Cluster) error {
		p, err := c.Runner(cmd.Context(), args[0], cmd.Flag("run").Value.String())
		if err != nil {
			return err
		}
		fmt.Fprintf(cmd.ErrOrStderr(), "Runner %s/%s\n", p.Namespace, p.Name)
		streams := remotecommand.StreamOptions{Stdout: cmd.OutOrStdout(), Stderr: cmd.ErrOrStderr()}
		argv := args[1:]
		if p.Status.Phase != core.PodRunning {
			return fmt.Errorf("%w: run %s is %s; select a live runner with --run", errUtils.ErrInvalidArguments, p.Name, p.Status.Phase)
		}
		if cmd.Name() == "shell" {
			err = runnerShell(cmd, c, p, interactive)
		} else {
			err = runnerExec(cmd.Context(), c, p, argv, streams)
		}

		var exit utilexec.ExitError
		if errors.As(err, &exit) {
			return errUtils.WithExitCode(err, exit.ExitStatus())
		}
		return err
	}
}

func runnerShell(cmd *cobra.Command, c operator.Cluster, p *core.Pod, interactive bool) error {
	fd := int(os.Stdin.Fd())
	if !interactive || !term.IsTerminal(fd) {
		return fmt.Errorf("%w: shell requires an interactive Atmos terminal", errUtils.ErrInvalidArguments)
	}
	state, err := term.MakeRaw(fd)
	if err != nil {
		return err
	}
	defer func() { _ = term.Restore(fd, state) }()
	ctx, cancel := context.WithCancel(cmd.Context())
	defer cancel()
	display := os.Stdin
	if runtime.GOOS == "windows" {
		console, err := os.Open("CONOUT$")
		if err != nil {
			return err
		}
		defer console.Close()
		display = console
	}
	sizes := terminalSizes{ctx: ctx, fd: int(display.Fd())}
	err = runnerExec(ctx, c, p, []string{"/bin/sh"}, remotecommand.StreamOptions{Stdin: os.Stdin, Stdout: cmd.OutOrStdout(), Tty: true, TerminalSizeQueue: &sizes})
	if err != nil && strings.Contains(err.Error(), "/bin/sh") && (strings.Contains(err.Error(), "not found") || strings.Contains(err.Error(), "no such file")) {
		return fmt.Errorf("runner image has no /bin/sh; use operator exec TARGET -- COMMAND: %w", err)
	}
	return err
}

// terminalSizes reports the initial size and changes while the shell is attached.
type terminalSizes struct {
	ctx  context.Context
	fd   int
	last remotecommand.TerminalSize
}

func (s *terminalSizes) Next() *remotecommand.TerminalSize {
	defer perf.Track(nil, "operator.terminalSizes.Next")()
	for s.ctx.Err() == nil {
		width, height, err := term.GetSize(s.fd)
		if err != nil {
			return nil
		}
		if width > 0 && height > 0 && width <= math.MaxUint16 && height <= math.MaxUint16 {
			size := remotecommand.TerminalSize{Width: uint16(width), Height: uint16(height)}
			if size != s.last {
				s.last = size
				return &size
			}
		}
		select {
		case <-s.ctx.Done():
			return nil
		case <-time.After(250 * time.Millisecond):
		}
	}
	return nil
}
