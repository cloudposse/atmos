package terraform

import (
	"context"
	"errors"
	"io"
	"strings"

	"github.com/charmbracelet/huh"
	"github.com/spf13/cobra"

	"github.com/cloudposse/atmos/cmd/migrate"
	core "github.com/cloudposse/atmos/pkg/migration"
	migration "github.com/cloudposse/atmos/pkg/migration/terraform"
	adoption "github.com/cloudposse/atmos/pkg/migration/terraform/protocol"
	"github.com/cloudposse/atmos/pkg/plugin/bootstrap"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/telemetry"
)

const (
	reviewStep       = "plan"
	azureDestination = "azurerm"
)

type migrationFlags struct {
	stateOnly          bool
	originals          []migration.Original
	expectedPin        string
	lockSource         bool
	host               string
	metadataOnly       bool
	inputs             string
	project, approve   string
	interactive, stdin bool
	filter             migration.Selection
	dest               migration.Destination
}

func migrationStep(cfg *schema.AtmosConfiguration, step string) *cobra.Command {
	var o migrationFlags
	c := &cobra.Command{Use: step, Short: map[string]string{"rehearse": "Evaluate a reviewed plan in isolated temporary storage", reviewStep: "Preview selected files and state destinations", "adopt": "Create only reviewed, unoccupied destinations", "verify": "Read back reviewed identities and check for changes"}[step], Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error { return o.run(cmd, cfg) }}
	f := c.Flags()
	o.workspaceFlags(c)
	_ = c.RegisterFlagCompletionFunc("backend", cobra.FixedCompletions([]string{"local", "s3", azureDestination}, cobra.ShellCompDirectiveNoFileComp))
	_ = c.RegisterFlagCompletionFunc("engine", cobra.FixedCompletions([]string{"terraform", "tofu"}, cobra.ShellCompDirectiveNoFileComp))
	f.StringVar(&o.inputs, "inputs", "", "Private reviewed component directory and import mapping JSON file")
	f.BoolVar(&o.stateOnly, "state-only", false, "Export workspace state without generating Atmos configuration")
	f.StringVar(&o.project, "project", "migration", "Local assessment name")
	f.BoolVar(&o.stdin, "token-stdin", false, "Supply a read token to a pinned plugin")
	f.BoolVarP(&o.interactive, "interactive", "i", false, "Search and select source objects and fill missing destination settings")
	f.StringSliceVar(&o.filter.Workspaces.IDs, "workspace", nil, "Workspace IDs")
	f.BoolVar(&o.filter.Workspaces.All, "all-workspaces", false, "Select all visible workspaces")
	f.StringSliceVar(&o.filter.Stacks.IDs, "stack-id", nil, "Parent Stack IDs to scope deployment selection")
	f.BoolVar(&o.filter.Stacks.All, "all-stacks", false, "Scope deployment selection to all visible Stacks")
	f.StringSliceVar(&o.filter.Deployments.IDs, "deployment", nil, "Deployment IDs within the Stack scope")
	f.BoolVar(&o.filter.Deployments.All, "all-deployments", false, "Select all deployments within the Stack scope")
	f.StringVar(&o.dest.Engine, "engine", "terraform", "Installed engine, terraform or tofu")
	f.StringVar(&o.dest.Backend, "backend", "", "Destination backend, local, s3 or azurerm")
	f.StringVar(&o.dest.Bucket, "bucket", "", "S3 bucket")
	f.StringVar(&o.dest.Region, "region", "", "AWS region")
	f.StringVar(&o.dest.Account, "storage-account", "", "Azure storage account")
	f.StringVar(&o.dest.ResourceGroup, "resource-group", "", "Azure resource group")
	f.StringVar(&o.dest.Container, "container", "", "Azure container")
	f.StringVar(&o.dest.Subscription, "subscription", "", "Azure subscription ID")
	if step == "adopt" {
		f.BoolVar(&o.lockSource, "lock-source", false, "Acquire and retain the approved final-copy workspace locks")
	}
	if step != reviewStep {
		f.StringVar(&o.approve, "approve", "", "Digest from the reviewed plan")
		_ = c.MarkFlagRequired("approve")
	}
	return c
}

