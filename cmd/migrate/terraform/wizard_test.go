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
	errUtils "github.com/cloudposse/atmos/errors"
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
	localWizard := os.Getenv("ATMOS_MIGRATION_LOCAL_E2E") == "1" || os.Getenv("ATMOS_MIGRATION_E2E") == "1"
	if localWizard {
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
	w, out := prompts(t, base, path, "app.terraform.io", fmt.Sprintf("%x", sha256.Sum256(executable)), "y", "1", "2", "0", "0", "1", "1", "1", src, "payments", "dev", "n")
	require.ErrorIs(t, migrate.RunGuide(w.cmd, w.cfg, Adapter()), migrate.ErrPaused, out.String())
	require.Contains(t, out.String(), "Run reviewed configuration")
	require.Contains(t, out.String(), "Saved source inventory for acme")
	require.Contains(t, out.String(), "Prepared the file and state preview.")
	require.NotContains(t, out.String(), "synthetic-read-token")
	require.NoFileExists(t, filepath.Join(base, "atmos.yaml"))
	w, out = prompts(t, base, "y")
	require.NoError(t, w.cmd.Flags().Set("state-only", "true"))
	require.ErrorIs(t, migrate.RunGuide(w.cmd, w.cfg, Adapter()), migration.ErrCollision, out.String())
	w, out = prompts(t, base, "y", "n")
	require.ErrorIs(t, migrate.RunGuide(w.cmd, w.cfg, Adapter()), migrate.ErrPaused, out.String())
	require.Contains(t, out.String(), "No saved approval")
	require.Contains(t, out.String(), "stacks/deploy/dev.yaml")
	require.Contains(t, out.String(), "Run reviewed configuration")
	w, out = prompts(t, base, "n")
	require.ErrorIs(t, migrate.RunGuide(w.cmd, w.cfg, Adapter()), migrate.ErrPaused)
	require.NotContains(t, out.String(), "Discovering")
	w, out = prompts(t, base, "1")
	w.cmd.SetArgs([]string{"discover", "hcp", "--interactive", "--project", "chosen"})
	require.NoError(t, w.cmd.ExecuteContext(t.Context()), out.String())
	require.Contains(t, out.String(), "ws-z")
	checkAutomation(t, w)

	if localWizard {
		w, out = prompts(t, base, "y", "y", "y")
		require.NoError(t, migrate.RunGuide(w.cmd, w.cfg, Adapter()), out.String())
		require.Contains(t, out.String(), "1 zero-change plan")
		require.Contains(t, out.String(), "→ .atmos/states/dev/payments/terraform.tfstate")
		require.Contains(t, out.String(), "atmos terraform plan payments -s dev")
		w, out = prompts(t, base, "y", "1", "y")
		require.NoError(t, migrate.RunGuide(w.cmd, w.cfg, Adapter()), out.String())
		require.Contains(t, out.String(), "fresh readback and isolated engine plan only")
		priorState, err := filepath.Glob(filepath.Join(base, ".atmos", "states", "dev", "payments", "terraform.tfstate"))
		require.NoError(t, err)
		require.Len(t, priorState, 1)
		originalState, err := os.ReadFile(priorState[0])
		require.NoError(t, err)
		w, out = prompts(t, base, "y", "2", src, "payments-next", "dev-next", "y", "y")
		require.NoError(t, migrate.RunGuide(w.cmd, w.cfg, Adapter()), out.String())
		require.Contains(t, out.String(), "1 zero-change plan")
		require.FileExists(t, filepath.Join(base, "stacks", "deploy", "dev.yaml"))
		require.FileExists(t, filepath.Join(base, "stacks", "deploy", "dev-next.yaml"))
		archived, err := filepath.Glob(filepath.Join(base, ".atmos", "migrations", "guided", "evaluation-*.json"))
		require.NoError(t, err)
		require.Len(t, archived, 1)
		unchanged, err := os.ReadFile(priorState[0])
		require.NoError(t, err)
		require.Equal(t, originalState, unchanged)
		newState, err := filepath.Glob(filepath.Join(base, ".atmos", "states", "dev-next", "payments-next", "terraform.tfstate"))
		require.NoError(t, err)
		require.Len(t, newState, 1)
		w, out = prompts(t, base, "y", "3", "n")
		require.ErrorIs(t, migrate.RunGuide(w.cmd, w.cfg, Adapter()), migrate.ErrPaused, out.String())
		require.Contains(t, out.String(), "Update the generated stack and backend files when you export state again")
		w, out = prompts(t, base, "y", "3", "y", "y", "y")
		require.NoError(t, migrate.RunGuide(w.cmd, w.cfg, Adapter()), out.String())
		require.Contains(t, out.String(), "Update the generated stack and backend files when you export state again")
		require.Contains(t, out.String(), "1 zero-change plan")
		stateAfter, err := os.ReadFile(newState[0])
		require.NoError(t, err)
		require.Equal(t, originalState, stateAfter)
		w, out = prompts(t, base, "y", "1", "y")
		require.NoError(t, migrate.RunGuide(w.cmd, w.cfg, Adapter()), out.String())
		require.Contains(t, out.String(), "fresh readback and isolated engine plan only")
		checkDeletedEvaluation(t, base)
		checkStateOnlyExport(t, payload)
	}
}

