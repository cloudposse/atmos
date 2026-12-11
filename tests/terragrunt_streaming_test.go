package tests

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// stampedLine is one line a process wrote to a stream, with the moment this test read it.
type stampedLine struct {
	At   time.Time
	Text string
}

// stampedWriter records the lines a process writes, as it writes them, so a test can ask what was already
// visible at a given moment. It stands in for a terminal that is watched while the command runs.
type stampedWriter struct {
	mutex   sync.Mutex
	partial string
	lines   []stampedLine
}

func (w *stampedWriter) Write(p []byte) (int, error) {
	w.mutex.Lock()
	defer w.mutex.Unlock()
	now := time.Now()
	w.partial += string(p)
	for {
		line, rest, found := strings.Cut(w.partial, "\n")
		if !found {
			break
		}
		w.lines = append(w.lines, stampedLine{At: now, Text: line})
		w.partial = rest
	}
	return len(p), nil
}

// find returns the first line that contains every text, or false.
func (w *stampedWriter) find(texts ...string) (stampedLine, bool) {
	w.mutex.Lock()
	defer w.mutex.Unlock()
	for _, line := range w.lines {
		matches := true
		for _, text := range texts {
			matches = matches && strings.Contains(line.Text, text)
		}
		if matches {
			return line, true
		}
	}
	return stampedLine{}, false
}

func (w *stampedWriter) text() string {
	w.mutex.Lock()
	defer w.mutex.Unlock()
	var all strings.Builder
	for _, line := range w.lines {
		all.WriteString(line.Text + "\n")
	}
	return all.String()
}

const (
	// The time one CLI run may take, so that a hung CLI or plugin fails its subtest instead of the whole suite.
	cliRunTimeout = 5 * time.Minute
	// How long a killed CLI's output pipes may stay open before the run stops waiting.
	cliRunWaitDelay = 10 * time.Second
)

// cliRun is one CLI process with its captured output. Done closes after the process has exited and been
// reaped; err holds its result from then on.
type cliRun struct {
	stdout *stampedWriter
	stderr *stampedWriter
	done   chan struct{}
	err    error
}

// wait blocks until the process exits and returns its result.
func (r *cliRun) wait() error {
	<-r.done
	return r.err
}

// buildGateTool compiles the acceptance helper that blocks until a file exists. It is the same Go helper
// that stands in for tools elsewhere in the plugin's acceptance tests, so no shell is involved.
func buildGateTool(t *testing.T) string {
	t.Helper()
	name := "gate"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	output := filepath.Join(t.TempDir(), name)
	build := exec.Command("go", "build", "-o", output, "./fixtures/toolprobe")
	build.Dir = filepath.Join(repoRoot, "plugins", "terragrunt")
	// This helper belongs to the plugin module, whose Go version can exceed the root module's.
	build.Env = append(os.Environ(), "CGO_ENABLED=0", "GOTOOLCHAIN=auto", "GOWORK=off")
	if combined, err := build.CombinedOutput(); err != nil {
		t.Fatalf("cannot build the gate helper: %v\n%s", err, combined)
	}
	return output
}

// A unit whose inputs run a command that stays open until the test releases it, like a slow run_cmd, a
// registry fetch, or an STS exchange does in real use.
const slowUnit = `terraform { source = "../../../modules/unit" }
locals { path_token = sensitive("live") }
inputs = { greeting = run_cmd("--terragrunt-quiet", "%s", "--wait-for", "%s") }
`

