package terraform

import (
	"errors"
	"slices"
	"strings"

	"github.com/charmbracelet/huh"

	"github.com/cloudposse/atmos/cmd/migrate"
	migration "github.com/cloudposse/atmos/pkg/migration/terraform"
)

var (
	errStateOnlyWorkspaces = errors.New("state-only export requires Terraform workspaces. Stack deployments require component configuration and imports")
	errStateOnlyInputs     = errors.New("--state-only cannot be combined with --inputs")
)

func (w *wizard) chooseExportMode() error {
	requested, _ := w.cmd.Flags().GetBool("state-only")
	s := w.session
	if len(s.Workspaces) == 0 || len(s.Deployments) != 0 {
		if requested {
			return errStateOnlyWorkspaces
		}
		return nil
	}
	if requested {
		s.StateOnly = true
		return nil
	}
	return migrate.Ask(w.cmd, huh.NewSelect[bool]().Title("How do you want to migrate?").Description("Setup copies the Terraform configuration, creates Atmos files, and exports HCP state.").Options(
		huh.NewOption("Set up Atmos with this workspace", false),
		huh.NewOption("Export HCP Terraform state only", true),
	).Value(&s.StateOnly))
}

func (w *wizard) prepareStateOnly(i *migration.Inventory, plan *migration.Plan, fetch migration.Fetch) (*migration.Plan, error) {
	if plan.Source.Package == "cloudposse/hcp" && plan.Endpoint == "https://app.terraform.io" {
		if err := w.chooseStateVerificationRoots(plan); err != nil {
			return nil, err
		}
	}
	if len(w.session.Originals) > 0 {
		o := &w.options
		o.originals = w.session.Originals
		var err error
		plan, err = i.Preview(w.cmd.Context(), guidedProject, &o.filter, &o.dest, fetch)
		if err != nil {
			return nil, err
		}
	}
	if path := w.session.ExportPath; path != "" {
		if err := plan.LocalExport(w.base, path, w.session.Observed == ""); err != nil {
			return nil, err
		}
	}
	if err := plan.BindProject(w.base); err != nil {
		return nil, err
	}
	return plan, nil
}

func (w *wizard) chooseStateVerificationRoots(plan *migration.Plan) error {
	for i := range plan.Targets {
		t := &plan.Targets[i]
		if t.Method == "archive" || !migration.NeedsCorroboration(t.Identity) {
			continue
		}
		if slices.ContainsFunc(w.session.Originals, func(o migration.Original) bool { return o.Unit == t.Selection.ID }) {
			continue
		}
		w.note("Choose the initialized Terraform root for `%s` to verify its state. Atmos uses it for a read-only check.", t.Selection.Name)
		path, err := w.originalDirectory()
		if err != nil {
			return err
		}
		w.session.Originals = append(w.session.Originals, migration.Original{Path: path, Unit: t.Selection.ID})
	}
	return nil
}

func (w *wizard) chooseExportPath() error {
	s := w.session
	d := &s.Destination
	if !s.StateOnly || d.Backend != "local" || d.History || d.KeyTemplate != "" {
		return nil
	}
	if len(s.Workspaces) > 1 {
		s.ExportPath = "{workspace}.tfstate"
		return nil
	}
	var path string
	if err := migrate.Ask(w.cmd, huh.NewInput().Title("State file relative to the destination (default ./terraform.tfstate)").Value(&path)); err != nil {
		return err
	}
	if path == "" {
		path = "terraform.tfstate"
	}
	s.ExportPath = strings.TrimPrefix(path, "./")
	if s.ExportPath == "" || strings.ContainsAny(path, "{}") {
		return migration.ErrTarget
	}
	return nil
}
