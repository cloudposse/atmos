// Command atmos-operator runs the controller or one reconciliation inside Kubernetes.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/spf13/viper"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"

	// Register the component lifecycle handlers used to construct runner commands.
	_ "github.com/cloudposse/atmos/cmd/aws/cloudformation"
	_ "github.com/cloudposse/atmos/cmd/helm"
	_ "github.com/cloudposse/atmos/cmd/helmfile"
	_ "github.com/cloudposse/atmos/cmd/kubernetes"
	"github.com/cloudposse/atmos/operator/internal/controller"
)

var errUsage = errors.New("usage: atmos-operator {serve|run}")

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	err := run(ctx, os.Args[1:])
	cancel()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) != 1 || (args[0] != "serve" && args[0] != "run") {
		return errUsage
	}
	cfg, err := rest.InClusterConfig()
	if err != nil {
		return err
	}
	if args[0] == "serve" {
		env := viper.New()
		env.AutomaticEnv()
		return controller.Serve(ctx, cfg, env.GetString("POD_NAMESPACE"), env.GetString("ATMOS_OPERATOR_IMAGE"))
	}
	c, err := client.New(cfg, client.Options{})
	if err != nil {
		return err
	}
	ns, err := os.ReadFile("/var/run/secrets/kubernetes.io/serviceaccount/namespace")
	if err != nil {
		return err
	}
	return controller.Run(ctx, c, strings.TrimSpace(string(ns)))
}