func checkStateOnlyExport(t *testing.T, payload []byte) {
	t.Helper()
	base := t.TempDir()
	w, out := prompts(t, base, "1", "2", "0", "0", "1", "1", "2", "", "n")
	require.ErrorIs(t, migrate.RunGuide(w.cmd, w.cfg, Adapter()), migrate.ErrPaused, out.String())
	require.Contains(t, out.String(), "Write state to the reviewed destination?")
	require.Contains(t, out.String(), "terraform.tfstate")
	require.NoFileExists(t, filepath.Join(base, "terraform.tfstate"))
	require.NotContains(t, out.String(), "Original Terraform root")
	require.NoDirExists(t, filepath.Join(base, ".atmos", "states"))

	w, out = prompts(t, base, "y", "y")
	require.NoError(t, migrate.RunGuide(w.cmd, w.cfg, Adapter()), out.String())
	require.Contains(t, out.String(), "Verified 1 state export.")
	require.NotContains(t, out.String(), "zero-change plan")
	for _, dir := range []string{"components", "stacks"} {
		require.NoDirExists(t, filepath.Join(base, dir))
	}
	require.NoFileExists(t, filepath.Join(base, "atmos.yaml"))
	require.Contains(t, out.String(), "terraform.tfstate")
	data, err := os.ReadFile(filepath.Join(base, "terraform.tfstate"))
	require.NoError(t, err)
	require.Equal(t, payload, data)

	w, out = prompts(t, base, "y", "y")
	require.NoError(t, migrate.RunGuide(w.cmd, w.cfg, Adapter()), out.String())
	require.Contains(t, out.String(), "Verify the exported state?")
}

