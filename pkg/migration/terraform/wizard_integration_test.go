//go:build integration && !windows

package terraform_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
	"github.com/stretchr/testify/require"

	migration "github.com/cloudposse/atmos/pkg/migration/terraform"
)

type terminalCase struct {
	binary, home, base, source, plugin, endpoint, engine string
	enginePath                                           string
}

func (s *terminalCase) run(t *testing.T, success bool, answers ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, s.binary, "migrate", "--accessible")
	c.Dir = s.base
	enginePath := os.Getenv("PATH")
	if s.enginePath != "" {
		enginePath = s.enginePath + string(os.PathListSeparator) + enginePath
	}
	c.Env = []string{"APPDATA=" + s.home, "HOME=" + s.home, "PATH=" + enginePath, "NO_COLOR=1", "TERM=dumb", "ATMOS_TELEMETRY_ENABLED=false", "CHECKPOINT_DISABLE=1", "ATMOS_CHECK_FOR_UPDATES=false", "AWS_EC2_METADATA_DISABLED=true"}
	if s.endpoint != "" {
		require.Regexp(t, `^http://127\.0\.0\.1:[0-9]+$`, s.endpoint)
		c.Env = append(c.Env, "AWS_ACCESS_KEY_ID=test", "AWS_SECRET_ACCESS_KEY=test", "AWS_ENDPOINT_URL="+s.endpoint, "AWS_ENDPOINT_URL_STS="+s.endpoint, "AWS_ENDPOINT_URL_S3="+s.endpoint, "AWS_REGION=us-east-1")
	}
	term, err := pty.Start(c)
	require.NoError(t, err)
	defer term.Close()
	_, err = io.WriteString(term, strings.Join(answers, "\n")+"\n")
	require.NoError(t, err)
	raw, _ := io.ReadAll(io.LimitReader(term, 1<<20))
	out := string(raw)
	require.NotContains(t, out, "synthetic-read-token")
	require.NotContains(t, out, "secret-value")
	err = c.Wait()
	require.NoError(t, ctx.Err(), out)
	require.Equal(t, success, err == nil, out)
	t.Log(out)
	return out
}

func (s *terminalCase) seed(t *testing.T) {
	t.Helper()
	writePrivate(t, filepath.Join(s.source, "main.tf"), []byte(`resource "terraform_data" "payments" {}`))
	external(t, s.engine, s.source, "init", "-input=false")
	external(t, s.engine, s.source, "import", "-input=false", "terraform_data.payments", "dev-id")
	raw := external(t, s.engine, s.source, "state", "pull")
	var fields struct {
		Serial  int64
		Lineage string
	}
	require.NoError(t, json.Unmarshal(raw, &fields))
	meta, err := json.Marshal(map[string]any{"serial": fields.Serial, "lineage": fields.Lineage, "sha256": fmt.Sprintf("%x", sha256.Sum256(raw))})
	require.NoError(t, err)
	writePrivate(t, filepath.Join(s.plugin, "snapshot"), raw)
	writePrivate(t, filepath.Join(s.plugin, "snapshot.meta"), meta)
	writePrivate(t, filepath.Join(s.source, "cloud.tf"), []byte("terraform {\n cloud {\n organization = \"acme\"\n }\n}\n"))
	writePrivate(t, filepath.Join(s.source, ".env"), []byte("secret-value"))
	writePrivate(t, fixtureLoginPath(t, s.home), []byte(`{"credentials":{"app.terraform.io":{"token":"synthetic-read-token"}}}`))
}

func (s *terminalCase) journey(t *testing.T) {
	t.Helper()
	s.seed(t)
	if s.engine == "terraform" && s.endpoint == "" {
		s.rejectPin(t)
	}
	if s.endpoint != "" {
		t.Cleanup(func() { _ = os.Remove(filepath.Join(s.plugin, "source-lock")) })
	}
	plugin, err := os.ReadFile(filepath.Join(s.plugin, "bin", runtime.GOOS+"-"+runtime.GOARCH, "plugin"))
	require.NoError(t, err)
	args := []string{s.plugin, "app.terraform.io", fmt.Sprintf("%x", sha256.Sum256(plugin)), "y", "1", "2", "0", "0"}
	engine := "1"
	if s.engine == "tofu" {
		engine = "2"
	}
	if s.endpoint == "" {
		args = append(args, "1", engine)
	} else {
		args = append(args, "2", "payments-"+s.engine, "us-east-1", "000000000000", engine, "", "y")
	}
	args = append(args, "1", s.source, "payments", "dev", "y", "n")
	if s.endpoint != "" {
		args = append(args, "n")
	}
	out := s.run(t, false, args...)
	require.Contains(t, out, "Rehearsal passed")
	require.NoFileExists(t, filepath.Join(s.base, "atmos.yaml"))
	require.NoDirExists(t, filepath.Join(s.base, "components"))
	require.NoFileExists(t, filepath.Join(s.plugin, "source-lock"))
	s.checkTrust(t)
	original := filepath.Join(s.source, "main.tf")
	before, err := os.ReadFile(original)
	require.NoError(t, err)
	writePrivate(t, original, append(before, '\n'))
	require.Contains(t, s.run(t, false, "y", "n"), "Prior review is invalid")
	writePrivate(t, original, before)
	approve := []string{"y", "y", "y"}
	if s.endpoint != "" {
		approve = append(approve, "y")
	}
	require.Contains(t, s.run(t, true, approve...), "Verified 1 state copy and 1 zero-change plan.")
	require.Contains(t, s.run(t, true, verifiedAnswers(s.endpoint)...), "fresh readback and isolated engine plan only")
	checkpoint, err := migration.LoadSession(s.base)
	require.NoError(t, err)
	require.Equal(t, "verified", checkpoint.Phase)
	dest := filepath.Join(s.base, "components", "terraform", "payments")
	require.NoFileExists(t, filepath.Join(dest, ".env"))
	copied, err := os.ReadFile(filepath.Join(dest, "cloud.tf"))
	require.NoError(t, err)
	require.NotContains(t, string(copied), "organization")
	writePrivate(t, original, append(before, '\n'))
	answers := []string{"y"}
	if s.endpoint == "" {
		answers = append(answers, "1")
	}
	require.Contains(t, s.run(t, false, answers...), migration.ErrCollision.Error())
	if s.endpoint != "" {
		require.FileExists(t, filepath.Join(s.plugin, "source-lock"))
	}
}

