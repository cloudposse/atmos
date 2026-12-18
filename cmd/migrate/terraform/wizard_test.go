package terraform

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/muesli/termenv"

	"github.com/cloudposse/atmos/cmd/migrate"
	core "github.com/cloudposse/atmos/pkg/migration"
	"github.com/cloudposse/atmos/pkg/ui"

	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/config/homedir"
	"github.com/cloudposse/atmos/pkg/migration/protocol"
	migration "github.com/cloudposse/atmos/pkg/migration/terraform"
	adoption "github.com/cloudposse/atmos/pkg/migration/terraform/protocol"
	"github.com/cloudposse/atmos/pkg/plugin/bootstrap"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/telemetry"
)

func prompts(t *testing.T, base string, answers ...string) (*wizard, *bytes.Buffer) {
	t.Helper()
	cfg := &schema.AtmosConfiguration{BasePath: base}
	cmd := migrate.NewCommand(cfg, Adapter())
	cmd.SetContext(t.Context())
	require.NoError(t, cmd.Flags().Set("accessible", "true"))
	// Each field reads a single line, just as when a user types at the prompt.
	var lines []io.Reader
	for _, answer := range answers {
		lines = append(lines, strings.NewReader(answer+"\n"))
	}
	cmd.SetIn(io.MultiReader(lines...))
	out := new(bytes.Buffer)
	cmd.SetErr(out)
	cmd.SetOut(out)
	return &wizard{cmd: cmd, cfg: cfg, base: base, options: migrationFlags{interactive: true, project: guidedProject}}, out
}

func checkWizard(t *testing.T, dir string, executable []byte) {
	t.Helper()
	defer telemetry.RestoreCIEnvVars(telemetry.PreserveCIEnvVars())
	home, base, src := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	homedir.Reset()
	t.Cleanup(homedir.Reset)
	loginDir := fixtureLoginDir(t, home)
	require.NoError(t, os.MkdirAll(loginDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(loginDir, "credentials.tfrc.json"), []byte(`{"credentials":{"app.terraform.io":{"token":"synthetic-read-token"}}}`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(src, "main.tf"), []byte("terraform {}\n"), 0o600))
	payload := []byte(`{"serial":1,"lineage":"abc"}`)
	if os.Getenv("ATMOS_MIGRATION_E2E") == "1" {
		payload = seedLocal(t, src)
	}
	var meta struct {
		Serial  int64  `json:"serial"`
		Lineage string `json:"lineage"`
	}
	require.NoError(t, json.Unmarshal(payload, &meta))
	data, err := json.Marshal(meta)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "snapshot.meta"), data, 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "snapshot"), payload, 0o600))
	path, err := filepath.EvalSymlinks(dir)
	require.NoError(t, err)
	for _, answers := range [][]string{{filepath.Join(base, "missing")}, {path, "app.terraform.io", "wrong", "n"}, {path, "app.terraform.io", strings.Repeat("a", 64), "y"}} {
		w, _ := prompts(t, base, answers...)
		require.Error(t, migrate.RunGuide(w.cmd, w.cfg, Adapter()))
		require.NoFileExists(t, filepath.Join(home, ".config", "atmos", "migration.json"))
	}
	w, out := prompts(t, base, path, "app.terraform.io", fmt.Sprintf("%x", sha256.Sum256(executable)), "y", "1", "2", "0", "0", "1", "1", src, "payments", "n")
	require.ErrorIs(t, migrate.RunGuide(w.cmd, w.cfg, Adapter()), migrate.ErrPaused, out.String())
	require.Contains(t, out.String(), "Run reviewed configuration")
	require.NotContains(t, out.String(), "synthetic-read-token")
	require.NoFileExists(t, filepath.Join(base, "atmos.yaml"))
	w, out = prompts(t, base, "y", "n")
	require.ErrorIs(t, migrate.RunGuide(w.cmd, w.cfg, Adapter()), migrate.ErrPaused, out.String())
	require.Contains(t, out.String(), "No saved approval")
	require.Contains(t, out.String(), "Run reviewed configuration")
	w, out = prompts(t, base, "n")
	require.ErrorIs(t, migrate.RunGuide(w.cmd, w.cfg, Adapter()), migrate.ErrPaused)
	require.NotContains(t, out.String(), "Discovering")
	w, out = prompts(t, base, "1")
	w.cmd.SetArgs([]string{"discover", "hcp", "--interactive", "--accessible", "--project", "chosen"})
	require.NoError(t, w.cmd.ExecuteContext(t.Context()), out.String())
	require.Contains(t, out.String(), "ws-z")
	checkAutomation(t, w)

	if os.Getenv("ATMOS_MIGRATION_E2E") == "1" {
		w, out = prompts(t, base, "y", "y", "y")
		require.NoError(t, migrate.RunGuide(w.cmd, w.cfg, Adapter()), out.String())
		require.Contains(t, out.String(), "1 zero-change plan")
		w, out = prompts(t, base, "y", "y")
		require.NoError(t, migrate.RunGuide(w.cmd, w.cfg, Adapter()), out.String())
		require.Contains(t, out.String(), "fresh readback and isolated engine plan only")
	}
}