func checkDeletedEvaluation(t *testing.T, base string) {
	t.Helper()
	component := filepath.Join(base, "components", "terraform", "payments-next")
	stack := filepath.Join(base, "stacks", "deploy", "dev-next.yaml")
	// A user removes the generated configuration but leaves the verified checkpoint and state.
	require.NoError(t, os.RemoveAll(component))
	require.NoError(t, os.Remove(stack))
	w, out := prompts(t, base, "y", "1", "y")
	require.ErrorIs(t, migrate.RunGuide(w.cmd, w.cfg, Adapter()), migration.ErrCollision, out.String())

	w, out = prompts(t, base, "y", "3", "n")
	require.ErrorIs(t, migrate.RunGuide(w.cmd, w.cfg, Adapter()), migrate.ErrPaused, out.String())
	require.Contains(t, out.String(), "Restore the missing stack or component configuration when exporting state again")
	require.Contains(t, out.String(), "components/terraform/payments-next")
	require.Contains(t, out.String(), "stacks/deploy/dev-next.yaml")
	require.Contains(t, out.String(), "Atmos keeps the previous state file")
	require.NoDirExists(t, component)
	require.NoFileExists(t, stack)

	w, out = prompts(t, base, "y", "3", "y", "y", "n")
	require.ErrorIs(t, migrate.RunGuide(w.cmd, w.cfg, Adapter()), migrate.ErrPaused, out.String())
	require.Contains(t, out.String(), "Rehearsal passed.")
	require.Contains(t, out.String(), "Write state and configuration?")
	require.NotContains(t, out.String(), "create storage if needed")
	require.NoDirExists(t, component)
	require.NoFileExists(t, stack)
	saved, err := migration.LoadSession(base)
	require.NoError(t, err)
	require.Equal(t, "verified", saved.Phase)

	w, out = prompts(t, base, "y", "3", "y", "y", "y")
	require.NoError(t, migrate.RunGuide(w.cmd, w.cfg, Adapter()), out.String())
	require.Contains(t, out.String(), "1 zero-change plan")
	require.FileExists(t, filepath.Join(component, "main.tf"))
	require.FileExists(t, filepath.Join(component, "backend.tf.json"))
	require.FileExists(t, stack)

	w, out = prompts(t, base, "y", "1", "y")
	require.NoError(t, migrate.RunGuide(w.cmd, w.cfg, Adapter()), out.String())
	require.Contains(t, out.String(), "fresh readback and isolated engine plan only")

	// Also recover when only the stack was removed, keeping a backup of the old backend.
	backend := filepath.Join(component, "backend.tf.json")
	prior, err := os.ReadFile(backend)
	require.NoError(t, err)
	require.NoError(t, os.Remove(stack))
	w, out = prompts(t, base, "y", "3", "y", "y", "y")
	require.NoError(t, migrate.RunGuide(w.cmd, w.cfg, Adapter()), out.String())
	require.FileExists(t, stack)
	savedBackends, err := filepath.Glob(filepath.Join(base, ".atmos", "migrations", "guided", "replacement-*", "components", "terraform", "payments-next", "backend.tf.json"))
	require.NoError(t, err)
	require.Len(t, savedBackends, 2)
	var restoredBackend bool
	for _, path := range savedBackends {
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		restoredBackend = restoredBackend || bytes.Equal(data, prior)
	}
	require.True(t, restoredBackend, "previous backend should be present in the recovery backups")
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
	progressReporter(w.cmd, r, false)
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
	require.Equal(t, "2 plans", migrationCount(2, "plan", "plans"))
	src := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(src, "main.tf"), []byte("terraform {}"), 0o600))
	w, out = prompts(t, base, src, "app", "dev", "item-123")
	w.session = &migration.Session{}
	target := migration.Target{Selection: adoption.Selection{ID: "std"}, Addresses: []string{"example.app"}, Adjustments: []string{"backend removed"}}
	m, err := w.mapping(&target)
	require.NoError(t, err)
	require.Equal(t, []migration.Import{{Address: "example.app", ID: "item-123"}}, m.Imports)
	require.Equal(t, "dev", m.Stack)
	w.preview(&migration.Plan{Destination: migration.Destination{Backend: "s3"}, Targets: []migration.Target{target}})
	require.Contains(t, out.String(), "backend removed")
	require.NotContains(t, out.String(), "item-123")
	w, out = prompts(t, base, "")
	require.ErrorIs(t, w.input("Required", new(string)), migrate.ErrPaused)
	require.Contains(t, out.String(), "Required")
	w, _ = prompts(t, base, filepath.Join(base, "missing"))
	require.ErrorIs(t, w.original(&m, ""), migration.ErrInputs)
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
	_, badInputs := runAssessment(t, cfg, append(args, "--state-only", "--inputs", "never-read")...)
	require.ErrorIs(t, badInputs, errStateOnlyInputs)
	_, badScope := runAssessment(t, cfg, "plan", "--project", "chosen", "--backend", "local", "--state-only", "--all-stacks", "--all-deployments")
	require.ErrorIs(t, badScope, errStateOnlyWorkspaces)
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
	require.ErrorIs(t, err, migration.ErrInputs)
	w.session.Originals = []migration.Original{{Unit: "deployment", Directory: "app"}}
	w.cmd.SetIn(strings.NewReader("\n"))
	_, err = w.mapping(&migration.Target{Selection: adoption.Selection{ID: "deployment"}, Addresses: []string{"example.app"}})
	require.ErrorIs(t, err, migrate.ErrPaused)
	require.NoError(t, w.session.Save(w.base))
	require.ErrorIs(t, migrate.RunGuide(w.cmd, w.cfg, Adapter()), core.ErrInvalid)
}