func TestGuidedTerminal(t *testing.T) {
	if os.Getenv("ATMOS_MIGRATION_E2E") != "1" {
		t.Skip("requires external engines and local Floci")
	}
	binary := buildTerminalCLI(t)
	plugin, err := filepath.EvalSymlinks(fixturePackage(t))
	require.NoError(t, err)
	endpoint := startFloci(t)
	for _, engine := range []string{"terraform", "tofu"} {
		for _, backend := range []string{"local", "s3"} {
			t.Run(engine+"/"+backend, func(t *testing.T) {
				s := terminalCase{binary: binary, home: t.TempDir(), base: t.TempDir(), source: t.TempDir(), plugin: plugin, engine: engine}
				if backend == "s3" {
					s.endpoint = endpoint
				}
				s.journey(t)
			})
		}
	}
}

func buildTerminalCLI(t *testing.T) string {
	t.Helper()
	binary := filepath.Join(t.TempDir(), "atmos")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", binary, ".")
	build.Dir = "../../.."
	output, err := build.CombinedOutput()
	require.NoError(t, err, string(output))
	return binary
}

// The CLI starts the external engine with a private home. Keep the provider
// mirror test-only by putting an engine wrapper on the child CLI's PATH.
func offlineTerminalEngine(t *testing.T, engine string) string {
	t.Helper()
	mirror := os.Getenv("TF_CLI_CONFIG_FILE")
	require.FileExists(t, mirror)
	binary, err := exec.LookPath(engine)
	require.NoError(t, err)
	dir := t.TempDir()
	escape := func(arg string) string { return "'" + strings.ReplaceAll(arg, "'", "'\\''") + "'" }
	script := fmt.Sprintf("#!/bin/sh\nexport TF_CLI_CONFIG_FILE=%s\nexec %s \"$@\"\n", escape(mirror), escape(binary))
	wrapper := filepath.Join(dir, engine)
	writePrivate(t, wrapper, []byte(script))
	require.NoError(t, os.Chmod(wrapper, 0o700))
	return dir
}

func TestGuidedTerminalMultipleRoots(t *testing.T) {
	if os.Getenv("ATMOS_MIGRATION_E2E") != "1" {
		t.Skip("requires external engines and offline provider mirror")
	}
	binary := buildTerminalCLI(t)
	plugin, err := filepath.EvalSymlinks(fixturePackage(t))
	require.NoError(t, err)
	executable, err := os.ReadFile(filepath.Join(plugin, "bin", runtime.GOOS+"-"+runtime.GOARCH, "plugin"))
	require.NoError(t, err)
	for i, engine := range []string{"terraform", "tofu"} {
		t.Run(engine, func(t *testing.T) {
			s := terminalCase{binary: binary, home: t.TempDir(), base: t.TempDir(), plugin: plugin, engine: engine}
			s.enginePath = offlineTerminalEngine(t, engine)
			seed(t, plugin, engine)
			writePrivate(t, fixtureLoginPath(t, s.home), []byte(`{"credentials":{"app.terraform.io":{"token":"synthetic-read-token"}}}`))
			testGuidedRoots(t, &s, fmt.Sprintf("%x", sha256.Sum256(executable)), fmt.Sprint(i+1))
		})
	}
}

