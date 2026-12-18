package backend

import (
	"context"
	"errors"
	"fmt"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/cloudposse/atmos/cmd/internal"
	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/flags"
)

var createParser *flags.StandardParser

var createCmd = &cobra.Command{
	Use:     "create [component]",
	Short:   "Provision the template-packaging backend bucket",
	Long:    `Create the S3 bucket referenced by the component's "kind: aws/s3" provision target, with secure defaults (versioning, encryption, public access blocking). If the bucket already exists, the command asks for confirmation (or proceeds with --auto-approve) and then reapplies the secure defaults, overwriting the bucket's existing encryption, versioning, public-access, and tag settings.`,
	Example: `  atmos aws cloudformation backend create vpc --stack dev`,
	// Args validator is auto-set by parser via SetPositionalArgs with prompt-aware validation.
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()
		v := viper.GetViper()
		if err := createParser.BindFlagsToViper(cmd, v); err != nil {
			return err
		}
		result, err := createParser.Parse(ctx, args)
		if err != nil {
			return err
		}

		stack := result.Stack
		if stack == "" {
			stack = getCommandFlagStack(cmd)
		}
		if stack == "" {
			stack = v.GetString("stack")
		}
		identity := flags.ParseGlobalFlags(cmd, v).Identity.Value()
		target := v.GetString("target")
		autoApprove, autoApproveProvided := getCommandFlagBool(cmd, flagAutoApprove)
		if !autoApproveProvided {
			autoApprove = v.GetBool(flagAutoApprove)
		}
		return executeCreateOrUpdate(ctx, &createOrUpdateArgs{
			Verb:        verbCreate,
			Component:   result.Component,
			Stack:       stack,
			Identity:    identity,
			Target:      target,
			AutoApprove: autoApprove,
			DryRun:      dryRunRequested(cmd, v),
		})
	},
}

func init() {
	createCmd.DisableFlagParsing = false

	argsBuilder := flags.NewPositionalArgsBuilder()
	argsBuilder.AddArg(&flags.PositionalArgSpec{
		Name:           "component",
		Description:    "aws/cloudformation component",
		Required:       true,
		TargetField:    "Component",
		CompletionFunc: componentArgCompletion,
		PromptTitle:    "Choose an aws/cloudformation component",
	})
	specs, _, usage := argsBuilder.Build()

	createParser = flags.NewStandardParser(
		flags.WithStackFlag(),
		flags.WithIdentityFlag(),
		flags.WithStringFlag("target", "", "", "The `kind: aws/s3` provision target to use. Required when more than one is declared."),
		flags.WithBoolFlag(flagAutoApprove, "", false, "Skip the confirmation prompt when the target bucket already exists."),
		flags.WithCompletionPrompt("stack", "Choose a stack", stackFlagCompletion),
		flags.WithPositionalArgPrompt("component", "Choose an aws/cloudformation component", componentArgCompletion),
	)

	createParser.SetPositionalArgs(specs, nil, usage)
	createParser.RegisterFlags(createCmd)

	if err := createParser.BindToViper(viper.GetViper()); err != nil {
		panic(err)
	}
	internal.RegisterCommandMetadata(
		createCmd,
		internal.WithDocumentationURL("https://atmos.tools/cli/commands/aws/cloudformation/backend/create"),
	)
}

// createOrUpdateArgs bundles executeCreateOrUpdate's inputs to stay under this
// repo's 5-argument function limit.
type createOrUpdateArgs struct {
	// Verb is the invoking subcommand (verbCreate or verbUpdate); it only shapes messages.
	Verb        string
	Component   string
	Stack       string
	Identity    string
	Target      string
	AutoApprove bool
	DryRun      bool
}

// executeCreateOrUpdate is shared by `create` and `update`: both provision the
// backend via the same idempotent ProvisionWithParams code path. When the
// target bucket already exists, create/update always reconciles it to secure
// defaults (versioning, encryption, public-access-block, tags) — including
// replacing existing KMS encryption and tags — so unless AutoApprove is set,
// this prompts for confirmation before doing so, the same way every other
// mutating verb in this feature (apply, delete, changeset execute, stackset
// create/update/delete) already does.
func executeCreateOrUpdate(ctx context.Context, args *createOrUpdateArgs) error {
	verb := args.Verb
	if verb == "" {
		verb = verbCreate
	}
	if err := requireComponentAndStack(verb, args.Component, args.Stack); err != nil {
		return err
	}

	if args.DryRun {
		action := "create"
		if verb == verbUpdate {
			action = "update (creating it if missing)"
		}
		return executeDryRun(ctx, &dryRunRequest{Verb: verb, Action: action, Component: args.Component, Stack: args.Stack, Target: args.Target})
	}

	atmosConfig, info, err := configInit.InitConfigAndAuth(args.Component, args.Stack, args.Identity)
	if err != nil {
		return err
	}

	componentConfig, err := configInit.DescribeComponent(atmosConfig, info, args.Component, args.Stack)
	if err != nil {
		return err
	}

	params := &CreateBackendParams{
		AtmosConfig:       atmosConfig,
		RequestedIdentity: args.Identity,
		Component:         args.Component,
		Stack:             args.Stack,
		ComponentConfig:   componentConfig,
		AuthContext:       info.AuthContext,
		Target:            args.Target,
	}

	if err := confirmExistingBackendOverwrite(ctx, params, args.AutoApprove); err != nil {
		return err
	}

	return prov.CreateBackend(ctx, params)
}

// confirmExistingBackendOverwrite prompts before reconciling an existing
// bucket's defaults, unless autoApprove is set or the bucket doesn't exist
// yet (a fresh create has nothing to confirm).
func confirmExistingBackendOverwrite(ctx context.Context, params *CreateBackendParams, autoApprove bool) error {
	if autoApprove {
		return nil
	}
	exists, err := prov.BackendExists(ctx, params)
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}

	confirmed, err := flags.PromptForConfirmation(
		fmt.Sprintf("Bucket for %q already exists. Applying secure defaults enables versioning, blocks public access, adds AES-256 encryption only if it has no default encryption, and adds or updates the Name and ManagedBy tags. Continue?", params.Component),
		false,
	)
	if errors.Is(err, errUtils.ErrInteractiveNotAvailable) {
		return errUtils.Build(errUtils.ErrInteractiveNotAvailable).
			WithExplanationf("The bucket for %q already exists, and re-applying secure defaults changes its versioning, public-access settings, and tags (and its encryption if it has none), which requires confirmation. Stdin is not a terminal.", params.Component).
			WithHint("Pass --auto-approve to explicitly authorize this in a non-interactive session.").
			Err()
	}
	if err != nil {
		return err
	}
	if !confirmed {
		return errUtils.ErrUserAborted
	}
	return nil
}