func TestInteractivePairing(t *testing.T) {
	var s migration.Selection
	s.Stacks.IDs = []string{"st-dev"}
	require.NoError(t, validateSelectors(&s, true))
	require.ErrorIs(t, validateSelectors(&s, false), errStackScope)
	s.Deployments.All = true
	require.NoError(t, validateSelectors(&s, false))
	s.Stacks.All = true
	require.ErrorIs(t, validateSelectors(&s, true), errStackFlags)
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
	progressReporter(w.cmd, r, false)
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
	t.Setenv("ATMOS_THEME", "atmos")
	old := ui.GetColorProfile()
	t.Cleanup(func() { ui.SetColorProfile(old) })
	ui.SetColorProfile(termenv.TrueColor)
	w, out := prompts(t, t.TempDir())
	var stderr bytes.Buffer
	w.cmd.SetErr(&stderr)
	r := &migration.Run{}
	progressReporter(w.cmd, r, true)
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

func TestUnverifiableSnapshotStopsBeforeAdoptionPrompt(t *testing.T) {
	base := t.TempDir()
	w, out := prompts(t, base)
	p := &migration.Plan{Targets: []migration.Target{{State: &adoption.StateVersion{ID: "sv"}, Identity: "unverifiable"}}}
	require.ErrorIs(t, w.adopt(p, &migration.Run{}), migration.ErrIdentity)
	require.NotContains(t, out.String(), "Provision")
	require.NoDirExists(t, filepath.Join(base, ".atmos"))
}

func TestStaleLocalCopyCanStartFreshReview(t *testing.T) {
	base := t.TempDir()
	w, out := prompts(t, base, "y")
	w.session = &migration.Session{Observed: "old", Phase: "copying", Destination: migration.Destination{Backend: "local"}}
	require.NoError(t, w.session.Save(base))
	require.NoError(t, w.checkpoint(&migration.Plan{Digest: "fresh"}))
	require.Contains(t, out.String(), "Start a fresh review")
	require.Equal(t, "review", w.session.Phase)
	require.Equal(t, "fresh", w.session.Observed)

	w, out = prompts(t, base, "y")
	w.session = &migration.Session{Observed: "old", Phase: "copying", Destination: migration.Destination{Backend: "local"}}
	require.NoError(t, os.WriteFile(filepath.Join(base, ".atmos", "migrations", "guided", "receipt-test"), nil, 0o600))
	require.ErrorIs(t, w.checkpoint(&migration.Plan{Digest: "fresh"}), migration.ErrChanged)
	require.NotContains(t, out.String(), "Start a fresh review")
	require.Equal(t, "old", w.session.Observed)
}

func TestGuidedProgressPreservesAccessibleOutput(t *testing.T) {
	w, out := prompts(t, t.TempDir())
	run := &migration.Run{}
	err := runGuidedProgress(w.cmd, run, "Rehearsing migration", func(ctx context.Context, run *migration.Run) error {
		require.Equal(t, w.cmd.Context(), ctx)
		run.Progress("ws", "key", "rehearsing")
		run.Progress("ws", "key", "rehearsed")
		return migration.ErrVerify
	}, nil)
	require.ErrorIs(t, err, migration.ErrVerify)
	require.Equal(t, "ws key rehearsing\nws key rehearsed\n", out.String())
	require.Equal(t, "rehearsed", run.Status["key"])
}

func TestWriteProgressNamesDestination(t *testing.T) {
	require.Equal(t, "Writing state to `.atmos/states/dev.tfstate`", writeProgressLabel(&migration.Destination{Backend: "local"}, ".atmos/states/dev.tfstate"))
	require.Equal(t, "Writing state to `s3://states/dev.tfstate`", writeProgressLabel(&migration.Destination{Backend: "s3", Bucket: "states"}, "dev.tfstate"))
	require.Equal(t, "Writing state to `account/states/dev.tfstate`", writeProgressLabel(&migration.Destination{Backend: azureDestination, Account: "account", Container: "states"}, "dev.tfstate"))
}

func TestGuidedDiscoveryShowsActionableGaps(t *testing.T) {
	require.False(t, showDiscoveryGap("visibility-unverified"))
	require.False(t, showDiscoveryGap("stacks-disabled-or-hidden"))
	require.False(t, showDiscoveryGap("external-readers-unverified"))
	require.False(t, showDiscoveryGap("variable-precedence-unverified"))
	require.True(t, showDiscoveryGap("workspaces-access-denied"))
	require.True(t, showDiscoveryGap("invalid-metadata"))
}

func TestVerifiedDestinationCollisionExplainsRetry(t *testing.T) {
	w, _ := prompts(t, t.TempDir())
	w.session = &migration.Session{Phase: "verified"}
	collision := fmt.Errorf("%w: generated file %q differs from this plan", migration.ErrCollision, "stacks/deploy/dev.yaml")
	err := w.destinationError(collision)
	require.ErrorIs(t, err, migration.ErrCollision)
	require.ErrorContains(t, err, "stacks/deploy/dev.yaml")
	require.NotContains(t, err.Error(), "separate empty destination directory")
	require.Equal(t, []string{"Run `atmos migrate` and choose **Export state to a new component and stack** if available. Use a separate empty destination directory for other migration types."}, errUtils.AllHints(err))
	rendered := errUtils.Format(err, errUtils.DefaultFormatterConfig())
	require.Contains(t, rendered, "This destination was already verified.")
	require.Contains(t, rendered, "Export state to a new component and stack")
}

func TestOriginalDirectoryDefaultsAndValidates(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	t.Chdir(base)
	require.NoError(t, os.WriteFile("main.tf", []byte("terraform {}"), 0o600))
	w, out := prompts(t, base, "")
	got, err := w.originalDirectory()
	require.NoError(t, err)
	require.Equal(t, base, got)
	require.Contains(t, out.String(), "Enter uses the current directory")
	require.NoError(t, os.Mkdir("empty", 0o700))
	w, out = prompts(t, base, "missing", "empty", ".")
	got, err = w.originalDirectory()
	require.NoError(t, err)
	require.Equal(t, base, got)
	require.Contains(t, out.String(), `directory is unavailable: "missing"`)
	require.Contains(t, out.String(), `directory has no .tf or .tf.json files: "empty"`)
}

func TestReviewUsesCompactPlainOutput(t *testing.T) {
	w, out := prompts(t, t.TempDir())
	w.preview(&migration.Plan{
		Organization: "acme",
		Endpoint:     "https://app.terraform.io",
		Destination:  migration.Destination{Backend: "local", Engine: "tofu"},
		Files:        map[string]string{"components/terraform/payments/backend.tf.json": "{}"},
		Targets: []migration.Target{{
			Selection:   adoption.Selection{Name: "payments", ID: "ws-a", Revision: "sv-a"},
			Key:         ".atmos/states/payments/terraform.tfstate",
			CopyFiles:   []string{"cloud.tf", "main.tf"},
			Adjustments: []string{"cloud.tf line 2: remove cloud from copy"},
		}},
	})
	require.Contains(t, out.String(), "Source acme on app.terraform.io.\nDestination local. Verify with tofu.")
	require.Contains(t, out.String(), "payments → .atmos/states/payments/terraform.tfstate")
	require.Contains(t, out.String(), "Files to copy\n├── cloud.tf\n└── main.tf")
	require.Contains(t, out.String(), "Omit the cloud block from the copy of cloud.tf.\nFiles to generate\n\ncomponents/terraform/payments/backend.tf.json")
	require.NotContains(t, out.String(), "line 2")
	require.NotContains(t, out.String(), "`")
}

func TestNamedLocalStateKeepsLegacySessionPath(t *testing.T) {
	w, _ := prompts(t, t.TempDir())
	prior := &migration.Session{
		Phase:       "verified",
		Workspaces:  []string{"ws-a"},
		Originals:   []migration.Original{{Unit: "ws-a", Directory: "payments", Stack: "dev"}},
		Destination: migration.Destination{Backend: "local", KeyTemplate: "evaluation/previous/{id}/terraform.tfstate"},
	}
	w.session = prior
	w.restore()
	w.nameLocalState()
	require.Equal(t, "evaluation/previous/{id}/terraform.tfstate", w.options.dest.KeyTemplate)

	w.previousEvaluation = prior
	refreshed := *prior
	w.session = &refreshed
	w.nameLocalState()
	require.Regexp(t, `^dev/payments/\d{8}T\d{6}\.\d{9}Z/terraform\.tfstate$`, w.options.dest.KeyTemplate)
	require.Equal(t, w.options.dest.KeyTemplate, refreshed.Destination.KeyTemplate)
	require.Equal(t, "evaluation/previous/{id}/terraform.tfstate", prior.Destination.KeyTemplate)
}

func TestWorkspaceNamesDefaultFromConfigurationAndSource(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "payments")
	require.NoError(t, os.Mkdir(root, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "main.tf"), []byte("terraform {}"), 0o600))

	for _, tc := range []struct {
		workspace string
		stack     string
	}{
		{workspace: "payments-prod", stack: "payments-prod"},
		{workspace: "invalid name", stack: "payments"},
	} {
		w, _ := prompts(t, base, root, "", "")
		w.session = &migration.Session{}
		target := migration.Target{Selection: adoption.Selection{Kind: "workspaces", ID: "ws-payments", Name: tc.workspace}}
		m, err := w.mapping(&target)
		require.NoError(t, err)
		require.Equal(t, "payments", m.Directory)
		require.Equal(t, tc.stack, m.Stack)
	}
}