func testGuidedRoots(t *testing.T, s *terminalCase, digest, engineChoice string) {
	t.Helper()
	app, network, workspace, dataRoot := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	original(t, app, true, false)
	original(t, network, false, true)
	original(t, workspace, true, true)
	seedSecondWorkspace(t, s, dataRoot)
	out := s.run(
		t, true,
		s.plugin, "app.terraform.io", digest, "y", "1",
		"1", "2", "0", "1", "0", "1", "0", "1", engineChoice,
		app, "app", "api-dev", "BAUG",
		network, "network", "api-dev", devStampID, stampID,
		dataRoot, "data", "data-dev",
		workspace, "workspace", "workspace-dev",
		"y", "y",
	)
	for _, want := range []string{
		"Source deployment api, component component.app",
		"Source deployment api, component component.network",
		"Source workspace a",
		"Source workspace z",
		"Verified 4 state copies and 4 zero-change plans.",
		"app in stack api-dev →",
		"network in stack api-dev →",
		"workspace in stack workspace-dev →",
		"data in stack data-dev →",
		"atmos terraform plan app -s api-dev",
		"atmos terraform plan network -s api-dev",
		"atmos terraform plan workspace -s workspace-dev",
		"atmos terraform plan data -s data-dev",
	} {
		require.Contains(t, out, want)
	}
	require.NotContains(t, out, "DO-NOT-INFER")
	require.FileExists(t, filepath.Join(s.base, "stacks", "deploy", "api-dev.yaml"))
	require.FileExists(t, filepath.Join(s.base, "stacks", "deploy", "workspace-dev.yaml"))
	require.FileExists(t, filepath.Join(s.base, "components", "terraform", "network", "child", "clock", "main.tf"))
	keys, err := filepath.Glob(filepath.Join(s.base, ".atmos", "states", "*", "terraform.tfstate"))
	require.NoError(t, err)
	require.Len(t, keys, 4)
	for name, source := range map[string]string{"app": app, "network": network, "workspace": workspace, "data": dataRoot} {
		got, err := os.ReadFile(filepath.Join(s.base, "components", "terraform", name, "main.tf"))
		require.NoError(t, err)
		want, err := os.ReadFile(filepath.Join(source, "main.tf"))
		require.NoError(t, err)
		require.Equal(t, want, got)
	}
	checkGuidedWorkspaceCopy(t, s, "data", "snapshot-a")
	checkGuidedWorkspaceCopy(t, s, "workspace", "snapshot")
}

func checkGuidedWorkspaceCopy(t *testing.T, s *terminalCase, component, snapshot string) {
	t.Helper()
	root := filepath.Join(s.base, "components", "terraform", component)
	data, err := os.ReadFile(filepath.Join(root, "backend.tf.json"))
	require.NoError(t, err)
	var config struct {
		Terraform struct {
			Backend struct {
				Local struct{ Path string }
			}
		}
	}
	require.NoError(t, json.Unmarshal(data, &config))
	path := config.Terraform.Backend.Local.Path
	require.NotEmpty(t, path)
	got, err := os.ReadFile(filepath.Join(root, path))
	require.NoError(t, err)
	want, err := os.ReadFile(filepath.Join(s.plugin, snapshot))
	require.NoError(t, err)
	require.Equal(t, want, got)
}

func seedSecondWorkspace(t *testing.T, s *terminalCase, root string) {
	t.Helper()
	writePrivate(t, filepath.Join(root, "main.tf"), []byte(`resource "terraform_data" "data" {}`))
	external(t, s.engine, root, "init", "-input=false")
	external(t, s.engine, root, "import", "terraform_data.data", "data-fixture")
	raw := external(t, s.engine, root, "state", "pull")
	var fields struct {
		Serial  int64
		Lineage string
	}
	require.NoError(t, json.Unmarshal(raw, &fields))
	meta, err := json.Marshal(map[string]any{"serial": fields.Serial, "lineage": fields.Lineage, "sha256": fmt.Sprintf("%x", sha256.Sum256(raw))})
	require.NoError(t, err)
	writePrivate(t, filepath.Join(s.plugin, "snapshot-a"), raw)
	writePrivate(t, filepath.Join(s.plugin, "snapshot-a.meta"), meta)
}

func (s *terminalCase) rejectPin(t *testing.T) {
	t.Helper()
	out := s.run(t, false, s.plugin, "app.terraform.io", strings.Repeat("0", 64), "y")
	require.Contains(t, out, "requires a matching user-trusted source")
	require.NoFileExists(t, filepath.Join(s.home, ".config", "atmos", "migration.json"))
	require.NotContains(t, out, "Discovering visible")
}

func (s *terminalCase) checkTrust(t *testing.T) {
	t.Helper()
	policy := filepath.Join(s.home, ".config", "atmos", "migration.json")
	original, err := os.ReadFile(policy)
	require.NoError(t, err)
	var entries map[string]map[string]string
	require.NoError(t, json.Unmarshal(original, &entries))
	entries["guided"]["host"] = "other.invalid"
	changed, err := json.Marshal(entries)
	require.NoError(t, err)
	writePrivate(t, policy, changed)
	out := s.run(t, false, "y")
	require.Contains(t, out, "requires a matching user-trusted source")
	require.NotContains(t, out, "Discovering visible")
	writePrivate(t, policy, original)
}

func verifiedAnswers(endpoint string) []string {
	if endpoint == "" {
		return []string{"y", "1", "y"}
	}
	return []string{"y", "y"}
}