func seedLocal(t *testing.T, src string) []byte {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(src, "main.tf"), []byte(`resource "terraform_data" "payments" {}`), 0o600))
	var data []byte
	for _, args := range [][]string{{"init", "-input=false"}, {"import", "-input=false", "terraform_data.payments", "dev-id"}, {"state", "pull"}} {
		c := exec.CommandContext(t.Context(), "terraform", args...)
		c.Dir = src
		c.Env = []string{"HOME=" + t.TempDir(), "CHECKPOINT_DISABLE=1"}
		var err error
		data, err = c.Output()
		require.NoError(t, err)
	}
	return data
}

func TestReviewAndRecovery(t *testing.T) {
	w, out := prompts(t, t.TempDir(), "n")
	p := &migration.Plan{Destination: migration.Destination{Backend: "s3", Final: true}, Targets: []migration.Target{{Selection: adoption.Selection{ID: "ws-one"}, Key: "one"}, {Selection: adoption.Selection{ID: "ws-two"}, Key: "two"}}, Failed: []string{"ws-three"}}
	r := &migration.Run{Current: "ws-two"}
	progressReporter(w.cmd, r)
	r.Progress("ws-one", "one", "copied")
	require.ErrorIs(t, w.options.report(w.cmd, p, r, migration.ErrChanged), migration.ErrChanged)
	for _, s := range []string{"copied", "failed", "retry_command", "Atmos never unlocks", "ws-three"} {
		require.Contains(t, out.String(), s)
	}
	require.ErrorIs(t, w.adopt(p, r), migrate.ErrPaused)
	require.False(t, r.LockSource)
	p.Failed = nil
	for _, step := range []string{"rehearse", "verify"} {
		out.Reset()
		w.cmd.Use = step
		require.NoError(t, w.options.report(w.cmd, p, r, nil))
		require.Contains(t, out.String(), `"exit_verified":false`)
		require.NotContains(t, out.String(), "retry_command")
	}
}

func TestGuidedReviewBoundaries(t *testing.T) {
	base := t.TempDir()
	w, out := prompts(t, base, "payments", "y")
	require.NoError(t, w.s3())
	require.True(t, w.options.dest.Final)
	w.session = &migration.Session{Observed: "old", Phase: "copying"}
	require.ErrorIs(t, w.checkpoint(&migration.Plan{Digest: "new"}), migration.ErrChanged)
	require.Contains(t, out.String(), "Prior review is invalid")
	require.ErrorIs(t, w.organization(nil, &core.Inventory{}), migrate.ErrMigrationScope)
	_, err := migrate.NewGuide(w.cmd, w.cfg, &migrate.Checkpoint{}).PickSource(nil)
	require.Error(t, err)
	require.Equal(t, "2 plans", migrationCount(2, "plan"))
	src := t.TempDir()
	w, out = prompts(t, base, src, "app", "item-123")
	w.session = &migration.Session{}
	target := migration.Target{Selection: adoption.Selection{ID: "std"}, Addresses: []string{"example.app"}, Adjustments: []string{"backend removed"}}
	m, err := w.mapping(&target)
	require.NoError(t, err)
	require.Equal(t, []migration.Import{{Address: "example.app", ID: "item-123"}}, m.Imports)
	w.preview(&migration.Plan{Destination: migration.Destination{Backend: "s3"}, Targets: []migration.Target{target}})
	require.Contains(t, out.String(), "backend removed")
	require.NotContains(t, out.String(), "item-123")
	w, out = prompts(t, base, "")
	require.ErrorIs(t, w.input("Required", new(string)), migrate.ErrPaused)
	require.Contains(t, out.String(), "Required")
	w, _ = prompts(t, base, filepath.Join(base, "missing"))
	require.ErrorIs(t, w.original(&m), migration.ErrInputs)
}

