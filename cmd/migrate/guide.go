package migrate

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/charmbracelet/huh"
	"github.com/charmbracelet/lipgloss"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"golang.org/x/term"

	"github.com/cloudposse/atmos/pkg/filesystem"
	"github.com/cloudposse/atmos/pkg/migration"
	"github.com/cloudposse/atmos/pkg/plugin/bootstrap"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/telemetry"
	"github.com/cloudposse/atmos/pkg/terminal"
)

var (
	errTerminal = errors.New("guided migration requires an interactive terminal. Use migrate discover and migrate plan for automation")
	ErrPaused   = errors.New("migration stopped without further approval. Run atmos migrate to review again")
)

const guidedProject = "guided"

// Adapter binds a source capability to a host implementation. A plugin can
// describe an adapter, but cannot provide executable host commands.
type Adapter struct {
	Login    func(string) (string, error)
	Name     string
	Commands func(*schema.AtmosConfiguration) []*cobra.Command
	Resume   func(string) (*Checkpoint, error)
	Guide    func(*cobra.Command, *schema.AtmosConfiguration, *bootstrap.MigrationSource) error
}

type Checkpoint struct {
	Source                         migration.Source
	Pin, Host, Organization, Phase string
}

var ErrUnsupportedAdapter = errors.New("this assessment has no compatible adoption adapter, use migrate list to inspect it")

type Guide struct {
	cmd     *cobra.Command
	cfg     *schema.AtmosConfiguration
	base    string
	session *Checkpoint
}

func NewGuide(cmd *cobra.Command, cfg *schema.AtmosConfiguration, previous *Checkpoint) *Guide {
	return &Guide{cmd: cmd, cfg: cfg, base: bootstrap.ProjectDirectory(cfg), session: previous}
}

func guidedMigration(parent *cobra.Command, cfg *schema.AtmosConfiguration, adapters []Adapter) {
	parent.Short = "Assess a source and guide supported migrations"
	parent.Args = cobra.NoArgs
	parent.Flags().BoolP("interactive", "i", true, "Run the migration wizard")
	parent.Flags().Bool("defaults", false, "Use defaults without prompting")
	parent.Flags().Bool("state-only", false, "Export workspace state without generating Atmos configuration")
	parent.Flags().Bool("no-input", false, "Disable the interactive migration")
	_ = parent.Flags().MarkHidden("no-input")
	parent.RunE = func(cmd *cobra.Command, _ []string) error {
		interactive, _ := cmd.Flags().GetBool("interactive")
		if !interactive || PromptsDisabled(cmd) || telemetry.IsCI() || !term.IsTerminal(int(os.Stdin.Fd())) {
			return errTerminal
		}
		return RunGuide(cmd, cfg, adapters...)
	}
}

// PromptsDisabled reports whether the caller asked to use defaults or the legacy no-input flag.
func PromptsDisabled(cmd *cobra.Command) bool {
	defaults, _ := cmd.Flags().GetBool("defaults")
	noInput, _ := cmd.Flags().GetBool("no-input")
	return defaults || noInput
}

func (w *Guide) note(format string, args ...any) {
	GuidedNotice(w.cmd, GuidedInfo, format, args...)
}

func (w *Guide) input(title string, value *string) error {
	if err := Ask(w.cmd, huh.NewInput().Title(title).Value(value)); err != nil {
		return err
	}
	if strings.TrimSpace(*value) == "" {
		return ErrPaused
	}
	return nil
}

func (w *Guide) confirm(title string) error {
	var yes bool
	if err := Ask(w.cmd, huh.NewConfirm().Title(title).Affirmative("Continue").Negative("Stop").Value(&yes)); err != nil {
		return err
	}
	if !yes {
		return ErrPaused
	}
	return nil
}

// RunGuide selects a trusted source before asking for any adoption settings.
func RunGuide(cmd *cobra.Command, cfg *schema.AtmosConfiguration, adapters ...Adapter) error {
	cfg = guidedConfiguration(cmd, cfg)
	w := NewGuide(cmd, cfg, nil)
	w.note("Migration destination directory %q", filesystem.DisplayPath(w.base))
	if err := w.resume(adapters); err != nil {
		return err
	}
	source, err := w.source()
	if err != nil {
		return err
	}
	if a := registry(adapters).lookup(source.Adapter); a != nil {
		return a.Guide(cmd, cfg, source)
	}
	if source.Adapter != "" {
		return ErrUnsupportedAdapter
	}
	var scope string
	if err = w.input("Discovery organization", &scope); err != nil {
		return err
	}
	w.note("Discovery only. Saving the assessment under project %q.", guidedProject)
	if !migration.ValidID(scope) {
		return ErrMigrationScope
	}
	if err = source.SelectHost(source.Host()); err != nil {
		return err
	}
	d := migrationDiscovery{cmd: cmd, cfg: cfg, source: source}
	return d.run(scope, guidedProject)
}

