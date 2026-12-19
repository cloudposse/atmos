package terraform

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/huh"
	"github.com/spf13/cobra"

	"github.com/cloudposse/atmos/cmd/migrate"
	errUtils "github.com/cloudposse/atmos/errors"
	core "github.com/cloudposse/atmos/pkg/migration"
	migration "github.com/cloudposse/atmos/pkg/migration/terraform"
	"github.com/cloudposse/atmos/pkg/plugin/bootstrap"
	"github.com/cloudposse/atmos/pkg/schema"
)

const guidedProject = "guided"

const phaseVerified = "verified"

type wizard struct {
	cmd                *cobra.Command
	cfg                *schema.AtmosConfiguration
	base               string
	session            *migration.Session
	options            migrationFlags
	previousEvaluation *migration.Session
	replaceEvaluation  bool
}

// Adapter registers the Terraform and OpenTofu workflow.
func Adapter() migrate.Adapter {
	return migrate.Adapter{Name: migration.Adapter, Login: migration.Login, Resume: resume, Guide: guide, Commands: func(cfg *schema.AtmosConfiguration) []*cobra.Command {
		return []*cobra.Command{migrationStep(cfg, "plan"), migrationStep(cfg, "rehearse"), migrationStep(cfg, "adopt"), migrationStep(cfg, "verify")}
	}}
}

func resume(base string) (*migrate.Checkpoint, error) {
	previous, err := migration.LoadSession(base)
	if previous == nil || err != nil {
		return nil, err
	}
	return &migrate.Checkpoint{Source: previous.Source, Pin: previous.Pin, Host: previous.Host, Organization: previous.Organization, Phase: previous.Phase}, nil
}

func (w *wizard) note(format string, args ...any) {
	migrate.GuidedNotice(w.cmd, migrate.GuidedInfo, format, args...)
}

func (w *wizard) input(title string, value *string) error {
	if err := migrate.Ask(w.cmd, huh.NewInput().Title(title).Value(value)); err != nil {
		return err
	}
	if strings.TrimSpace(*value) == "" {
		return migrate.ErrPaused
	}
	return nil
}

func (w *wizard) confirm(title string) error {
	var yes bool
	if err := migrate.Ask(w.cmd, huh.NewConfirm().Title(title).Affirmative("Continue").Negative("Stop").Value(&yes)); err != nil {
		return err
	}
	if !yes {
		return migrate.ErrPaused
	}
	return nil
}

func guide(cmd *cobra.Command, cfg *schema.AtmosConfiguration, source *bootstrap.MigrationSource) error {
	w := wizard{cmd: cmd, cfg: cfg, base: bootstrap.ProjectDirectory(cfg), options: migrationFlags{interactive: true, project: guidedProject}}
	previous, err := migration.LoadSession(w.base)
	if err != nil {
		return err
	}
	if previous != nil {
		pin, _ := source.MigrationTrust()
		if pin != previous.Pin || source.Host() != previous.Host || source.Source != previous.Source {
			return bootstrap.ErrMigrationTrust
		}
	}
	w.session = previous
	inv, err := w.discover(source)
	if err != nil {
		return err
	}
	return w.assess(inv, previous == nil)
}

func (w *wizard) assess(inv *migration.Inventory, fresh bool) error {
	if err := w.configureAssessment(inv, fresh); err != nil {
		return err
	}
	w.options.expectedPin = w.session.Pin
	fetch, err := w.options.fetch(w.cmd, w.cfg, inv)
	if err != nil {
		return err
	}
	plan, err := w.prepare(inv, fetch)
	if err != nil {
		return w.destinationError(err)
	}
	return w.review(plan, fetch)
}

func (w *wizard) configureAssessment(inv *migration.Inventory, fresh bool) error {
	if fresh {
		return w.settings(inv)
	}
	if err := w.chooseVerifiedAction(); err != nil {
		return err
	}
	w.restore()
	return w.options.dest.CheckExisting(w.base)
}