func TestInvalidMigrationOptions(t *testing.T) {
	cfg := &schema.AtmosConfiguration{BasePath: t.TempDir()}
	for _, args := range [][]string{{"--no-input"}, {"plan", "--parallel", "5"}, {"plan", "--project", "missing"}, {"list", "--project", "missing"}, {"discover", "hcp", "--project", "../unsafe"}} {
		_, err := runAssessment(t, cfg, args...)
		require.Error(t, err, args)
	}
}

func checkAutomation(t *testing.T, w *wizard) {
	t.Helper()
	cfg := w.cfg
	args := []string{"plan", "--project", "chosen", "--backend", "local", "--workspace", "ws-z"}
	out, err := runAssessment(t, cfg, append(args, "--metadata-only")...)
	require.NoError(t, err)
	require.Contains(t, out, "ws-z")
	require.Contains(t, out, `"project":"chosen"`)
	for _, extra := range [][]string{{"--inputs", "missing"}, {"--host", "unknown.invalid"}, {"--interactive", "--token-stdin"}, {"--metadata-only", "--history"}, {"--all-workspaces"}, {"--workspace", "missing"}} {
		_, err = runAssessment(t, cfg, append(args, extra...)...)
		require.Error(t, err, extra)
	}
	_, err = runAssessment(t, cfg, "discover", "hcp", "--token-stdin", "--interactive")
	require.ErrorIs(t, err, migrate.ErrMigrationScope)
	inv, err := core.Load(cfg.BasePath, "chosen")
	require.NoError(t, err)
	w.options.expectedPin = "changed"
	_, err = w.options.fetch(w.cmd, cfg, (*migration.Inventory)(inv))
	require.ErrorIs(t, err, bootstrap.ErrMigrationTrust)
	w.options.expectedPin = ""
	inv.Endpoint = "https://unexpected.invalid"
	_, err = w.options.fetch(w.cmd, cfg, (*migration.Inventory)(inv))
	require.ErrorIs(t, err, migration.ErrChanged)
	inv.Source.Name = "missing"
	_, err = w.options.fetch(w.cmd, cfg, (*migration.Inventory)(inv))
	require.ErrorIs(t, err, migrate.ErrUnknownSource)
	sources, err := bootstrap.MigrationSources(t.Context(), cfg)
	require.NoError(t, err)
	require.Len(t, sources, 1)
	pick, _ := prompts(t, w.base, "2")
	_, err = migrate.NewGuide(pick.cmd, pick.cfg, nil).PickSource([]bootstrap.MigrationSource{sources[0], sources[0]})
	require.NoError(t, err)
	pick.session = &migration.Session{Source: inv.Source}
	_, err = migrate.NewGuide(pick.cmd, pick.cfg, &migrate.Checkpoint{Source: inv.Source}).PickSource(sources)
	require.ErrorIs(t, err, bootstrap.ErrMigrationTrust)
}

