package migrate

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/charmbracelet/huh"
	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/cloudposse/atmos/pkg/migration"
	"github.com/cloudposse/atmos/pkg/plugin/bootstrap"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/telemetry"
)

var (
	errTerminal = errors.New("guided migration requires an interactive terminal. Use migrate discover and migrate plan for automation")
	errPaused   = errors.New("migration stopped without further approval. Run atmos migrate to review again")
)

const guidedProject = "guided"

type wizard struct {
	cmd     *cobra.Command
	cfg     *schema.AtmosConfiguration
	base    string
	session *migration.Session
	options migrationFlags
}

func guidedMigration(parent *cobra.Command, cfg *schema.AtmosConfiguration) {
	parent.Short = "Guide an assessment, rehearse a migration and verify the reviewed copy"
	parent.Args = cobra.NoArgs
	parent.Flags().Bool("accessible", false, "Use plain text prompts")
	parent.Flags().Bool("no-input", false, "Disable the interactive migration")
	parent.RunE = func(cmd *cobra.Command, _ []string) error {
		noInput, _ := cmd.Flags().GetBool("no-input")
		if noInput || telemetry.IsCI() || !term.IsTerminal(int(os.Stdin.Fd())) {
			return errTerminal
		}
		w := wizard{cmd: cmd, cfg: cfg, base: bootstrap.ProjectDirectory(cfg), options: migrationFlags{interactive: true, project: guidedProject}}
		return w.start()
	}
}

func (w *wizard) note(format string, args ...any) {
	_, _ = fmt.Fprintf(w.cmd.ErrOrStderr(), format+"\n", args...)
}

func (w *wizard) input(title string, value *string) error {
	if err := askMigration(w.cmd, huh.NewInput().Title(title).Value(value)); err != nil {
		return err
	}
	if strings.TrimSpace(*value) == "" {
		return errPaused
	}
	return nil
}

func (w *wizard) confirm(title string) error {
	var yes bool
	if err := askMigration(w.cmd, huh.NewConfirm().Title(title).Affirmative("Continue").Negative("Stop").Value(&yes)); err != nil {
		return err
	}
	if !yes {
		return errPaused
	}
	return nil
}

func (w *wizard) start() error {
	previous, err := migration.LoadSession(w.base)
	if err != nil {
		return err
	}
	w.session = previous
	if previous != nil {
		w.note("Saved %s assessment for %q on %q. Checkpoint %s. No saved approval.", previous.Source.Name, previous.Organization, previous.Host, previous.Phase)
		if err = w.confirm("Resume these choices and recheck the source?"); err != nil {
			return err
		}
	}
	source, err := w.source()
	if err != nil {
		return err
	}
	inv, err := w.discover(source)
	if err != nil {
		return err
	}
	return w.assess(inv, previous == nil)
}

func (w *wizard) assess(inv *migration.Inventory, fresh bool) error {
	var err error
	if fresh {
		if err = w.settings(inv); err != nil {
			return err
		}
	} else {
		w.restore()
		if err = w.options.dest.CheckExisting(w.base); err != nil {
			return err
		}
	}
	w.options.expectedPin = w.session.Pin
	fetch, err := w.options.fetch(w.cmd, w.cfg, inv)
	if err != nil {
		return err
	}
	plan, err := w.prepare(inv, fetch)
	if err != nil {
		return err
	}
	return w.review(plan, fetch)
}

func (w *wizard) source() (*bootstrap.MigrationSource, error) {
	items, err := bootstrap.MigrationSources(w.cmd.Context(), w.cfg)
	if err != nil {
		return nil, err
	}
	return w.pickSource(items)
}

func (w *wizard) pickSource(items []bootstrap.MigrationSource) (*bootstrap.MigrationSource, error) {
	var options []huh.Option[int]
	for j := range items {
		pin, _ := items[j].MigrationTrust()
		if pin == "" {
			continue
		}
		if w.session != nil {
			if w.pinned(&items[j]) {
				return &items[j], nil
			}
			continue
		}
		options = append(options, huh.NewOption(items[j].Name+" on "+items[j].Host(), j))
	}
	if w.session != nil {
		return nil, bootstrap.ErrMigrationTrust
	}
	if len(options) == 0 {
		return w.setup()
	}
	index := options[0].Value
	if len(options) > 1 {
		if err := askMigration(w.cmd, huh.NewSelect[int]().Title("Trusted migration source").Options(options...).Value(&index)); err != nil {
			return nil, err
		}
	}
	return &items[index], nil
}