func (w *wizard) destinationError(err error) error {
	if !errors.Is(err, migration.ErrCollision) {
		return err
	}
	if w.replaceEvaluation {
		return errUtils.Build(err).
			WithHint("Keep the prior state and migration records. To leave the conflicting files in place, run `atmos migrate`, choose **Export state to a new component and stack**, and use different component and stack names.").
			Err()
	}
	if w.session.Phase == phaseVerified {
		if w.session.CanStartLocalEvaluation() && len(w.session.Originals) == 1 {
			return errUtils.Build(err).
				WithExplanation("This destination was already verified.").
				WithHint("Run `atmos migrate` and choose **Export state again to the same component and stack** to recreate missing files, or **Export state to a new component and stack** to use different names.").
				Err()
		}
		return errUtils.Build(err).
			WithExplanation("This destination was already verified.").
			WithHint("Run `atmos migrate` and choose **Export state to a new component and stack** if available. Use a separate empty destination directory for other migration types.").
			Err()
	}
	return errUtils.Build(err).
		WithHint("Review the destination files and recovery records, or choose a separate empty destination directory.").
		Err()
}

func showDiscoveryGap(code string) bool {
	switch code {
	case "external-readers-unverified", "variable-precedence-unverified", "visibility-unverified", "stacks-disabled-or-hidden":
		return false
	default:
		return true
	}
}

func (w *wizard) discover(s *bootstrap.MigrationSource) (*migration.Inventory, error) {
	w.options.host = s.Host()
	if err := s.SelectHost(s.Host()); err != nil {
		return nil, err
	}
	token, err := s.ReadGrant(nil, migration.Login)
	if err != nil {
		return nil, err
	}
	w.note("Discovering visible organizations through %s on %s.", s.Name, s.Host())
	catalogue, err := s.Discover(w.cmd.Context(), w.cfg, "_organizations", token)
	if err != nil {
		return nil, err
	}
	if err = w.organization(s, catalogue); err != nil {
		return nil, err
	}
	inv, err := s.Discover(w.cmd.Context(), w.cfg, w.session.Organization, token)
	if err != nil {
		return nil, err
	}
	for _, gap := range inv.Gaps {
		if showDiscoveryGap(gap.Code) {
			migrate.GuidedNotice(w.cmd, migrate.GuidedWarning, "Visibility gap %q in %q", gap.Code, gap.Scope)
		}
	}
	if err = core.Save(w.base, guidedProject, inv); err != nil {
		return nil, err
	}
	migrate.GuidedNotice(w.cmd, migrate.GuidedSuccess, "Saved source inventory for `%s`.", w.session.Organization)
	return (*migration.Inventory)(inv), nil
}

func (w *wizard) settings(i *migration.Inventory) error {
	o := &w.options
	if err := o.settings(w.cmd, i, w.base); err != nil {
		return err
	}
	if err := migrate.Ask(w.cmd, huh.NewSelect[string]().Title("Installed engine").Options(huh.NewOptions("terraform", "tofu")...).Value(&o.dest.Engine)); err != nil {
		return err
	}
	if o.dest.Backend == "s3" {
		if err := w.s3(); err != nil {
			return err
		}
	}
	w.session.Destination = o.dest
	w.session.Workspaces = o.filter.Workspaces.IDs
	w.session.Stacks = o.filter.Stacks.IDs
	w.session.Deployments = o.filter.Deployments.IDs
	return nil
}

func (w *wizard) chooseVerifiedAction() error {
	if !w.session.CanStartLocalEvaluation() {
		return nil
	}
	const verify, newCopy, replace = "verify", "new", "replace"
	action := verify
	options := []huh.Option[string]{
		huh.NewOption("Verify the state already exported", verify),
		huh.NewOption("Export state to a new component and stack", newCopy),
	}
	if len(w.session.Originals) == 1 {
		options = append(options, huh.NewOption("Export state again to the same component and stack", replace))
	}
	field := huh.NewSelect[string]().Title("Terraform state export").Options(options...).Value(&action)
	if err := migrate.Ask(w.cmd, field); err != nil {
		return err
	}
	if action == verify {
		return nil
	}
	w.previousEvaluation = w.session
	w.session = w.session.NewLocalEvaluation()
	w.replaceEvaluation = action == replace
	if w.replaceEvaluation {
		w.session.Originals = slices.Clone(w.previousEvaluation.Originals)
		w.note("Reusing the saved Terraform root, component name, and stack name.")
	} else {
		w.note("Choose component and stack names. Reusing the previous names requires approval to replace the generated files.")
	}

	return nil
}

func (w *wizard) restore() {
	w.options.dest = w.session.Destination
	w.options.filter.Workspaces.IDs = w.session.Workspaces
	w.options.filter.Stacks.IDs = w.session.Stacks
	w.options.filter.Deployments.IDs = w.session.Deployments
}