func TestGuidedSelectionAndCancellation(t *testing.T) {
	defer telemetry.RestoreCIEnvVars(telemetry.PreserveCIEnvVars())
	base := t.TempDir()
	w, _ := prompts(t, base, "2", "bucket", "us-east-1", "000000000000", "1", "profile", "n")
	w.session = &migration.Session{}
	i := &migration.Inventory{}
	require.NoError(t, w.settings(i))
	require.Equal(t, "profile", w.session.Destination.Profile)
	require.False(t, w.session.Destination.Final)
	w.options.filter.Deployments.IDs = []string{"std"}
	w.cmd.SetIn(strings.NewReader("dev\n"))
	require.NoError(t, w.s3())
	w.options.filter.Workspaces.All = true
	require.NoError(t, w.options.choose(w.cmd, i))
	require.ErrorIs(t, w.organization(nil, &core.Inventory{Report: protocol.Report{Units: []protocol.Unit{{Kind: "organizations", Name: "other"}}}}), migrate.ErrMigrationScope)
	_, err := w.prepare(i, nil)
	require.Error(t, err)
	w.options.dest = migration.Destination{Backend: "local", Engine: "terraform"}
	w.options.filter = migration.Selection{Workspaces: migration.Filter{All: true}}
	i.Units = []protocol.Unit{{Kind: "workspaces", ID: "empty", Name: "empty", NoState: true}}
	_, err = w.prepare(i, nil)
	require.ErrorIs(t, err, migration.ErrSelection)
	require.NoError(t, os.WriteFile(filepath.Join(base, "atmos.yaml"), []byte("["), 0o600))
	require.Error(t, w.assess(i, true))
	require.Error(t, w.assess(i, false))
	require.Error(t, w.verify(&migration.Plan{}, nil))
	w.cmd.SetIn(io.MultiReader(strings.NewReader("y\n"), strings.NewReader("n\n")))
	r := &migration.Run{}
	require.ErrorIs(t, w.adopt(&migration.Plan{Destination: migration.Destination{Final: true}}, r), migrate.ErrPaused)
	require.True(t, r.LockSource)
	require.NoDirExists(t, filepath.Join(base, "components"))
}

func TestAutomationExecutionGuards(t *testing.T) {
	w, out := prompts(t, t.TempDir())
	p := &migration.Plan{Digest: "reviewed", MetadataOnly: true}
	w.options.approve = p.Digest
	for _, step := range []string{"adopt", "verify", "rehearse"} {
		w.cmd.Use = step
		w.options.dest = migration.Destination{Backend: "local", Engine: "terraform"}
		require.ErrorIs(t, w.options.execute(w.cmd, w.cfg, p, w.base, nil), migration.ErrChanged)
		require.Contains(t, out.String(), "exit_verified")
	}
	w.options.dest = migration.Destination{}
	w.cmd.Use = "adopt"
	require.ErrorIs(t, w.options.execute(w.cmd, w.cfg, p, w.base, nil), migration.ErrTarget)
	require.NoDirExists(t, filepath.Join(w.base, ".atmos"))
}

func TestPausedOrInvalidExecution(t *testing.T) {
	base := t.TempDir()
	p := &migration.Plan{Digest: "reviewed", Destination: migration.Destination{Backend: "local", Engine: "terraform"}, Targets: []migration.Target{{Selection: adoption.Selection{ID: "ws"}}}}
	w, out := prompts(t, base, "y")
	w.session = &migration.Session{Phase: "verified", Observed: p.Digest}
	require.ErrorIs(t, w.review(p, func(context.Context, *adoption.Request) (*adoption.Evidence, error) { return nil, migration.ErrChanged }), migration.ErrChanged)
	require.Contains(t, out.String(), "fresh readback")
	require.NotContains(t, out.String(), "Verified 1")
	w.cmd.SetIn(strings.NewReader("n\n"))
	require.ErrorIs(t, w.review(p, nil), migrate.ErrPaused)
	w.session.Phase = "copying"
	w.session.Observed = "different"
	require.ErrorIs(t, w.review(p, nil), migration.ErrChanged)
	w.cmd.SetIn(strings.NewReader("y\n"))
	p.MetadataOnly = true
	require.ErrorIs(t, w.adopt(p, &migration.Run{Approve: p.Digest}), migration.ErrChanged)
	require.NoFileExists(t, filepath.Join(base, "atmos.yaml"))
	w.cmd.SetIn(strings.NewReader("y\n"))
	require.ErrorIs(t, w.rehearse(p, nil), migration.ErrChanged)
	p.Destination.Backend = "unknown"
	require.ErrorIs(t, w.verify(p, nil), migration.ErrTarget)
	w.cmd.SetIn(strings.NewReader("y\n"))
	require.ErrorIs(t, w.adopt(p, &migration.Run{}), migration.ErrTarget)
	require.NoDirExists(t, filepath.Join(base, "components"))
}