// A config inherited from a parent repository must not choose the write
// destination for an otherwise fresh directory.
func guidedConfiguration(cmd *cobra.Command, cfg *schema.AtmosConfiguration) *schema.AtmosConfiguration {
	if cmd.Flags().Changed("config") || cmd.Flags().Changed("config-path") || cmd.Flags().Changed("config-dir") || cmd.Flags().Changed("base-path") || hasExplicitMigrationEnvironment() {
		return cfg
	}
	cwd, err := os.Getwd()
	if err != nil {
		return cfg
	}
	parent := bootstrap.ProjectDirectory(cfg)
	rel, err := filepath.Rel(parent, cwd)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return cfg
	}
	local := *cfg
	local.BasePath = cwd
	local.BasePathConfigDir = cwd
	return &local
}

func hasExplicitMigrationEnvironment() bool {
	env := viper.New()
	for _, key := range []string{"ATMOS_CLI_CONFIG_PATH", "ATMOS_BASE_PATH", "ATMOS_CONFIG", "ATMOS_CONFIG_PATH"} {
		if env.BindEnv(key, key) == nil && env.GetString(key) != "" {
			return true
		}
	}
	return false
}

func (adapters registry) lookup(name string) *Adapter {
	for i := range adapters {
		if name != "" && adapters[i].Name == name {
			return &adapters[i]
		}
	}
	return nil
}

func (w *Guide) resume(adapters []Adapter) error {
	for _, a := range adapters {
		previous, err := a.Resume(w.base)
		if err != nil {
			return err
		}
		if previous == nil {
			continue
		}
		if w.session != nil || previous.Source.Adapter != a.Name {
			return ErrUnsupportedAdapter
		}
		w.session = previous
	}
	if previous := w.session; previous != nil {
		w.note("Saved %s assessment for %q on %q. Checkpoint %s. No saved approval.", previous.Source.Name, previous.Organization, previous.Host, previous.Phase)
		if err := w.confirm("Resume these choices and recheck the source?"); err != nil {
			return err
		}
	}
	return nil
}

func (w *Guide) source() (*bootstrap.MigrationSource, error) {
	items, err := bootstrap.MigrationSources(w.cmd.Context(), w.cfg)
	if err != nil {
		return nil, err
	}
	return w.PickSource(items)
}

func (w *Guide) PickSource(items []bootstrap.MigrationSource) (*bootstrap.MigrationSource, error) {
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
		label := items[j].Name
		if host := items[j].Host(); host != "" {
			label += " on " + host
		}
		options = append(options, huh.NewOption(label, j))
	}
	if w.session != nil {
		return nil, bootstrap.ErrMigrationTrust
	}
	if len(options) == 0 {
		return w.Setup()
	}
	index := options[0].Value
	if len(options) > 1 {
		if err := Ask(w.cmd, huh.NewSelect[int]().Title("Trusted migration source").Options(options...).Value(&index)); err != nil {
			return nil, err
		}
	}
	return &items[index], nil
}

func (w *Guide) Setup() (*bootstrap.MigrationSource, error) {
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
	if host != "" {
		if err = w.input("Credential host", &host); err != nil {
			return nil, err
		}
	}
	if err = w.input("Independently verified executable SHA-256", &hash); err != nil {
		return nil, err
	}
	w.note("Trust %q at %q. SHA-256 %q", source.Name, filesystem.DisplayPath(path), hash)
	if host != "" {
		w.note("Grant login for %q only.", host)
	}
	if err = w.confirm("Create your private plugin policy?"); err != nil {
		return nil, err
	}
	if err = source.PinMigrationPackage(host, hash); err != nil {
		return nil, err
	}
	return &source, nil
}

func (w *Guide) pinned(source *bootstrap.MigrationSource) bool {
	pin, _ := source.MigrationTrust()
	return source.Source == w.session.Source && source.Host() == w.session.Host && pin == w.session.Pin
}

// PlainPrompts reports whether prompts should render without redrawing.
func PlainPrompts(cmd *cobra.Command) bool {
	env := viper.New()
	return !terminal.IsTTYWriter(cmd.ErrOrStderr()) || (env.BindEnv("TERM") == nil && env.GetString("TERM") == "dumb")
}

func Ask(cmd *cobra.Command, field huh.Field) error {
	alignMigrationConfirm(field)
	return huh.NewForm(huh.NewGroup(field)).WithAccessible(PlainPrompts(cmd)).WithInput(cmd.InOrStdin()).WithOutput(cmd.ErrOrStderr()).RunWithContext(cmd.Context())
}

func alignMigrationConfirm(field huh.Field) {
	if confirm, ok := field.(*huh.Confirm); ok {
		confirm.WithButtonAlignment(lipgloss.Left)
	}
}

func Options(i *migration.Inventory, kind string, parents []string) []huh.Option[string] {
	var options []huh.Option[string]
	for idx := range i.Units {
		u := &i.Units[idx]
		if u.Kind != kind || len(parents) != 0 && !slices.Contains(parents, u.Parent) {
			continue
		}
		value := u.ID
		if kind == "organizations" {
			value = u.Name
		}
		options = append(options, huh.NewOption(u.Name+" ("+u.ID+") "+u.Parent, value))
	}
	return options
}