func (w *wizard) prepare(i *migration.Inventory, fetch migration.Fetch) (*migration.Plan, error) {
	o := &w.options
	preview, err := i.Preview(w.cmd.Context(), guidedProject, &o.filter, &o.dest, fetch)
	if err != nil {
		return nil, err
	}
	for _, id := range preview.NoState {
		w.note("No source state for %s. Skipping.", id)
	}
	if len(preview.Targets) == 0 {
		return nil, migration.ErrSelection
	}
	for j := range preview.Targets {
		t := &preview.Targets[j]
		if t.Method == "archive" {
			continue
		}
		mapping, e := w.mapping(t)
		if e != nil {
			return nil, e
		}
		o.filter.Inputs = append(o.filter.Inputs, mapping)
	}
	o.originals = w.session.Originals
	w.nameLocalState()
	plan, err := i.Preview(w.cmd.Context(), guidedProject, &o.filter, &o.dest, fetch)
	if err != nil {
		return nil, err
	}
	if err = w.bindReviewedOriginals(plan); err != nil {
		return nil, err
	}
	migrate.GuidedNotice(w.cmd, migrate.GuidedSuccess, "Prepared the file and state preview.")
	return plan, nil
}

func (w *wizard) nameLocalState() {
	s := w.session
	if s.Destination.Backend != "local" || s.Destination.History ||
		len(s.Workspaces) != 1 || len(s.Stacks)+len(s.Deployments) > 0 || len(s.Originals) != 1 {
		return
	}
	if w.previousEvaluation == nil && (s.Phase != "" || s.Destination.KeyTemplate != "") {
		return
	}
	directory := localStateDirectory(&s.Originals[0])
	if w.refreshesLocalState(directory) {
		directory += "/" + time.Now().UTC().Format("20060102T150405.000000000Z")
	}
	s.Destination.KeyTemplate = directory + "/terraform.tfstate"
	w.options.dest.KeyTemplate = s.Destination.KeyTemplate
}

func (w *wizard) refreshesLocalState(directory string) bool {
	prior := w.previousEvaluation
	return prior != nil && len(prior.Originals) == 1 && localStateDirectory(&prior.Originals[0]) == directory
}

func localStateDirectory(o *migration.Original) string {
	return cmp.Or(o.Stack, o.Directory) + "/" + o.Directory
}

func (w *wizard) bindReviewedOriginals(plan *migration.Plan) error {
	if !w.replaceEvaluation {
		err := plan.BindOriginals(w.base, w.session.Originals)
		if w.previousEvaluation == nil || !errors.Is(err, migration.ErrCollision) {
			return err
		}
	}
	if err := plan.ReviewLocalReplacement(w.base, w.previousEvaluation); err != nil {
		return fmt.Errorf("%w: Atmos could not verify the previous local export", err)
	}
	if err := plan.BindOriginals(w.base, w.session.Originals); err != nil {
		return err
	}
	migrate.GuidedNotice(w.cmd, migrate.GuidedWarning, "Stop any runs using the current local state before exporting again. Discard saved plans that use the previous state.")
	if plan.RestoresGeneratedFiles() {
		o := w.session.Originals[0]
		stack := o.Stack
		if stack == "" {
			stack = o.Directory
		}
		w.note("After you approve the export, Atmos restores missing Terraform configuration under `components/terraform/%s` and the stack file at `stacks/deploy/%s.yaml` as needed.", o.Directory, stack)
		w.note("The stack and backend configuration will point to the newly exported local state. Atmos keeps the previous state file.")
		return w.confirm("Restore the missing stack or component configuration when exporting state again?")
	}
	return w.confirm("Update the generated stack and backend files when you export state again? Atmos keeps the previous state.")
}

func (w *wizard) mapping(t *migration.Target) (migration.Mapping, error) {
	m := migration.Mapping{Unit: t.Selection.ID, Component: t.Component}
	if m.Component == "" {
		w.note("Source workspace `%s`", t.Selection.Name)
	} else {
		w.note("Source deployment `%s`, component `%s`", t.Selection.Name, m.Component)
	}
	w.useSavedMapping(&m)
	if m.Directory == "" {
		var stackDefault string
		if t.Selection.Kind == "workspaces" && core.ValidProject(t.Selection.Name) {
			stackDefault = t.Selection.Name
		}
		if err := w.original(&m, stackDefault); err != nil {
			return m, err
		}
	}
	for _, addr := range t.Addresses {
		var id string
		w.note("Address %q", addr)
		if err := w.input("Reviewed nonsecret provider import ID (passed to the engine as an argument)", &id); err != nil {
			return m, err
		}
		m.Imports = append(m.Imports, migration.Import{Address: addr, ID: id})
	}
	return m, nil
}