func TestSourceStatusLabelsWorkspaceAndStackComponent(t *testing.T) {
	w, out := prompts(t, t.TempDir())
	w.session = &migration.Session{Originals: []migration.Original{
		{Unit: "ws-a", Directory: "payments"},
		{Unit: "dp-b", Directory: "network", Component: "vpc"},
	}}
	workspace := migration.Target{Selection: adoption.Selection{Kind: "workspaces", ID: "ws-a", Name: "payments-prod"}}
	deployment := migration.Target{Selection: adoption.Selection{Kind: "stack-deployments", ID: "dp-b", Name: "production"}, Component: "vpc"}
	for _, target := range []*migration.Target{&workspace, &deployment} {
		_, err := w.mapping(target)
		require.NoError(t, err)
	}
	require.Contains(t, out.String(), "Source workspace payments-prod\n")
	require.Contains(t, out.String(), "Source deployment production, component vpc\n")
}

func TestGuidedExportStopsBeforeRehearsalWithoutSourceIdentity(t *testing.T) {
	w, out := prompts(t, t.TempDir())
	w.session = &migration.Session{}
	plan := &migration.Plan{
		Source:   core.Source{Package: "cloudposse/hcp"},
		Endpoint: "https://app.terraform.io",
		Targets:  []migration.Target{{State: &adoption.StateVersion{ID: "sv-dev"}, Identity: "unverifiable"}},
	}
	err := w.review(plan, nil)
	require.ErrorIs(t, err, migration.ErrIdentity)
	require.Contains(t, errUtils.AllHints(err)[0], "original Terraform directory already initialized")
	require.NotContains(t, out.String(), "Run reviewed configuration")
}

