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
}

func (s *terminalCase) run(t *testing.T, success bool, answers ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, s.binary, "migrate", "--accessible")
	c.Dir = s.base
	c.Env = []string{"APPDATA=" + s.home, "HOME=" + s.home, "PATH=" + os.Getenv("PATH"), "NO_COLOR=1", "TERM=dumb", "ATMOS_TELEMETRY_ENABLED=false", "CHECKPOINT_DISABLE=1", "ATMOS_CHECK_FOR_UPDATES=false", "AWS_EC2_METADATA_DISABLED=true"}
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
	args = append(args, s.source, "payments", "dev", "y", "n")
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
	binary := filepath.Join(t.TempDir(), "atmos")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", binary, ".")
	build.Dir = "../../.."
	output, err := build.CombinedOutput()
	require.NoError(t, err, string(output))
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