func (w *wizard) useSavedMapping(m *migration.Mapping) {
	for _, saved := range w.session.Originals {
		if saved.Unit == m.Unit && saved.Component == m.Component {
			m.Directory = saved.Directory
			m.Stack = saved.Stack
		}
	}
}

func (w *wizard) organization(s *bootstrap.MigrationSource, catalogue *core.Inventory) error {
	options := migrate.Options(catalogue, "organizations", nil)
	if len(options) == 0 {
		return migrate.ErrMigrationScope
	}
	if w.session == nil {
		pin, _ := s.MigrationTrust()
		w.session = &migration.Session{Source: s.Source, Pin: pin, Host: s.Host()}
		if err := migrate.Ask(w.cmd, huh.NewSelect[string]().Title("Source organization").Options(options...).Value(&w.session.Organization)); err != nil {
			return err
		}
	}
	visible := false
	for _, o := range options {
		visible = visible || o.Value == w.session.Organization
	}
	if !visible {
		return migrate.ErrMigrationScope
	}
	return nil
}

func (w *wizard) s3() error {
	o := &w.options
	if err := migrate.Ask(w.cmd, huh.NewInput().Title("AWS profile (blank for default credentials)").Value(&o.dest.Profile)); err != nil {
		return err
	}
	if len(o.filter.Deployments.IDs) > 0 {
		return nil
	}
	return migrate.Ask(w.cmd, huh.NewConfirm().Title("Final S3 keys with retained source locks? Choose No for evaluation keys.").Value(&o.dest.Final))
}

func (w *wizard) original(m *migration.Mapping, stackDefault string) error {
	path, err := w.originalDirectory()
	if err != nil {
		return err
	}
	m.Directory = filepath.Base(path)
	if err = w.input("Atmos component name (Terraform configuration)", &m.Directory); err != nil {
		return err
	}
	m.Stack = cmp.Or(stackDefault, m.Directory)
	if err := w.input("Atmos stack name (deployment)", &m.Stack); err != nil {
		return err
	}
	w.session.Originals = append(w.session.Originals, migration.Original{Path: path, Directory: m.Directory, Stack: m.Stack, Unit: m.Unit, Component: m.Component})
	return nil
}

func (w *wizard) originalDirectory() (string, error) {
	defaultPath, title := "", "Original Terraform root directory"
	if hasTerraformRoot(".") {
		defaultPath = "."
		title += " (Enter uses the current directory)"
	}
	var path string
	resolve := func(value string) (string, error) {
		return resolveOriginalDirectory(strings.TrimSpace(value), defaultPath)
	}
	field := huh.NewInput().Title(title).Value(&path).Validate(func(value string) error {
		_, err := resolve(value)
		return err
	})
	if err := migrate.Ask(w.cmd, field); err != nil {
		return "", err
	}
	resolved, err := resolve(path)
	if err != nil {
		return "", errors.Join(migration.ErrInputs, err)
	}
	return resolved, nil
}

var (
	errOriginalRequired      = errors.New("enter the original Terraform root directory")
	errOriginalUnavailable   = errors.New("directory is unavailable")
	errOriginalNotDirectory  = errors.New("path is not a directory")
	errOriginalMissingConfig = errors.New("directory has no .tf or .tf.json files")
)

func resolveOriginalDirectory(value, defaultPath string) (string, error) {
	const pathError = "%w: %q"
	if value == "" {
		value = defaultPath
	}
	if value == "" {
		return "", errOriginalRequired
	}
	resolved, err := filepath.EvalSymlinks(value)
	if err != nil {
		return "", fmt.Errorf(pathError, errOriginalUnavailable, value)
	}
	path, err := filepath.Abs(resolved)
	if err != nil {
		return "", fmt.Errorf(pathError, errOriginalUnavailable, value)
	}
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf(pathError, errOriginalNotDirectory, value)
	}
	if !hasTerraformRoot(path) {
		return "", fmt.Errorf(pathError, errOriginalMissingConfig, value)
	}
	return path, nil
}

func hasTerraformRoot(path string) bool {
	entries, err := os.ReadDir(path)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if entry.Type().IsRegular() && (strings.HasSuffix(entry.Name(), ".tf") || strings.HasSuffix(entry.Name(), ".tf.json")) {
			return true
		}
	}
	return false
}