func TestStateOnlyFlagSkipsExportModePrompt(t *testing.T) {
	w, out := prompts(t, t.TempDir())
	require.NoError(t, w.cmd.Flags().Set("state-only", "true"))
	w.session = &migration.Session{Workspaces: []string{"ws-a"}}
	require.NoError(t, w.chooseExportMode())
	require.True(t, w.session.StateOnly)
	require.Empty(t, out.String())

	w.session.Deployments = []string{"deployment-a"}
	require.ErrorIs(t, w.chooseExportMode(), errStateOnlyWorkspaces)
}

func TestPendingReplacementCheckpoint(t *testing.T) {
	base := t.TempDir()
	previous := &migration.Session{Phase: phaseVerified, Pin: "pin", Organization: "org", Workspaces: []string{"ws"}, Originals: []migration.Original{{Unit: "ws", Directory: "app", Stack: "dev"}}, Destination: migration.Destination{Backend: "local", KeyTemplate: "old/terraform.tfstate"}}
	next := previous.NewLocalEvaluation()
	next.Originals = previous.Originals
	next.Phase = phaseReplacing
	next.Previous = previous
	require.NoError(t, next.Save(base))
	w, _ := prompts(t, base)
	saved, err := migration.LoadSession(base)
	require.NoError(t, err)
	w.session = saved
	require.NoError(t, w.chooseVerifiedAction())
	w.restore()
	w.nameLocalState()
	require.Equal(t, next.Destination.KeyTemplate, w.options.dest.KeyTemplate)
	require.Equal(t, previous, w.previousEvaluation)
	require.True(t, w.replaceEvaluation)
	require.ErrorIs(t, w.restartChangedReview(), migration.ErrChanged)
	saved.Phase = phasePublished
	saved.Previous = nil
	require.NoError(t, saved.Save(base))
	saved, err = migration.LoadSession(base)
	require.NoError(t, err)
	require.Equal(t, phasePublished, saved.Phase)
	require.False(t, saved.CanStartLocalEvaluation())
	require.ErrorIs(t, w.restartChangedReview(), migration.ErrChanged)
}

func TestStateOnlyLegacyRoot(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(root, "main.tf"), []byte("terraform {}"), 0o600))
	w, _ := prompts(t, t.TempDir(), root)
	w.session = &migration.Session{StateOnly: true}
	p := &migration.Plan{Targets: []migration.Target{
		{Selection: adoption.Selection{ID: "archive"}, Identity: "legacy-md5-only", Method: "archive"},
		{Selection: adoption.Selection{ID: "ws"}, Identity: "legacy-md5-only"},
	}}
	require.NoError(t, w.chooseStateVerificationRoots(p))
	require.NoError(t, w.chooseStateVerificationRoots(p))
	require.Equal(t, []migration.Original{{Unit: "ws", Path: root}}, w.session.Originals)
}

func TestExportPicker(t *testing.T) {
	for _, answer := range []string{"1", "2"} {
		w, out := prompts(t, t.TempDir(), answer, "./exports/custom.tfstate")
		w.session = &migration.Session{Workspaces: []string{"ws-a"}, Destination: migration.Destination{Backend: "local"}}
		require.NoError(t, w.chooseExportMode())
		require.Equal(t, answer == "2", w.session.StateOnly)
		for _, label := range []string{"How do you want to migrate?", "Set up Atmos with this workspace", "Export HCP Terraform state only"} {
			require.Contains(t, out.String(), label)
		}
		require.NoError(t, w.chooseExportPath())
		if answer == "2" {
			require.Equal(t, "exports/custom.tfstate", w.session.ExportPath)
		} else {
			require.Empty(t, w.session.ExportPath)
		}
	}
	w, _ := prompts(t, t.TempDir())
	w.session = &migration.Session{StateOnly: true, Workspaces: []string{"a", "b"}, Destination: migration.Destination{Backend: "local"}}
	require.NoError(t, w.chooseExportPath())
	require.Equal(t, "{workspace}.tfstate", w.session.ExportPath)
}