func TestMissingWizardInput(t *testing.T) {
	w, _ := prompts(t, t.TempDir(), "")
	_, err := migrate.NewGuide(w.cmd, w.cfg, nil).Setup()
	require.ErrorIs(t, err, migrate.ErrPaused)
	w.session = &migration.Session{}
	w.cmd.SetIn(strings.NewReader("\n"))
	_, err = w.mapping(&migration.Target{})
	require.ErrorIs(t, err, migrate.ErrPaused)
	w.session.Originals = []migration.Original{{Unit: "deployment", Directory: "app"}}
	w.cmd.SetIn(strings.NewReader("\n"))
	_, err = w.mapping(&migration.Target{Selection: adoption.Selection{ID: "deployment"}, Addresses: []string{"example.app"}})
	require.ErrorIs(t, err, migrate.ErrPaused)
	require.NoError(t, w.session.Save(w.base))
	require.ErrorIs(t, migrate.RunGuide(w.cmd, w.cfg, Adapter()), core.ErrInvalid)
}

func TestMigrationFlagDiagnostics(t *testing.T) {
	cfg := &schema.AtmosConfiguration{BasePath: t.TempDir()}
	for _, tc := range []struct{ args, want string }{
		{"--parallel 5", "--parallel must be between 1 and 4"},
		{"--parallel 0", "--parallel must be between 1 and 4"},
		{"--workspace w --all-workspaces", "--workspace or --all-workspaces"},
		{"--stack-id s --all-stacks", "--stack-id or --all-stacks"},
		{"--deployment d --all-deployments", "--deployment or --all-deployments"},
		{"--all-stacks", "--deployment"},
		{"--all-deployments", "--stack-id"},
		{"--metadata-only --history", "--history"},
	} {
		_, err := runAssessment(t, cfg, strings.Fields("plan "+tc.args)...)
		require.ErrorContains(t, err, tc.want)
	}
}

func TestKeyProgress(t *testing.T) {
	w, out := prompts(t, t.TempDir())
	var stderr bytes.Buffer
	w.cmd.SetErr(&stderr)
	r := &migration.Run{Current: "unit", CurrentKey: "second"}
	progressReporter(w.cmd, r)
	r.Progress("unit", "first", "verified")
	r.Progress("unit", "second", "checking")
	p := &migration.Plan{}
	for _, key := range []string{"first", "second", "third"} {
		p.Targets = append(p.Targets, migration.Target{Selection: adoption.Selection{ID: "unit"}, Key: key})
	}
	require.ErrorIs(t, w.options.report(w.cmd, p, r, migration.ErrVerify), migration.ErrVerify)
	require.Equal(t, "unit first verified\nunit second checking\n", stderr.String())
	var summary struct{ Outcomes []result }
	require.NoError(t, json.Unmarshal(out.Bytes(), &summary))
	require.Equal(t, []result{{"unit", "first", "verified"}, {"unit", "second", "failed"}, {"unit", "third", "pending"}}, summary.Outcomes)
}

func TestThemedProgress(t *testing.T) {
	old := ui.GetColorProfile()
	t.Cleanup(func() { ui.SetColorProfile(old) })
	ui.SetColorProfile(termenv.TrueColor)
	w, out := prompts(t, t.TempDir())
	require.NoError(t, w.cmd.Flags().Set("accessible", "false"))
	var stderr bytes.Buffer
	w.cmd.SetErr(&stderr)
	r := &migration.Run{}
	progressReporter(w.cmd, r)
	r.Progress("unit", "key", "rehearsing")
	r.Progress("unit", "key", "rehearsed")
	lines := strings.Split(strings.TrimSpace(stderr.String()), "\n")
	require.Len(t, lines, 2)
	for _, line := range lines {
		require.Contains(t, line, "\x1b[")
	}
	require.NotEqual(t, strings.Split(lines[0], "rehears")[0], strings.Split(lines[1], "rehears")[0])
	require.Equal(t, "rehearsed", r.Status["key"])
	require.Empty(t, out.String())
}