// TestTerragruntLogsReachTheTerminalWhileAUnitIsStillEvaluating runs the real CLI, the real plugin, and
// real OpenTofu. A unit's evaluation is held open by a command; the test watches stderr as the process
// writes it and releases the command only after path-free progress is visible. Detailed unit paths must
// wait until evaluation registers sensitive values. If the plugin returned all its log events with the
// result, the progress line could not appear first, the command would never be
// released, and the unit would fail on the helper's own time limit.
func TestTerragruntLogsReachTheTerminalWhileAUnitIsStillEvaluating(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the Terragrunt plugin and runs OpenTofu")
	}
	ensureAtmosRunner(t)
	pluginPackage := buildTerragruntPluginPackage(t)
	project := newTerragruntProject(t, pluginPackage, newFakeAtmosPro(t))
	gateTool := buildGateTool(t)
	gate := filepath.Join(t.TempDir(), "released")
	project.write("live/dev/slow/terragrunt.hcl", fmt.Sprintf(slowUnit, filepath.ToSlash(gateTool), filepath.ToSlash(gate)))

	run := func(t *testing.T, args ...string) *cliRun {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), cliRunTimeout)
		cmd := atmosRunner.CommandContext(ctx, args...)
		cmd.Dir = project.root
		cmd.Env = append(cmd.Env, "NO_COLOR=1", "ATMOS_TELEMETRY_ENABLED=false", "TF_IN_AUTOMATION=true")
		// A plugin or tool the CLI started can keep the output pipes open after the CLI is killed; stop waiting
		// for them once the CLI itself has exited.
		cmd.WaitDelay = cliRunWaitDelay
		started := &cliRun{stdout: &stampedWriter{}, stderr: &stampedWriter{}, done: make(chan struct{})}
		cmd.Stdout, cmd.Stderr = started.stdout, started.stderr
		if err := cmd.Start(); err != nil {
			cancel()
			t.Fatalf("cannot start the CLI: %v", err)
		}
		go func() {
			started.err = cmd.Wait()
			if ctx.Err() != nil {
				started.err = fmt.Errorf("the CLI did not finish within %s: %w", cliRunTimeout, started.err)
			}
			cancel()
			close(started.done)
		}()
		// Kill and reap the CLI on every exit path, including a failed assertion that ends the subtest early.
		t.Cleanup(func() {
			cancel()
			<-started.done
		})
		return started
	}

	t.Run("an earlier log line is on screen before the command it precedes finishes", func(t *testing.T) {
		cli := run(t, "terraform", "plan", "slow", "-s", "dev", "--logs-level=Debug")
		stdout, stderr := cli.stdout, cli.stderr
		defer func() { _ = os.WriteFile(gate, nil, 0o600) }()

		require.Eventually(t, func() bool {
			_, seen := stderr.find("Starting unit evaluation", "component=slow", "stack=dev")
			return seen
		}, 2*time.Minute, 10*time.Millisecond, "the unit's log line never appeared while its command was open:\n%s", stderr.text())
		// Only preparing the unit scopes an event to its component and stack, and preparing is the call that
		// runs the held command right after logging this line.
		early, _ := stderr.find("Starting unit evaluation", "component=slow", "stack=dev")
		select {
		case <-cli.done:
			t.Fatalf("the command finished before it was released (%v), so the line was not delivered live:\n%s", cli.err, stderr.text())
		default:
		}
		assert.NotContains(t, early.Text, "unit=", "paths may contain secrets not yet discovered")
		assert.NotContains(t, early.Text, "live/dev/slow")
		assert.Contains(t, early.Text, "plugin=terragrunt")
		_, detailed := stderr.find("Evaluating unit", "component=slow", "stack=dev")
		assert.False(t, detailed, "unit details must wait for sensitivity registration")

		released := time.Now()
		require.NoError(t, os.WriteFile(gate, nil, 0o600))
		err := cli.wait()
		finished := time.Now()
		require.NoError(t, err, "stderr:\n%s", stderr.text())
		// The line was seen before the release time was read, so it cannot be later. On Windows the clock is
		// coarse and both readings can be equal, so compare with "not after" instead of "before".
		assert.False(t, early.At.After(released), "line at %s, release at %s", early.At, released)
		assert.False(t, finished.Before(released), "finished at %s, release at %s", finished, released)
		late, found := stderr.find("Evaluating unit", "component=slow", "stack=dev")
		require.True(t, found, "the completed evaluation must deliver redacted details:\n%s", stderr.text())
		assert.Contains(t, late.Text, "unit=<MASKED>/dev/slow")
		assert.NotContains(t, late.Text, "unit=live/dev/slow")
		assert.Contains(t, late.Text, "plugin=terragrunt")
		assert.False(t, late.At.Before(released), "detailed event must arrive after the gate opens: event at %s, release at %s", late.At, released)
		assert.NotContains(t, stdout.text(), "Starting unit evaluation", "progress never reaches the data channel")
		assert.NotContains(t, stdout.text(), "Evaluating unit", "log events never reach the data channel")
	})

	t.Run("the default level shows no engine events", func(t *testing.T) {
		require.NoError(t, os.WriteFile(gate, nil, 0o600))
		cli := run(t, "terraform", "plan", "slow", "-s", "dev")
		stdout, stderr := cli.stdout, cli.stderr
		require.NoError(t, cli.wait(), "stderr:\n%s", stderr.text())
		assert.NotContains(t, stderr.text(), "Starting unit evaluation")
		assert.NotContains(t, stdout.text(), "Starting unit evaluation")
		assert.NotContains(t, stderr.text(), "Evaluating unit")
		assert.NotContains(t, stdout.text(), "Evaluating unit")
	})
}