func TestWorkspaceAccessRejectsForeignEvidence(t *testing.T) {
	w, out := prompts(t, t.TempDir())
	selected := []adoption.Selection{{ID: "ws-a", Kind: "workspaces"}}
	for _, access := range []*adoption.WorkspaceAccess{nil, {Workspace: "ws-b"}, {Workspace: "ws-a", Consumers: []string{"../secret"}}, {Workspace: "ws-a", VariableSets: []adoption.VariableSet{{ID: "bad/id"}}}} {
		fetch := func(context.Context, *adoption.Request) (*adoption.Evidence, error) {
			return &adoption.Evidence{Access: access}, nil
		}
		require.ErrorIs(t, writeWorkspaceAccess(w.cmd, "org", selected, fetch), bootstrap.ErrDiscovery)
	}
	fail := func(context.Context, *adoption.Request) (*adoption.Evidence, error) { return nil, context.Canceled }
	require.ErrorIs(t, writeWorkspaceAccess(w.cmd, "org", selected, fail), context.Canceled)
	require.Empty(t, out.String())
}

func TestExportPathReviewGuards(t *testing.T) {
	for _, path := range []string{"./", "{id}.tfstate"} {
		w, _ := prompts(t, t.TempDir(), path)
		w.session = &migration.Session{StateOnly: true, Destination: migration.Destination{Backend: "local"}}
		require.ErrorIs(t, w.chooseExportPath(), migration.ErrTarget)
	}
	w, out := prompts(t, t.TempDir(), "n")
	d := migration.Destination{Backend: "local", KeyTemplate: "saved.tfstate"}
	w.session = &migration.Session{StateOnly: true, Destination: d}
	require.NoError(t, w.chooseExportPath())
	require.Empty(t, w.session.ExportPath)
	w.session.Originals = []migration.Original{{Unit: "ws-a", Path: t.TempDir()}}
	_, err := w.prepareStateOnly(&migration.Inventory{}, &migration.Plan{}, nil)
	require.Error(t, err)
	w.session.Originals = nil
	w.session.ExportPath = "../unsafe.tfstate"
	p := &migration.Plan{Destination: migration.Destination{Backend: "local"}, Targets: []migration.Target{{Method: "opaque-snapshot", Selection: adoption.Selection{Kind: "workspaces", Name: "payments"}}}}
	_, err = w.prepareStateOnly(nil, p, nil)
	require.ErrorIs(t, err, migration.ErrTarget)
	p.Destination.Backend = "azurerm"
	p.AccountChanges = "protect"
	w.preview(p)
	require.Contains(t, out.String(), "protect")
	require.ErrorIs(t, w.approveDestinationWrite(p, &migration.Run{}), migrate.ErrPaused)
	require.Contains(t, out.String(), "Write state to the reviewed destination and create storage if needed?")
}

func TestResumeAfterGeneratedFilesPublished(t *testing.T) {
	base := t.TempDir()
	src, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	const config = "terraform {}\n"
	require.NoError(t, os.WriteFile(filepath.Join(src, "main.tf"), []byte(config), 0o600))
	component := filepath.Join(base, "components", "terraform", "app")
	require.NoError(t, os.MkdirAll(component, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(component, "main.tf"), []byte(config), 0o600))
	w, _ := prompts(t, base)
	w.previousEvaluation = &migration.Session{Phase: phaseVerified}
	w.replaceEvaluation = true
	w.session = &migration.Session{Phase: phaseReplacing, Previous: w.previousEvaluation, Originals: []migration.Original{{Unit: "ws", Path: src, Directory: "app"}}}
	plan := &migration.Plan{Files: map[string]string{}, Targets: []migration.Target{{Directory: "app", Selection: adoption.Selection{ID: "ws"}}}}
	require.NoError(t, w.bindReviewedOriginals(plan))
	require.Equal(t, phasePublished, w.session.Phase)
	require.Nil(t, w.previousEvaluation)
	require.Nil(t, w.session.Previous)
	require.False(t, w.replaceEvaluation)
	require.NotEmpty(t, plan.Digest)
	require.Equal(t, plan.Digest, w.session.Observed)
}

