package terraform

import (
	"encoding/json"

	"github.com/spf13/cobra"

	"github.com/cloudposse/atmos/cmd/migrate"
	core "github.com/cloudposse/atmos/pkg/migration"
	migration "github.com/cloudposse/atmos/pkg/migration/terraform"
	adoption "github.com/cloudposse/atmos/pkg/migration/terraform/protocol"
	"github.com/cloudposse/atmos/pkg/plugin/bootstrap"
	"github.com/cloudposse/atmos/pkg/schema"
)

func workspaceAccessCommand(cfg *schema.AtmosConfiguration) *cobra.Command {
	var o migrationFlags
	cmd := &cobra.Command{Use: "workspace-access", Short: "List visible state consumers and variable set metadata for selected workspaces", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		report, err := core.Load(bootstrap.ProjectDirectory(cfg), o.project)
		if err != nil {
			return err
		}
		if report.Source.Adapter != migration.Adapter {
			return migrate.ErrUnsupportedAdapter
		}
		inv := (*migration.Inventory)(report)
		selected, err := inv.Select(&o.filter)
		if err != nil {
			return err
		}
		fetch, err := o.fetch(cmd, cfg, inv)
		if err != nil {
			return err
		}
		return writeWorkspaceAccess(cmd, inv.Organization, selected, fetch)
	}}
	f := cmd.Flags()
	f.StringVar(&o.project, "project", "migration", "Local assessment name")
	f.StringSliceVar(&o.filter.Workspaces.IDs, "workspace", nil, "Workspace IDs")
	f.BoolVar(&o.filter.Workspaces.All, "all-workspaces", false, "Select all visible workspaces")
	f.StringVar(&o.host, "host", "", "Trusted source hostname")
	f.BoolVar(&o.stdin, "token-stdin", false, "Supply a read token to a pinned plugin")
	return cmd
}

func writeWorkspaceAccess(cmd *cobra.Command, org string, selected []adoption.Selection, fetch migration.Fetch) error {
	result := struct {
		Workspaces []*adoption.WorkspaceAccess `json:"workspaces"`
		Scope      string                      `json:"scope"`
	}{Scope: "Token-visible authorizations and variable set associations only. Actual readers and historical inputs are unknown."}
	for _, s := range selected {
		ev, err := fetch(cmd.Context(), &adoption.Request{Organization: org, Selection: s, Action: adoption.WorkspaceAccessAction})
		if err != nil {
			return err
		}
		if ev == nil || ev.Problem != "" || ev.Access == nil || ev.Access.Workspace != s.ID || !validAccess(ev.Access) {
			return bootstrap.ErrDiscovery
		}
		result.Workspaces = append(result.Workspaces, ev.Access)
	}
	return json.NewEncoder(cmd.OutOrStdout()).Encode(result)
}

func validAccess(access *adoption.WorkspaceAccess) bool {
	for _, id := range access.Consumers {
		if !core.ValidID(id) {
			return false
		}
	}
	for _, set := range access.VariableSets {
		if !core.ValidID(set.ID) {
			return false
		}
	}
	return true
}
