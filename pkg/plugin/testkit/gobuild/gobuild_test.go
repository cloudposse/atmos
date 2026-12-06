package gobuild

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Output captured from CI failures of the Terragrunt and auth-secrets plugin builds.
const (
	proxyStreamError = `go: downloading golang.org/x/sys v0.49.0
D:\a\_temp\go\pkg\mod\github.com\gofrs\flock@v0.13.1\flock_windows.go:13:2: golang.org/x/sys@v0.49.0: read "https://proxy.golang.org/golang.org/x/sys/@v/v0.49.0.zip": stream error: stream ID 19; INTERNAL_ERROR; received from peer`
	compileError = `# github.com/cloudposse/atmos/plugins/terragrunt
./main.go:12:2: undefined: missingSymbol`
	errMessage = "exit status 1"
)

var errExit = errors.New(errMessage)

// withRunner replaces the go command with fn, which receives each command Build would run.
func withRunner(fn func(*exec.Cmd) ([]byte, error)) Option {
	return func(o *options) { o.run = fn }
}

// withSleep records the waits instead of sleeping.
func withSleep(waits *[]time.Duration, err error) Option {
	return func(o *options) {
		o.sleep = func(_ context.Context, d time.Duration) error {
			*waits = append(*waits, d)
			return err
		}
	}
}

// scripted returns a runner that answers attempts in order and records each command.
func scripted(commands *[]*exec.Cmd, results ...func() ([]byte, error)) Option {
	return withRunner(func(cmd *exec.Cmd) ([]byte, error) {
		*commands = append(*commands, cmd)
		return results[len(*commands)-1]()
	})
}

func fails(output string) func() ([]byte, error) {
	return func() ([]byte, error) { return []byte(output), errExit }
}

func succeeds() ([]byte, error) { return []byte("built"), nil }

func TestIsTransientDownloadFailure(t *testing.T) {
	tests := []struct {
		name   string
		output string
		want   bool
	}{
		{name: "module proxy stream error", output: proxyStreamError, want: true},
		{name: "toolchain download reset", output: "go: downloading go1.27.3 (darwin/arm64)\ngo: download go1.27.3: golang.org/toolchain@v0.0.1-go1.27.3.darwin-arm64.zip: read: connection reset by peer", want: true},
		{name: "checksum database timeout", output: `verifying module: Get "https://sum.golang.org/lookup/x@v1": dial tcp: i/o timeout`, want: true},
		{name: "proxy gateway error", output: `go: example.com/m@v1.0.0: reading https://proxy.golang.org/example.com/m/@v/v1.0.0.mod: 502 Bad Gateway`, want: true},
		{name: "compile error", output: compileError, want: false},
		{name: "missing module version is not transient", output: `go: example.com/m@v9.9.9: reading https://proxy.golang.org/example.com/m/@v/v9.9.9.info: 404 Not Found`, want: false},
		{name: "network words without a download", output: "./main.go:3:1: unexpected EOF", want: false},
		{name: "download line and an unrelated compile error", output: "go: downloading example.com/dependency v1.0.0\n# example.com/app\n./main.go:4:1: syntax error: unexpected EOF, expected }", want: false},
		{name: "download URL and network error on different lines", output: "go: example.com/m@v1.0.0: reading https://proxy.golang.org/example.com/m/@v/v1.0.0.mod: 404 Not Found\nmain.go:9:2: i/o timeout in a string literal", want: false},
		{name: "empty output", output: "", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, IsTransientDownloadFailure([]byte(tt.output)))
		})
	}
}

func TestBuildRetriesTransientDownloadFailures(t *testing.T) {
	var commands []*exec.Cmd
	var waits []time.Duration
	dir := t.TempDir()
	env := []string{"CGO_ENABLED=0", "GOWORK=off"}

	output, err := Build(t.Context(), dir, []string{"-o", "plugin", "."},
		WithEnv(env), WithBackoff(time.Second),
		withSleep(&waits, nil),
		scripted(&commands, fails(proxyStreamError), fails(proxyStreamError), succeeds))

	require.NoError(t, err)
	assert.Equal(t, "built", string(output))
	require.Len(t, commands, 3)
	assert.Equal(t, []time.Duration{time.Second, 2 * time.Second}, waits, "each wait doubles")
	first, last := commands[0], commands[2]
	assert.Equal(t, []string{"go", "build", "-o", "plugin", "."}, append([]string{filepath.Base(first.Args[0])}, first.Args[1:]...))
	assert.Equal(t, dir, first.Dir)
	assert.Equal(t, env, first.Env)
	assert.Equal(t, first.Args, last.Args, "every attempt runs the same command")
	assert.Equal(t, dir, last.Dir)
}

func TestBuildDoesNotRetryOtherFailures(t *testing.T) {
	var commands []*exec.Cmd
	var waits []time.Duration

	output, err := Build(t.Context(), t.TempDir(), []string{"."},
		withSleep(&waits, nil), scripted(&commands, fails(compileError), succeeds))

	require.ErrorIs(t, err, errExit)
	assert.Equal(t, compileError, string(output))
	assert.Len(t, commands, 1, "a compile error fails at once")
	assert.Empty(t, waits)
}

func TestBuildStopsAfterTheLastAttempt(t *testing.T) {
	var commands []*exec.Cmd
	var waits []time.Duration

	output, err := Build(t.Context(), t.TempDir(), []string{"."}, WithAttempts(2),
		withSleep(&waits, nil), scripted(&commands, fails(proxyStreamError), fails(proxyStreamError+"\nsecond")))

	require.ErrorIs(t, err, errExit)
	assert.Contains(t, string(output), "second", "the last attempt's output is returned")
	assert.Len(t, commands, 2)
	assert.Equal(t, []time.Duration{defaultBackoff}, waits)
}

func TestBuildStopsWhenTheWaitIsCancelled(t *testing.T) {
	var commands []*exec.Cmd
	var waits []time.Duration

	_, err := Build(t.Context(), t.TempDir(), []string{"."},
		withSleep(&waits, context.Canceled), scripted(&commands, fails(proxyStreamError), succeeds))

	require.ErrorIs(t, err, errExit, "the build error is reported, not the cancellation")
	assert.Len(t, commands, 1)
	assert.Len(t, waits, 1)
}

func TestBuildRunsAtLeastOnce(t *testing.T) {
	var commands []*exec.Cmd

	_, err := Build(t.Context(), t.TempDir(), []string{"."}, WithAttempts(0), scripted(&commands, succeeds))

	require.NoError(t, err)
	assert.Len(t, commands, 1)
}

func TestSleepContext(t *testing.T) {
	require.NoError(t, sleepContext(t.Context(), time.Millisecond))

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, sleepContext(ctx, time.Hour), context.Canceled)
}

func TestBuildCompilesARealModule(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skipf("go command not available: %v", err)
	}
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "go.mod"), "module example.com/hello\n\ngo 1.22\n")
	writeFile(t, filepath.Join(dir, "main.go"), "package main\n\nfunc main() {}\n")
	output := filepath.Join(dir, "hello")

	out, err := Build(t.Context(), dir, []string{"-o", output, "."}, WithEnv(append(cleanEnv(t), "GOWORK=off", "GOFLAGS=-mod=mod")))

	require.NoError(t, err, "%s", out)
	assert.FileExists(t, output)
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
}

// cleanEnv is the current environment, which the real build needs for GOPATH, GOCACHE and PATH.
func cleanEnv(t *testing.T) []string {
	t.Helper()
	return os.Environ()
}