var (
	errParallel        = errors.New("--parallel must be between 1 and 4")
	errWorkspaceFlags  = errors.New("choose either --workspace or --all-workspaces")
	errStackFlags      = errors.New("choose either --stack-id or --all-stacks")
	errDeploymentFlags = errors.New("choose either --deployment or --all-deployments")
	errStackScope      = errors.New("pair --stack-id or --all-stacks with --deployment or --all-deployments")
	errMetadataHistory = errors.New("--history requires a source assessment, remove --metadata-only")
)

func (o *migrationFlags) validateFlags() error {
	s := &o.filter
	switch {
	case s.Parallel < 1 || s.Parallel > 4:
		return errParallel
	case o.metadataOnly && o.dest.History:
		return errMetadataHistory
	}
	return validateSelectors(s, o.interactive)
}

func selected(f migration.Filter) bool { return f.All || len(f.IDs) > 0 }

func validateSelectors(s *migration.Selection, prompting bool) error {
	switch {
	case s.Workspaces.All && len(s.Workspaces.IDs) > 0:
		return errWorkspaceFlags
	case s.Stacks.All && len(s.Stacks.IDs) > 0:
		return errStackFlags
	case s.Deployments.All && len(s.Deployments.IDs) > 0:
		return errDeploymentFlags
	case !prompting && selected(s.Stacks) != selected(s.Deployments):
		return errStackScope
	}
	return nil
}

func (o *migrationFlags) run(cmd *cobra.Command, cfg *schema.AtmosConfiguration) error {
	if migrate.PromptsDisabled(cmd) || telemetry.IsCI() {
		o.interactive = false
	}
	if err := o.validateFlags(); err != nil {
		return err
	}
	base := bootstrap.ProjectDirectory(cfg)
	report, err := core.Load(base, o.project)
	if err != nil {
		return err
	}
	if report.Source.Adapter != migration.Adapter {
		return migrate.ErrUnsupportedAdapter
	}
	inv := (*migration.Inventory)(report)
	if err = o.settings(cmd, inv, base); err != nil {
		return err
	}
	if err := o.validateExportMode(); err != nil {
		return err
	}
	if o.metadataOnly {
		plan, err := inv.MetadataPreview(&o.filter, &o.dest)
		if err != nil {
			return err
		}
		plan.Project = o.project
		return o.printPlan(cmd, plan)
	}
	return o.review(cmd, cfg, inv, base)
}

func (o *migrationFlags) review(cmd *cobra.Command, cfg *schema.AtmosConfiguration, inv *migration.Inventory, base string) error {
	var err error
	if o.inputs != "" {
		o.filter.Inputs, err = migration.ReadInputs(o.inputs)
		if err != nil {
			return err
		}
	}
	fetch, err := o.fetch(cmd, cfg, inv)
	if err != nil {
		return err
	}
	plan, err := inv.Preview(cmd.Context(), o.project, &o.filter, &o.dest, fetch)
	if err != nil {
		if plan != nil {
			return o.report(cmd, plan, nil, err)
		}
		return err
	}
	if err = plan.BindProject(base); err != nil {
		return err
	}
	if cmd.Name() == reviewStep {
		return o.printPlan(cmd, plan)
	}
	return o.execute(cmd, cfg, plan, base, fetch)
}

func (o *migrationFlags) execute(cmd *cobra.Command, cfg *schema.AtmosConfiguration, plan *migration.Plan, base string, fetch migration.Fetch) error {
	if plan.Digest != o.approve {
		return migration.ErrChanged
	}
	run := &migration.Run{Base: base, Approve: o.approve, Fetch: fetch, VerifyOnly: cmd.Name() == "verify", LockSource: o.lockSource}
	progressReporter(cmd, run)
	if cmd.Name() == "rehearse" {
		return o.report(cmd, plan, run, plan.Rehearse(cmd.Context(), run))
	}
	if err := plan.CheckSnapshotIdentity(); err != nil {
		return o.report(cmd, plan, run, err)
	}
	store, err := o.dest.OpenStore(cmd.Context(), base, cfg)
	if err != nil {
		return o.report(cmd, plan, run, err)
	}
	run.Store = store
	return o.report(cmd, plan, run, plan.Execute(cmd.Context(), run))
}