func (w *wizard) setup() (*bootstrap.MigrationSource, error) {
	w.note("No pinned source. Obtain a reviewed native plugin package and its executable SHA-256 from a trusted build. No download or automatic trust.")
	var path, hash, host string
	if err := w.input("Absolute plugin directory containing plugin.yaml", &path); err != nil {
		return nil, err
	}
	source, err := bootstrap.InspectMigrationPackage(w.cmd.Context(), w.cfg, path)
	if err != nil {
		return nil, err
	}
	_, host = source.MigrationTrust()
	w.note("Package %q version %q, source %q", source.Package, source.Version, source.Name)
	if err = w.input("Credential host", &host); err != nil {
		return nil, err
	}
	if err = w.input("Independently verified executable SHA-256", &hash); err != nil {
		return nil, err
	}
	w.note("Trust %q at %q with login for %q only. SHA-256 %q", source.Name, path, host, hash)
	if err = w.confirm("Create your private plugin policy and grant this login?"); err != nil {
		return nil, err
	}
	if err = source.PinMigrationPackage(host, hash); err != nil {
		return nil, err
	}
	return &source, nil
}

func (w *wizard) discover(s *bootstrap.MigrationSource) (*migration.Inventory, error) {
	w.options.host = s.Host()
	if err := s.SelectHost(s.Host()); err != nil {
		return nil, err
	}
	token, err := s.ReadGrant(nil)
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
		w.note("Visibility gap %q in %q", gap.Code, gap.Scope)
	}
	return inv, migration.Save(w.base, guidedProject, inv)
}

