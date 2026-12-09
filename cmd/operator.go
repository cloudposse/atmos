package cmd

import (
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/controller-runtime/pkg/client"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/operator"
	"github.com/cloudposse/atmos/pkg/version"
)

type (
	operatorAction         func(*cobra.Command, []string, operator.Cluster) error
	operatorCommandFactory func(string, string, cobra.PositionalArgs, operatorAction) *cobra.Command
)

func init() {
	var namespace, kubeconfig, kubeContext, image string
	var previewOptions operator.PreviewOptions
	var diff, upgrade bool
	tag := strings.TrimPrefix(version.Version, "v")
	if tag == "test" || tag == "" {
		tag = "operator-dev"
	}
	group := &cobra.Command{Use: "operator", Short: "Manage Atmos components on Kubernetes"}
	group.PersistentFlags().StringVarP(&namespace, "namespace", "n", "", "Kubernetes namespace")
	group.PersistentFlags().StringVar(&kubeconfig, "kubeconfig", "", "Kubeconfig file")
	group.PersistentFlags().StringVar(&kubeContext, "context", "", "Kubeconfig context")
	add := func(use, short string, args cobra.PositionalArgs, run operatorAction) *cobra.Command {
		cmd := &cobra.Command{Use: use, Short: short, Args: args, RunE: func(cmd *cobra.Command, args []string) error {
			c, err := operatorCluster(namespace, kubeconfig, kubeContext)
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
	install.Flags().StringVar(&image, "image", "ghcr.io/cloudposse/atmos:"+tag, "Atmos image containing this operator release")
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
		return c.PreviewComponent(cmd.Context(), cmd.OutOrStdout(), args, previewOptions)
	})
	preview.Flags().StringVar(&previewOptions.Kind, "kind", "terraform", "Atmos component kind to preview")
	preview.Flags().StringVar(&previewOptions.ServiceAccount, "service-account", "atmos-planner", "Planner service account")
	addOperatorRuntime(group)
	RootCmd.AddCommand(group)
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

func addOperatorRuntime(group *cobra.Command) {
	group.AddCommand(&cobra.Command{Use: "serve", Hidden: true, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		cfg, err := rest.InClusterConfig()
		if err != nil {
			return err
		}
		ctx, cancel := signal.NotifyContext(cmd.Context(), syscall.SIGTERM, os.Interrupt)
		defer cancel()
		env := viper.New()
		env.AutomaticEnv()
		return operator.Serve(ctx, cfg, env.GetString("POD_NAMESPACE"), env.GetString("ATMOS_OPERATOR_IMAGE"))
	}}, &cobra.Command{Use: "run", Hidden: true, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		cfg, err := rest.InClusterConfig()
		if err != nil {
			return err
		}
		c, err := client.New(cfg, client.Options{})
		if err != nil {
			return err
		}
		ns, err := os.ReadFile("/var/run/secrets/kubernetes.io/serviceaccount/namespace")
		if err != nil {
			return err
		}
		return operator.Run(cmd.Context(), c, strings.TrimSpace(string(ns)))
	}})
}

func operatorCluster(namespace, kubeconfig, kubeContext string) (operator.Cluster, error) {
	rules := clientcmd.NewDefaultClientConfigLoadingRules()
	rules.ExplicitPath = kubeconfig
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
	c, err := client.New(rc, client.Options{})
	return operator.Cluster{Client: c, Config: rc, Namespace: namespace}, err
}