func (o *migrationFlags) fetch(cmd *cobra.Command, cfg *schema.AtmosConfiguration, i *migration.Inventory) (migration.Fetch, error) {
	items, err := bootstrap.MigrationSources(cmd.Context(), cfg)
	if err != nil {
		return nil, err
	}
	for n := range items {
		source := &items[n]
		if source.Source != i.Source {
			continue
		}
		return o.fetchFromSource(cmd, cfg, i.Endpoint, source)
	}
	return nil, migrate.ErrUnknownSource
}

func (o *migrationFlags) fetchFromSource(cmd *cobra.Command, cfg *schema.AtmosConfiguration, endpoint string, source *bootstrap.MigrationSource) (migration.Fetch, error) {
	if !o.acceptsPin(source) {
		return nil, bootstrap.ErrMigrationTrust
	}
	if err := source.SelectHost(o.host); err != nil {
		return nil, err
	}
	if strings.HasPrefix(endpoint, "https://") && endpoint != "https://"+source.Host() {
		return nil, migration.ErrChanged
	}
	var input io.Reader
	if o.stdin {
		input = cmd.InOrStdin()
	}
	token, err := source.ReadGrant(input, migration.Login)
	if err != nil {
		return nil, err
	}
	var fetch migration.Fetch = func(ctx context.Context, q *adoption.Request) (*adoption.Evidence, error) {
		return migration.Evidence(ctx, cfg, source, token, q)
	}
	if source.Package == "cloudposse/hcp" && source.Host() == "app.terraform.io" {
		fetch = migration.CorroborateCurrentState(fetch, token, func() []migration.Original { return o.originals })
	}
	return fetch, nil
}

func (o *migrationFlags) choose(cmd *cobra.Command, i *migration.Inventory) error {
	for _, field := range []struct {
		kind   string
		filter *migration.Filter
	}{
		{"workspaces", &o.filter.Workspaces}, {"stacks", &o.filter.Stacks}, {"stack-deployments", &o.filter.Deployments},
	} {
		if field.filter.All || len(field.filter.IDs) > 0 {
			continue
		}
		var parents []string
		if field.kind == "stack-deployments" {
			parents = o.filter.Stacks.IDs
			if len(parents) == 0 && !o.filter.Stacks.All {
				continue
			}
		}
		opts := migrate.Options((*core.Inventory)(i), field.kind, parents)
		if len(opts) == 0 {
			continue
		}
		form := huh.NewMultiSelect[string]().Title("Select " + field.kind).Filterable(true).Options(opts...).Value(&field.filter.IDs)
		if err := migrate.Ask(cmd, form); err != nil {
			return err
		}
	}
	return nil
}

func (o *migrationFlags) settings(cmd *cobra.Command, i *migration.Inventory, base string) error {
	existing, err := migration.ExistingDestination(base)
	if err != nil {
		return err
	}
	if o.interactive {
		if o.stdin {
			return migrate.ErrMigrationScope
		}
		if err = o.choose(cmd, i); err != nil {
			return err
		}
	}
	if err := validateSelectors(&o.filter, false); err != nil {
		return err
	}
	return o.backend(cmd, &existing)
}

func (o *migrationFlags) backend(cmd *cobra.Command, existing *migration.Destination) error {
	if o.dest.Backend == "" {
		o.dest.Backend = existing.Backend
	}
	if o.dest.Backend == "" && o.interactive {
		if err := migrate.Ask(cmd, huh.NewSelect[string]().Title("State destination").Options(huh.NewOptions("local", "s3", azureDestination)...).Value(&o.dest.Backend)); err != nil {
			return err
		}
	}
	if existing.Backend != o.dest.Backend {
		existing = &migration.Destination{}
	}
	return o.fill(cmd, existing)
}