func (w *wizard) settings(i *migration.Inventory) error {
	o := &w.options
	if err := o.settings(w.cmd, i, w.base); err != nil {
		return err
	}
	if err := askMigration(w.cmd, huh.NewSelect[string]().Title("Installed engine").Options(huh.NewOptions("terraform", "tofu")...).Value(&o.dest.Engine)); err != nil {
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
	plan, err := i.Preview(w.cmd.Context(), guidedProject, &o.filter, &o.dest, fetch)
	if err != nil {
		return nil, err
	}
	if err = plan.BindOriginals(w.base, w.session.Originals); err != nil {
		return nil, err
	}
	return plan, nil
}

func (w *wizard) mapping(t *migration.Target) (migration.Mapping, error) {
	m := migration.Mapping{Unit: t.Selection.ID, Component: t.Component}
	w.note("Source %q (%s) component %q, revision %s", t.Selection.Name, m.Unit, m.Component, t.Selection.Revision)
	for _, saved := range w.session.Originals {
		if saved.Unit == m.Unit && saved.Component == m.Component {
			m.Directory = saved.Directory
		}
	}
	if m.Directory == "" {
		if err := w.original(&m); err != nil {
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

func (w *wizard) review(p *migration.Plan, fetch migration.Fetch) error {
	w.note("Review files and destinations. Only Terraform source and provider lock files are copied. Use a self-contained root without embedded secrets.")
	for _, o := range w.session.Originals {
		w.note("%q -> components/terraform/%s", o.Path, o.Directory)
	}
	w.preview(p)
	var err error
	if err = w.checkpoint(p); err != nil {
		return err
	}
	if w.session.Phase == "verified" {
		if err = w.confirm("Run a fresh readback and isolated engine plan only?"); err != nil {
			return err
		}
		return w.verify(p, fetch)
	}
	return w.rehearse(p, fetch)
}

func (w *wizard) checkpoint(p *migration.Plan) error {
	if w.session.Observed != "" && w.session.Observed != p.Digest {
		w.note("The source, destination, import inputs or configuration changed. Prior review is invalid.")
		if w.session.Phase == "copying" || w.session.Phase == "verified" {
			return migration.ErrChanged
		}
	}

	w.session.Observed = p.Digest
	if w.session.Phase == "" {
		w.session.Phase = "review"
	}
	return w.session.Save(w.base)
}

func (w *wizard) rehearse(p *migration.Plan, fetch migration.Fetch) error {
	var err error
	if err = w.confirm("Run reviewed configuration and providers in isolated rehearsal?"); err != nil {
		return err
	}
	run := &migration.Run{Base: w.base, Fetch: fetch, Approve: p.Digest}
	progressReporter(w.cmd, run)
	if err = p.Rehearse(w.cmd.Context(), run); err != nil {
		return err
	}
	w.note("Rehearsal passed for %d configurations. No destination opened.", p.ConfiguredCount())
	return w.adopt(p, run)
}

func (w *wizard) adopt(p *migration.Plan, run *migration.Run) error {
	w.note("Adoption creates component copies, project files and state. Cloud backends may be provisioned. Existing unrelated state is never replaced.")
	if p.Destination.Final {
		w.note("Freeze all writers now. Acquired source locks remain after success or failure. Compare the protected owner and reason before manual recovery.")
		if err := w.confirm("Acquire and retain source locks for this final copy?"); err != nil {
			return err
		}
		run.LockSource = true
	}
	if err := w.confirm("Provision missing storage and adopt these reviewed destinations now?"); err != nil {
		return err
	}
	w.session.Phase = "copying"
	if err := w.session.Save(w.base); err != nil {
		return err
	}
	if err := p.Destination.CheckExisting(w.base); err != nil {
		return err
	}
	store, err := p.Destination.OpenStore(w.cmd.Context(), w.base, w.cfg)
	if err != nil {
		return err
	}
	run.Store = store
	if err = p.Execute(w.cmd.Context(), run); err != nil {
		return err
	}
	return w.verify(p, run.Fetch)
}

func (w *wizard) verify(p *migration.Plan, fetch migration.Fetch) error {
	if err := p.Destination.CheckExisting(w.base); err != nil {
		return err
	}
	store, err := p.Destination.OpenStore(w.cmd.Context(), w.base, w.cfg)
	if err != nil {
		return err
	}
	run := &migration.Run{Base: w.base, Fetch: fetch, Approve: p.Digest, VerifyOnly: true, Store: store}
	progressReporter(w.cmd, run)
	if err = p.Execute(w.cmd.Context(), run); err != nil {
		return err
	}
	w.session.Phase = "verified"
	if err = w.session.Save(w.base); err != nil {
		return err
	}
	w.note("Verified %s and %s. No cutover. Review readers, variables, policies and writer ownership.", migrationCount(len(p.Targets), "fresh state readback"), migrationCount(p.ConfiguredCount(), "zero-change plan"))
	if p.Destination.Final {
		w.note("Source locks retained. Compare owner and reason in .atmos/migrations/guided with the source before manual recovery.")
	}
	return nil
}

func (w *wizard) organization(s *bootstrap.MigrationSource, catalogue *migration.Inventory) error {
	options := migrationOptions(catalogue, "organizations", nil)
	if len(options) == 0 {
		return errMigrationScope
	}
	if w.session == nil {
		pin, _ := s.MigrationTrust()
		w.session = &migration.Session{Source: s.Source, Pin: pin, Host: s.Host()}
		if err := askMigration(w.cmd, huh.NewSelect[string]().Title("Source organization").Options(options...).Value(&w.session.Organization)); err != nil {
			return err
		}
	}
	visible := false
	for _, o := range options {
		visible = visible || o.Value == w.session.Organization
	}
	if !visible {
		return errMigrationScope
	}
	return nil
}

func (w *wizard) s3() error {
	o := &w.options
	if err := askMigration(w.cmd, huh.NewInput().Title("AWS profile (blank for default credentials)").Value(&o.dest.Profile)); err != nil {
		return err
	}
	if len(o.filter.Deployments.IDs) > 0 {
		return nil
	}
	return askMigration(w.cmd, huh.NewConfirm().Title("Final S3 keys with retained source locks? Choose No for evaluation keys.").Value(&o.dest.Final))
}

func (w *wizard) original(m *migration.Mapping) error {
	var path string
	if err := w.input("Original Terraform root directory", &path); err != nil {
		return err
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return migration.ErrInputs
	}
	path, err = filepath.Abs(resolved)
	if err != nil {
		return err
	}
	m.Directory = filepath.Base(path)
	if err = w.input("New Atmos component name", &m.Directory); err != nil {
		return err
	}
	w.session.Originals = append(w.session.Originals, migration.Original{Path: path, Directory: m.Directory, Unit: m.Unit, Component: m.Component})
	return nil
}

func (w *wizard) pinned(source *bootstrap.MigrationSource) bool {
	pin, _ := source.MigrationTrust()
	return source.Source == w.session.Source && source.Host() == w.session.Host && pin == w.session.Pin
}

func (w *wizard) preview(p *migration.Plan) {
	d := p.Destination
	w.note("\nReview %s on %s using %s. Destination %s.", p.Organization, p.Endpoint, d.Engine, d.Backend)
	if d.Backend == "s3" {
		w.note("Bucket %q in %q, account %q, profile %q, final copy %t.", d.Bucket, d.Region, d.ExpectedAccount, d.Profile, d.Final)
	}
	for j := range p.Targets {
		t := &p.Targets[j]
		w.note("\n%s (%s), version %s → %s", t.Selection.Name, t.Selection.ID, t.Selection.Revision, t.Key)
		w.note("  %s, source SHA-256 %s", t.Method, t.Fingerprint)
		if t.State != nil {
			w.note("  Identity %s, serial %d, lineage %q", t.Identity, t.State.Serial, t.State.Lineage)
		}
		for _, name := range t.CopyFiles {
			w.note("  Copy %q", name)
		}
		for _, edit := range t.Adjustments {
			w.note("  %q", edit)
		}
		for _, addr := range t.Addresses {
			w.note("  Import %q", addr)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(p.Files)) {
		w.note("\n%s\n%s", name, p.Files[name])
	}
}

func migrationCount(n int, label string) string {
	if n != 1 {
		label += "s"
	}
	return fmt.Sprintf("%d %s", n, label)
}
