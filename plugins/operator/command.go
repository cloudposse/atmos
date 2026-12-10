package main

import (
	"maps"
	"os/user"
	"path/filepath"
	"slices"
	"time"

	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"

	"github.com/spf13/cobra"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/controller-runtime/pkg/client"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/operator"
)

type (
	operatorAction         func(*cobra.Command, []string, operator.Cluster) error
	operatorCommandFactory func(string, string, cobra.PositionalArgs, operatorAction) *cobra.Command
)

func operatorCommand(directory string, environment map[string]string) *cobra.Command {
	var namespace, kubeconfig, kubeContext, image string
	var previewOptions operator.PreviewOptions
	var diff, upgrade bool
	group := &cobra.Command{Use: "operator", Short: "Manage Atmos components on Kubernetes"}
	group.PersistentFlags().StringVarP(&namespace, "namespace", "n", "", "Kubernetes namespace")
	group.PersistentFlags().StringVar(&kubeconfig, "kubeconfig", "", "Kubeconfig file")
	group.PersistentFlags().StringVar(&kubeContext, "context", "", "Kubeconfig context")
	add := func(use, short string, args cobra.PositionalArgs, run operatorAction) *cobra.Command {
		cmd := &cobra.Command{Use: use, Short: short, Args: args, RunE: func(cmd *cobra.Command, args []string) error {
			c, err := operatorCluster(directory, namespace, kubeconfig, kubeContext, environment)
			if err != nil {
				if cmd.Name() == "install" && diff {
					return errUtils.WithExitCode(err, 2)
				}
				return err
			}
			return run(cmd, args, c)
		}}
		group.AddCommand(cmd)
		return cmd
	}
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
	add("get [name]", "Inspect component status", cobra.MaximumNArgs(1), func(cmd *cobra.Command, args []string, c operator.Cluster) error {
		return c.List(cmd.Context(), cmd.OutOrStdout(), args)
	})
	add("delete NAME", "Delete a component and wait for finalization", cobra.ExactArgs(1), func(cmd *cobra.Command, args []string, c operator.Cluster) error {
		return c.Delete(cmd.Context(), args[0])
	})
	addOperatorActions(add)
	preview := add("branch-plan REPOSITORY REVISION STACK COMPONENT", "Plan a PR revision and store its review receipt", cobra.ExactArgs(4), func(cmd *cobra.Command, args []string, c operator.Cluster) error {
		previewOptions.SummaryFile = callerPath(directory, previewOptions.SummaryFile)
		return c.PreviewComponent(cmd.Context(), cmd.OutOrStdout(), args, previewOptions)
	})
	preview.Flags().StringVar(&previewOptions.SummaryFile, "summary-file", environment["GITHUB_STEP_SUMMARY"], "Write the Markdown plan to this file (defaults to GITHUB_STEP_SUMMARY)")
	preview.Flags().StringVar(&previewOptions.Kind, "kind", "terraform", "Atmos component kind to preview")
	preview.Flags().StringVar(&previewOptions.ServiceAccount, "service-account", "atmos-planner", "Planner service account")
	return group
}

func addOperatorActions(add operatorCommandFactory) {
	var targetStack bool
	var plan string
	for _, verb := range []string{"approve", "suspend", "resume", "reconcile", "plan"} {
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
			case "plan":
				spec["approvePlan"] = ""
				fallthrough
			case "reconcile":
				spec["reconcileRequest"] = time.Now().UTC().Format(time.RFC3339Nano)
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

func operatorCluster(directory, namespace, kubeconfig, kubeContext string, environment map[string]string) (operator.Cluster, error) {
	rules := loadingRules(directory, kubeconfig, environment["KUBECONFIG"])
	cfg := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(rules, &clientcmd.ConfigOverrides{CurrentContext: kubeContext})
	rc, err := cfg.ClientConfig()
	if err != nil {
		return operator.Cluster{}, err
	}
	if namespace == "" {
		namespace, _, err = cfg.Namespace()
		if err != nil {
			return operator.Cluster{}, err
		}
	}
	if rc.ExecProvider != nil {
		// Kubeconfig-specified env overrides the caller, as in client-go.
		var granted []clientcmdapi.ExecEnvVar
		for _, name := range slices.Sorted(maps.Keys(environment)) {
			if name != "GITHUB_STEP_SUMMARY" {
				granted = append(granted, clientcmdapi.ExecEnvVar{Name: name, Value: environment[name]})
			}
		}
		rc.ExecProvider.Env = append(granted, rc.ExecProvider.Env...)
	}
	c, err := client.New(rc, client.Options{})
	return operator.Cluster{Client: c, Config: rc, Namespace: namespace}, err
}

// callerPath resolves a user-supplied path relative to the invoking project.
func callerPath(directory, path string) string {
	if directory == "" || path == "" || filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(directory, path)
}