func (o *migrationFlags) fill(cmd *cobra.Command, e *migration.Destination) error {
	d := &o.dest
	for _, field := range []struct {
		backend, title, value string
		dest                  *string
	}{
		{"s3", "S3 bucket", e.Bucket, &d.Bucket},
		{"s3", "AWS region", e.Region, &d.Region},
		{"s3", "AWS account", e.ExpectedAccount, &d.ExpectedAccount},
		{azureDestination, "Azure storage account", e.Account, &d.Account},
		{azureDestination, "Blob container", e.Container, &d.Container},
		{azureDestination, "Subscription ID", e.Subscription, &d.Subscription},
		{azureDestination, "Resource group", e.ResourceGroup, &d.ResourceGroup},
	} {
		if d.Backend != field.backend || *field.dest != "" {
			continue
		}
		*field.dest = field.value
		if *field.dest == "" && o.interactive {
			if err := migrate.Ask(cmd, huh.NewInput().Title(field.title).Value(field.dest)); err != nil {
				return err
			}
		}
	}
	return nil
}

func (o *migrationFlags) workspaceFlags(c *cobra.Command) {
	f := c.Flags()
	step := c.Name()
	f.IntVar(&o.filter.Parallel, "parallel", 1, "Concurrent read-only source assessments (1 to 4)")
	f.StringSliceVar(&o.filter.Retry, "retry-unit", nil, "Narrow the previous selection and build a fresh approval")

	f.StringVar(&o.dest.KeyTemplate, "key-template", "", "Workspace state key with {organization}, {workspace} or {id}")
	f.StringVar(&o.dest.Workspace, "terraform-workspace", "", "Terraform workspace name or {workspace} (S3)")
	f.StringVar(&o.dest.WorkspacePrefix, "workspace-key-prefix", "", "Non-default S3 workspace key prefix")
	f.BoolVar(&o.dest.History, "history", false, "Archive earlier finalized workspace versions separately")
	f.StringVar(&o.dest.HistoryPrefix, "history-prefix", "", "Separate archival key prefix")
	f.StringVar(&o.dest.Profile, "aws-profile", "", "AWS shared configuration profile")
	f.StringVar(&o.dest.ExpectedAccount, "aws-account", "", "Expected AWS caller and bucket owner account")
	f.StringVar(&o.dest.KMS, "kms-key-id", "", "Expected S3 KMS key ARN")
	f.BoolVar(&o.dest.Final, "final-copy", false, "Review a final workspace copy under a retained source lock")

	f.StringVar(&o.host, "host", "", "Trusted source hostname")
	f.Bool("accessible", false, "Use plain text interactive prompts without redrawing the terminal")
	f.Bool("defaults", false, "Use defaults without prompting")
	f.Bool("no-input", false, "Never prompt")
	_ = f.MarkHidden("no-input")
	f.StringSliceVar(&o.filter.Tags, "tag", nil, "Require every workspace tag")
	f.StringSliceVar(&o.filter.Include, "include", nil, "Include workspace names matching any glob")
	f.StringSliceVar(&o.filter.Exclude, "exclude", nil, "Exclude workspace names matching any glob")
	if step == reviewStep {
		f.BoolVar(&o.metadataOnly, "metadata-only", false, "Preview workspace destinations from saved metadata only")
	}
}

func (o *migrationFlags) acceptsPin(s *bootstrap.MigrationSource) bool {
	pin, _ := s.MigrationTrust()
	return o.expectedPin == "" || pin == o.expectedPin
}

func (o *migrationFlags) validateExportMode() error {
	if !o.stateOnly {
		return nil
	}
	if o.inputs != "" {
		return errStateOnlyInputs
	}
	if selected(o.filter.Deployments) || !selected(o.filter.Workspaces) {
		return errStateOnlyWorkspaces
	}
	return nil
}
