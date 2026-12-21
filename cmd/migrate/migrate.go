// Package migrate provides the top-level migration workflow.
package migrate

import (
	"encoding/json"
	"errors"
	"io"

	"github.com/charmbracelet/huh"
	"github.com/spf13/cobra"

	"github.com/cloudposse/atmos/pkg/migration"
	"github.com/cloudposse/atmos/pkg/migration/protocol"
	"github.com/cloudposse/atmos/pkg/plugin/bootstrap"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/telemetry"
)

var (
	ErrUnknownSource  = errors.New("unknown migration source, run atmos migrate sources")
	ErrMigrationScope = errors.New("provide a valid --project and discovery organization")
)

// NewCommand builds the migration CLI using the root command's shared configuration.
func NewCommand(cfg *schema.AtmosConfiguration, adapters ...Adapter) *cobra.Command {
	parent := &cobra.Command{Use: "migrate", Short: "Assess existing deployments without changing them"}
	guidedMigration(parent, cfg, adapters)
	var project, org string

	sources := &cobra.Command{Use: "sources", Args: cobra.NoArgs, Short: "List installed discovery sources", RunE: func(cmd *cobra.Command, _ []string) error {
		items, err := bootstrap.MigrationSources(cmd.Context(), cfg)
		if err != nil {
			return err
		}
		return json.NewEncoder(cmd.OutOrStdout()).Encode(struct {
			Schema  int                         `json:"schema"`
			Sources []bootstrap.MigrationSource `json:"sources"`
		}{protocol.Version, items})
	}}
	list := &cobra.Command{Use: "list", Args: cobra.NoArgs, Short: "Read a saved assessment offline", RunE: func(cmd *cobra.Command, _ []string) error {
		if !migration.ValidProject(project) {
			return ErrMigrationScope
		}
		i, err := migration.Load(bootstrap.ProjectDirectory(cfg), project)
		if err != nil {
			return err
		}
		return json.NewEncoder(cmd.OutOrStdout()).Encode(i)
	}}
	discover := &cobra.Command{Use: "discover SOURCE", Args: cobra.ExactArgs(1), Short: "Save a read-only assessment of one organization", RunE: func(cmd *cobra.Command, args []string) error {
		return registry(adapters).discover(cmd, cfg, args[0], project, org)
	}}
	discover.Flags().String("host", "", "Trusted source hostname from your user policy")
	discover.Flags().Bool("accessible", false, "Use plain text interactive prompts")
	discover.Flags().Bool("defaults", false, "Use defaults without prompting")
	discover.Flags().Bool("no-input", false, "Never prompt")
	_ = discover.Flags().MarkHidden("no-input")
	discover.Flags().BoolP("interactive", "i", false, "Choose a visible organization")
	discover.Flags().StringVar(&org, "organization", "", "Source organization")
	discover.Flags().Bool("token-stdin", false, "Read a scoped token from standard input for the selected plugin")
	for _, c := range []*cobra.Command{list, discover} {
		c.Flags().StringVar(&project, "project", "migration", "Local assessment name")
	}
	parent.AddCommand(sources, discover, list)
	for _, a := range adapters {
		parent.AddCommand(a.Commands(cfg)...)
	}
	return parent
}

type registry []Adapter

func (adapters registry) discover(cmd *cobra.Command, cfg *schema.AtmosConfiguration, name, project, org string) error {
	if !migration.ValidProject(project) || org != "" && !migration.ValidID(org) {
		return ErrMigrationScope
	}
	items, err := bootstrap.MigrationSources(cmd.Context(), cfg)
	if err != nil {
		return err
	}
	for index := range items {
		s := &items[index]
		if s.Name != name {
			continue
		}
		host, _ := cmd.Flags().GetString("host")
		if err = s.SelectHost(host); err != nil {
			return err
		}
		var reader io.Reader
		if stdin, _ := cmd.Flags().GetBool("token-stdin"); stdin {
			reader = cmd.InOrStdin()
		}
		token, err := s.ReadGrant(reader, adapters.login(s.Adapter))
		if err != nil {
			return err
		}
		d := migrationDiscovery{cmd: cmd, cfg: cfg, source: s, token: token, stdin: reader != nil}
		return d.run(org, project)
	}
	return ErrUnknownSource
}

func (adapters registry) login(name string) func(string) (string, error) {
	if adapter := adapters.lookup(name); adapter != nil {
		return adapter.Login
	}
	return nil
}

type migrationDiscovery struct {
	cmd    *cobra.Command
	cfg    *schema.AtmosConfiguration
	source *bootstrap.MigrationSource
	token  string
	stdin  bool
}

func (d *migrationDiscovery) run(org, project string) error {
	if org == "" {
		choice, err := d.organization()
		if err != nil || choice == "" {
			return err
		}
		org = choice
	}
	i, err := d.source.Discover(d.cmd.Context(), d.cfg, org, d.token)
	if err != nil {
		return err
	}
	if err = migration.Save(bootstrap.ProjectDirectory(d.cfg), project, i); err != nil {
		return err
	}
	return json.NewEncoder(d.cmd.OutOrStdout()).Encode(i)
}

func (d *migrationDiscovery) organization() (string, error) {
	catalog, err := d.source.Discover(d.cmd.Context(), d.cfg, "_organizations", d.token)
	if err != nil {
		return "", err
	}
	interactive, _ := d.cmd.Flags().GetBool("interactive")
	if !interactive || PromptsDisabled(d.cmd) || telemetry.IsCI() {
		return "", json.NewEncoder(d.cmd.OutOrStdout()).Encode(catalog)
	}
	opts := Options(catalog, "organizations", nil)
	if d.stdin || len(opts) == 0 {
		return "", ErrMigrationScope
	}
	var org string
	err = Ask(d.cmd, huh.NewSelect[string]().Title("Source organization").Options(opts...).Value(&org))
	return org, err
}