func TestWizardCollisionRecoveryGuidance(t *testing.T) {
	w, _ := prompts(t, t.TempDir())
	w.session = &migration.Session{}
	require.ErrorIs(t, w.destinationError(migration.ErrTarget), migration.ErrTarget)
	for _, tc := range []struct {
		phase     string
		replacing bool
		hint      string
	}{
		{"", false, "recovery records"}, {phaseVerified, false, "separate empty destination"}, {phaseReplacing, true, "Keep the prior state"},
	} {
		w.session.Phase = tc.phase
		w.replaceEvaluation = tc.replacing
		err := w.destinationError(migration.ErrCollision)
		require.ErrorIs(t, err, migration.ErrCollision)
		require.Contains(t, strings.Join(errUtils.AllHints(err), " "), tc.hint)
	}
	w.previousEvaluation = &migration.Session{}
	require.ErrorIs(t, w.bindReviewedOriginals(&migration.Plan{Files: map[string]string{"unpublished.tf": "expected"}}), migration.ErrCollision)
}

func TestWizardRejectsChangedTrustBeforeDiscovery(t *testing.T) {
	base := t.TempDir()
	w, _ := prompts(t, base)
	saved := migration.Session{Pin: "original", Organization: "acme", StateOnly: true}
	require.NoError(t, saved.Save(base))
	require.ErrorIs(t, guide(w.cmd, w.cfg, &bootstrap.MigrationSource{}), bootstrap.ErrMigrationTrust)
	saved.Phase = phaseReplacing
	require.NoError(t, saved.Save(base))
	require.ErrorIs(t, guide(w.cmd, w.cfg, &bootstrap.MigrationSource{}), core.ErrInvalid)
}

func checkDiscoveryOnlyGuide(t *testing.T, cfg *schema.AtmosConfiguration) {
	t.Helper()
	for _, org := range []string{"../outside", "acme"} {
		w, out := prompts(t, cfg.BasePath, org)
		err := migrate.RunGuide(w.cmd, cfg, Adapter())
		if org != "acme" {
			require.ErrorIs(t, err, migrate.ErrMigrationScope)
			continue
		}
		require.NoError(t, err, out.String())
		require.Contains(t, out.String(), "Discovery only")
	}
}

func TestRejectedWizardDestinations(t *testing.T) {
	base := t.TempDir()
	w, out := prompts(t, base)
	_, err := runAssessment(t, w.cfg, "workspace-access", "--project", "absent")
	require.Error(t, err)
	o := migrationFlags{approve: "match"}
	o.filter.Stacks.All = true
	require.ErrorIs(t, o.settings(w.cmd, &migration.Inventory{}, base), errStackScope)
	plan := &migration.Plan{Digest: o.approve, Targets: []migration.Target{{State: &adoption.StateVersion{ID: "sv-a"}, Identity: "legacy-md5-only"}}}
	require.ErrorIs(t, o.execute(w.cmd, w.cfg, plan, base, nil), migration.ErrIdentity)
	require.True(t, json.Valid(out.Bytes()))
	_, err = w.browseOriginalDirectory(filepath.Join(base, "missing"))
	require.ErrorIs(t, err, migration.ErrInputs)
	require.NoError(t, os.WriteFile(filepath.Join(base, "main.tf"), []byte("terraform {}"), 0o600))
	w, _ = prompts(t, base, "1")
	root, err := w.browseOriginalDirectory(base)
	require.NoError(t, err)
	resolved, err := filepath.EvalSymlinks(base)
	require.NoError(t, err)
	require.Equal(t, resolved, root)
	w, _ = prompts(t, base, "2", base)
	root, err = w.browseOriginalDirectory(t.TempDir())
	require.NoError(t, err)
	require.Equal(t, resolved, root)
}

func TestRecoveryRequiresAffirmativeChoice(t *testing.T) {
	base := t.TempDir()
	w, out := prompts(t, base, "n")
	w.session = &migration.Session{Phase: "copying", Observed: "prior", Destination: migration.Destination{Backend: "local"}}
	require.NoError(t, w.session.Save(base))
	require.ErrorIs(t, w.restartChangedReview(), migrate.ErrPaused)
	require.Equal(t, "copying", w.session.Phase)
	require.Equal(t, "prior", w.session.Observed)
	w.verificationSummary(&migration.Plan{Destination: migration.Destination{Final: true}})
	require.Contains(t, out.String(), "Source locks retained")
	w.previousEvaluation = w.session
	w.base = filepath.Join(base, "missing")
	require.Error(t, w.saveCopyCheckpoint(&migration.Plan{}))
}

func TestErrorReportPreservesWriteFailure(t *testing.T) {
	w, _ := prompts(t, t.TempDir())
	file, err := os.CreateTemp(w.base, "report")
	require.NoError(t, err)
	require.NoError(t, file.Close())
	w.cmd.SetOut(file)
	require.ErrorIs(t, w.options.report(w.cmd, &migration.Plan{}, &migration.Run{}, migration.ErrChanged), os.ErrClosed)
}
