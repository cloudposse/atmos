package toolchain

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/sync/semaphore"

	"github.com/cloudposse/atmos/pkg/filelock"
	"github.com/cloudposse/atmos/pkg/schema"
)

// Exercise the same installer in two processes. The holder starts a manager
// before the contender probes, and the contender has to recheck after waiting.
func TestSystemProcessLock(t *testing.T) {
	if raw := os.Getenv("ATMOS_PACKAGE_TEST_CHILD"); raw != "" {
		var cfg schema.AtmosConfiguration
		require.NoError(t, json.Unmarshal([]byte(raw), &cfg))
		setupTestIO(t)
		SetAtmosConfig(&cfg)
		ctx := t.Context()
		if os.Getenv("CANCEL_WAITER") != "" {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, 400*time.Millisecond)
			defer cancel()
		}
		_, err := RunPackageRequests(ctx, nil, PackageOptions{OnlyPackages: true, Action: "install"})
		if os.Getenv("CANCEL_WAITER") != "" {
			require.ErrorIs(t, err, context.DeadlineExceeded)
		} else {
			require.NoError(t, err)
		}
		return
	}
	cfg, root := packageFixture(t)
	brew := filepath.Join(root, "brew")
	body, err := os.ReadFile(brew)
	require.NoError(t, err)
	instrumented := strings.Replace(string(body), "install)", "install) : > \"$ROOT/started\"; while [ ! -f \"$ROOT/release\" ]; do /bin/sleep 0.02; done;", 1)
	require.NoError(t, os.WriteFile(brew, []byte(instrumented), 0o700))
	raw, err := json.Marshal(cfg)
	require.NoError(t, err)
	t.Setenv("ATMOS_PACKAGE_TEST_CHILD", string(raw))
	exe, err := os.Executable()
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	start := func(extra string) (*exec.Cmd, *bytes.Buffer) {
		cmd := exec.CommandContext(ctx, exe, "-test.run=^TestSystemProcessLock$")
		cmd.Env = append(os.Environ(), "CANCEL_WAITER="+extra)
		buf := new(bytes.Buffer)
		cmd.Stdout, cmd.Stderr = buf, buf
		require.NoError(t, cmd.Start())
		return cmd, buf
	}
	holder, holderLog := start("")
	require.Eventually(t, func() bool { _, err := os.Stat(filepath.Join(root, "started")); return err == nil }, 8*time.Second, 10*time.Millisecond)
	contender, contenderLog := start("")
	cancelled, cancelLog := start("1")
	err = cancelled.Wait()
	require.NoError(t, err, cancelLog.String())
	require.NoError(t, os.WriteFile(filepath.Join(root, "release"), nil, 0o600))
	err = holder.Wait()
	require.NoError(t, err, holderLog.String())
	err = contender.Wait()
	require.NoError(t, err, contenderLog.String())
	invocations, err := os.ReadFile(filepath.Join(root, "invocations"))
	require.NoError(t, err)
	require.Equal(t, 1, strings.Count(string(invocations), "install --formula"))
}

type observerViewport struct {
	mu   sync.Mutex
	data bytes.Buffer
	seen chan struct{}
	once sync.Once
	rows []string
}

func (w *observerViewport) SetInstallRows(rows []string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.rows = append(w.rows, rows...)
}

func (w *observerViewport) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n, err := w.data.Write(p)
	if strings.Contains(w.data.String(), "host working") {
		w.once.Do(func() { close(w.seen) })
	}
	return n, err
}

func TestSystemMixedDownloadOverlap(t *testing.T) {
	for _, cancelDownload := range []bool{false, true} {
		name := "complete"
		if cancelDownload {
			name = "cancel"
		}
		t.Run(name, func(t *testing.T) { testMixedDownload(t, cancelDownload) })
	}
}

func testMixedDownload(t *testing.T, cancelDownload bool) {
	t.Helper()
	cfg, root := packageFixture(t)
	brew := filepath.Join(root, "brew")
	body, err := os.ReadFile(brew)
	require.NoError(t, err)
	instrumented := strings.Replace(string(body), "install)", `install) echo 'host working'; while [ ! -f "$ROOT/download" ]; do /bin/sleep 0.02; done;`, 1)
	require.NoError(t, os.WriteFile(brew, []byte(instrumented), 0o700))

	// The manager output and HTTP request synchronize the two jobs. The timer
	// only bounds a deadlock, including a regression in cancellation handling.
	watchdog, stop := context.WithTimeout(t.Context(), time.Minute)
	defer stop()
	ctx, cancel := context.WithCancel(watchdog)
	defer cancel()
	w := &observerViewport{seen: make(chan struct{})}
	server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/widget" {
			http.NotFound(rw, r)
			return
		}
		select {
		case <-w.seen:
		case <-watchdog.Done():
			t.Error("download stalled waiting for live manager output")
			return
		case <-r.Context().Done():
			return
		}
		if cancelDownload {
			cancel()
			select {
			case <-r.Context().Done():
			case <-watchdog.Done():
				t.Error("download did not observe cancellation")
			}
			return
		}
		if err := os.WriteFile(filepath.Join(root, "download"), nil, 0o600); err != nil {
			t.Error(err)
		}
		_, _ = io.WriteString(rw, "#!/bin/sh\nexit 0\n")
	}))
	defer server.Close()
	cfg.Toolchain.Registries[0].Tools["vendor/widget"] = map[string]any{"type": "http", "url": server.URL + "/widget", "format": "raw"}
	_, err = RunPackageRequests(ctx, []string{"headers@present", "vendor/widget@1.0"}, PackageOptions{Action: "install", MaxConcurrency: 2, Display: func(label string, run func(io.Writer) error) error { return run(w) }})
	require.Contains(t, w.rows, "Installing vendor/widget@1.0")
	require.Contains(t, w.data.String(), "host working")
	manifest, readErr := LoadToolVersions(cfg.Toolchain.VersionsFile)
	require.NoError(t, readErr)
	binary := NewInstallerForConfig(cfg).GetBinaryPath("vendor", "widget", "1.0", "")
	if cancelDownload {
		require.ErrorIs(t, err, context.Canceled)
		require.NotContains(t, manifest.Tools, "vendor/widget")
		require.NoFileExists(t, binary)
		require.NoFileExists(t, filepath.Join(root, "openssl@3.ready"))
		return
	}
	require.NoError(t, err)
	require.Contains(t, w.data.String(), "manager progress")
	require.Equal(t, []string{"1.0"}, manifest.Tools["vendor/widget"])
	require.FileExists(t, binary)
}

func TestSystemPartialPackageOutcomes(t *testing.T) {
	cfg, root := packageFixture(t)
	brew := filepath.Join(root, "brew")
	body, err := os.ReadFile(brew)
	require.NoError(t, err)
	body = bytes.Replace(body, []byte(`for pkg;do : > "$ROOT/$pkg.ready";done`), []byte(`: > "$ROOT/openssl@3.ready"`), 1)
	require.NoError(t, os.WriteFile(brew, body, 0o700))
	t.Setenv("EXIT_CODE", "17")
	items := []SystemSelection{}
	for _, name := range []string{"headers", "system:jq"} {
		s, err := ResolveSystem(t.Context(), cfg, name, "", true)
		require.NoError(t, err)
		items = append(items, *s)
	}
	results, err := applySystemGroup(t.Context(), cfg, "brew", items, groupExecution{capacity: semaphore.NewWeighted(1), progress: func(string) {}})
	require.ErrorContains(t, err, "exit status 17")
	require.ErrorContains(t, err, "jq@1.7")
	require.Equal(t, []packageOutcome{{"openssl@3", resultInstalled}, {"jq@1.7", resultFailed}}, results)
}

func TestSystemManifestGuardAndLocalSelection(t *testing.T) {
	cfg, dir := packageFixture(t)
	for _, args := range [][]string{{"system:jq@1.6"}, {"system:jq@1.7", "vendor/foo@>=1"}} {
		_, err := RunPackageRequests(t.Context(), args, PackageOptions{Action: "install"})
		require.Error(t, err)
		require.NoFileExists(t, filepath.Join(dir, "invocations"))
	}
	for _, body := range []string{"bad\n", "native 1.0\n", ""} {
		require.NoError(t, os.WriteFile(cfg.Toolchain.VersionsFile, []byte(body), 0o600))
		handled, err := RunPackageRequests(t.Context(), nil, PackageOptions{Action: "install"})
		require.NoError(t, err)
		require.False(t, handled)
	}
	require.NoError(t, os.Remove(cfg.Toolchain.VersionsFile))
	handled, err := RunPackageRequests(t.Context(), nil, PackageOptions{Action: "install"})
	require.NoError(t, err)
	require.False(t, handled)
	cfg.Toolchain.Prefer = []string{"atmos"}
	delete(cfg.Toolchain.Aliases, "jq")
	bin := NewInstallerForConfig(cfg).GetBinaryPath("owner", "jq", "2.0", "")
	require.NoError(t, os.MkdirAll(filepath.Dir(bin), 0o700))
	require.NoError(t, os.WriteFile(bin, []byte("#!/bin/sh\nexit 0"), 0o700))
	_, err = ResolveInstalledSystem(t.Context(), cfg, "system:jq", ">=1")
	require.ErrorIs(t, err, errSystemUnavailable)
	cfg.Toolchain.Aliases["jq"] = "owner/jq"
	s, err := ResolveInstalledSystem(t.Context(), cfg, "system:jq", ">=1")
	require.NoError(t, err)
	require.Equal(t, bin, s.Binary)
	for _, pin := range []string{"<1", "present", "1.1", "3:1.2-3"} {
		s, err = ResolveInstalledSystem(t.Context(), cfg, "system:jq", pin)
		require.True(t, errors.Is(err, errSystemUnavailable), fmt.Sprint(s, err))
	}
}

func TestSystemReadyBeforeProvisioning(t *testing.T) {
	cfg, dir := packageFixture(t)
	bin := NewInstallerForConfig(cfg).GetBinaryPath("jqlang", "jq", "1.7", "")
	require.NoError(t, os.MkdirAll(filepath.Dir(bin), 0o700))
	require.NoError(t, os.WriteFile(bin, []byte("#!/bin/sh\nexit 0"), 0o700))
	for _, order := range [][]string{{"brew", "atmos"}, {"atmos", "brew"}} {
		cfg.Toolchain.Prefer = order
		for _, explicit := range []bool{true, false} {
			s, err := ResolveSystem(t.Context(), cfg, "system:jq", "1.7", explicit)
			require.NoError(t, err)
			require.True(t, s.Ready)
			require.Equal(t, bin, s.Binary)
		}
		_, err := RunPackageRequests(t.Context(), []string{"system:jq@1.7"}, PackageOptions{Action: "install"})
		require.NoError(t, err)
		require.NoFileExists(t, filepath.Join(dir, "invocations"))
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir, "jq.ready"), nil, 0o600))
	for _, order := range [][]string{{"atmos", "brew"}, {"brew", "atmos"}} {
		cfg.Toolchain.Prefer = order
		s, err := ResolveSystem(t.Context(), cfg, "system:jq", "1.7", true)
		require.NoError(t, err)
		require.True(t, s.Ready)
		require.Equal(t, order[0], s.Manager)
	}
}

func TestSystemStatusReportsInstalledRevision(t *testing.T) {
	cfg, dir := packageFixture(t)
	cfg.Toolchain.Prefer = []string{"brew"}
	require.NoError(t, os.WriteFile(filepath.Join(dir, "jq.ready"), nil, 0o600))
	stdout := captureDataOutput(t)
	for _, tc := range []struct{ pin, row string }{
		{"1.7", "system:jq\t1.7\tbrew:jq\t1.7\tinstalled"},
		{"1.8", "system:jq\t1.8\t-\t1.7\tunavailable"},
	} {
		require.NoError(t, os.WriteFile(cfg.Toolchain.VersionsFile, []byte("system:jq "+tc.pin+"\n"), 0o600))
		_, err := RunPackageRequests(t.Context(), nil, PackageOptions{OnlyPackages: true, Action: "status"})
		require.NoError(t, err)
		require.Contains(t, stdout.String(), "INSTALLED VERSION")
		require.Contains(t, stdout.String(), tc.row)
		stdout.Reset()
	}
}

func TestSystemScopedNativeProvisionAndFreeze(t *testing.T) {
	cfg, dir := packageFixture(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "#!/bin/sh\nexit 0\n") }))
	defer server.Close()
	cfg.Toolchain.Prefer = []string{"atmos"}
	cfg.Toolchain.Registries[0].Tools["vendor/widget"] = map[string]any{"type": "http", "url": server.URL + "/widget", "format": "raw"}
	cfg.Toolchain.Aliases["widget"] = "vendor/widget"
	cfg.Toolchain.UseLockFile = true
	cfg.Toolchain.LockFile = filepath.Join(dir, "scope.lock.yaml")
	// The active project has a different installation root. Provisioning a
	// dependency must use the passed config for metadata, artifacts and lock.
	other := *cfg
	other.Toolchain.InstallPath = filepath.Join(dir, "other")
	SetAtmosConfig(&other)
	api := NewMockGitHubAPI()
	api.SetReleases("vendor", "widget", []string{"1.0", "1.2", "2.0"})
	SetGitHubAPI(api)
	t.Cleanup(ResetGitHubAPI)
	s, err := ResolveSystem(t.Context(), cfg, "system:widget", ">=1 <2", false)
	require.NoError(t, err)
	require.Equal(t, "1.2", s.Pin)
	require.NoError(t, s.LoadNativeMetadata(cfg))
	bin, err := EnsureSystemDependency(cfg, s, true)
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(bin, filepath.Join(dir, "bin")))
	require.FileExists(t, bin)
	require.NoDirExists(t, filepath.Join(dir, "other", "bin"))
	locked, err := os.ReadFile(cfg.Toolchain.LockFile)
	require.NoError(t, err)
	cfg.Toolchain.FrozenLockFile = true
	for _, request := range []string{"present", ">=1 <2", "1.2"} {
		s, err = ResolveSystem(t.Context(), cfg, "system:widget", request, false)
		require.NoError(t, err)
		require.True(t, s.Ready)
		got, err := EnsureSystemDependency(cfg, s, false)
		require.NoError(t, err)
		require.Equal(t, bin, got)
	}
	require.NoError(t, os.Remove(bin))
	s, err = ResolveSystem(t.Context(), cfg, "system:widget", "<2", true)
	require.NoError(t, err)
	require.False(t, s.Ready)
	require.Equal(t, "1.2", s.Pin)
	_, err = ResolveSystem(t.Context(), cfg, "system:widget", ">4", true)
	require.ErrorIs(t, err, errSystemUnavailable)
	after, err := os.ReadFile(cfg.Toolchain.LockFile)
	require.NoError(t, err)
	require.Equal(t, locked, after)
	cfg.Toolchain.FrozenLockFile = false
	_, err = ResolveSystem(t.Context(), cfg, "system:widget", ">4", false)
	require.ErrorIs(t, err, errSystemUnavailable)
	api.SetError("vendor", "widget", errors.New("registry transport failed"))
	_, err = ResolveSystem(t.Context(), cfg, "system:widget", ">4", false)
	require.ErrorContains(t, err, "registry transport failed")
	require.NoError(t, os.Remove(cfg.Toolchain.LockFile))
	require.NoError(t, os.WriteFile(cfg.Toolchain.VersionsFile, []byte("vendor/widget 1.2\n"), 0o600))
	s, err = ResolveSystem(t.Context(), cfg, "system:widget", "present", false)
	require.NoError(t, err)
	require.Equal(t, "1.2", s.Pin)
	require.NoError(t, os.WriteFile(cfg.Toolchain.LockFile, []byte("bad: [\n"), 0o600))
	_, err = ResolveSystem(t.Context(), cfg, "system:widget", "present", false)
	require.Error(t, err)
}

func TestSystemNixProjectTransaction(t *testing.T) {
	cfg, root := packageFixture(t)
	cfg.Toolchain.Prefer = []string{"nix"}
	exe := filepath.Join(root, "nix")
	t.Setenv("PROFILE", nixProfile(cfg))
	require.NoError(t, os.WriteFile(exe, []byte(`#!/bin/sh
case "$1 $2" in
"eval "*) echo 1.7;;
"profile install") [ "$4" = "$PROFILE" ] || exit 9; : > "$PROFILE";echo "$*" >> "$ROOT/nix.log";;
"profile list") printf '{"version":3,"elements":{"jq":{"active":true,"originalUrl":"flake:nixpkgs","attrPath":"packages.os.jq","storePaths":["%s/hash-jq-1.7"]}}}\n' "$ROOT";;
esac`), 0o700))
	for range 2 {
		_, err := RunPackageRequests(t.Context(), []string{"system:jq@1.7"}, PackageOptions{Action: "install"})
		require.NoError(t, err)
	}
	got, err := os.ReadFile(filepath.Join(root, "nix.log"))
	require.NoError(t, err)
	require.Equal(t, 1, strings.Count(string(got), "profile install"))
	other := *cfg
	other.Toolchain.VersionsFile = filepath.Join(root, "second")
	require.NotEqual(t, nixProfile(cfg), nixProfile(&other))
}

func TestSystemAliasConflictAndLinkOwnership(t *testing.T) {
	cfg, root := packageFixture(t)
	cfg.Toolchain.Aliases["also-jq"] = "project/jq"
	cfg.Toolchain.Registries[0].Tools["project/jq"] = map[string]any{"type": "system", "managers": map[string]any{"brew": "jq"}}
	for _, args := range [][]string{{"also-jq@1.0"}, {"system:jq@1.7", "also-jq@1.0"}} {
		_, err := RunPackageRequests(t.Context(), args, PackageOptions{Action: "install"})
		require.Error(t, err)
		require.NoFileExists(t, filepath.Join(root, "invocations"))
	}
	bin := filepath.Join(root, "1.7", "bin", "jq")
	dir, err := SystemBinaryDir(bin)
	require.NoError(t, err)
	_, err = SystemBinaryDir(bin)
	require.NoError(t, err)
	link := filepath.Join(dir, "jq")
	require.NoError(t, os.Remove(link))
	require.NoError(t, os.WriteFile(link, nil, 0o700))
	_, err = SystemBinaryDir(bin)
	require.ErrorContains(t, err, "unexpected executable link")
}

func TestSystemManagerDatabaseLock(t *testing.T) {
	cfg, root := packageFixture(t)
	cfg.Toolchain.Prefer = []string{"apt"}
	for name, body := range map[string]string{
		"apt-cache": `if [ -f "$ROOT/apt.ready" ];then state=1.7-1;else state='(none)';fi
printf 'jq:\n  Installed: %s\n  Candidate: 1.7-1\n' "$state"`,
		"dpkg-query": `echo "$ROOT/1.7/bin/jq"`,
		"sudo":       `[ "$1" = "-n" ] && [ "$2" = "--" ] || exit 13; shift 2; exec "$@"`,
		"apt-get":    `echo called >> "$ROOT/apt.calls";echo 'E: Could not get lock /var/lib/dpkg/lock-frontend. It is held by process 1234 (apt)' >&2;exit 100`,
	} {
		require.NoError(t, os.WriteFile(filepath.Join(root, name), []byte("#!/bin/sh\n"+body), 0o700))
	}
	s, err := ResolveSystem(t.Context(), cfg, "system:jq", "1.7", true)
	require.NoError(t, err)
	var progress []string
	results, err := applySystemGroup(t.Context(), cfg, "apt", []SystemSelection{*s}, groupExecution{capacity: semaphore.NewWeighted(1), progress: func(line string) {
		progress = append(progress, line)
		if strings.HasPrefix(line, "Waiting") {
			require.NoError(t, os.WriteFile(filepath.Join(root, "apt.ready"), nil, 0o600))
		}
	}})
	require.NoError(t, err)
	require.Contains(t, progress, "Waiting for apt database lock")
	require.Equal(t, []packageOutcome{{"jq@1.7", resultSkipped}}, results)
	calls, err := os.ReadFile(filepath.Join(root, "apt.calls"))
	require.NoError(t, err)
	require.Equal(t, "called\n", string(calls))
	require.NoError(t, os.Remove(filepath.Join(root, "apt.ready")))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, err = applySystemGroup(ctx, cfg, "apt", []SystemSelection{*s}, groupExecution{capacity: semaphore.NewWeighted(1), progress: func(line string) {
		if strings.HasPrefix(line, "Waiting") {
			cancel()
		}
	}})
	require.ErrorIs(t, err, context.Canceled)
}

func TestSystemWaitingTransactionLeavesCapacityForDownload(t *testing.T) {
	cfg, root := packageFixture(t)
	downloaded := make(chan struct{})
	var once sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() { close(downloaded) })
		_, _ = io.WriteString(w, "#!/bin/sh\nexit 0\n")
	}))
	defer server.Close()
	cfg.Toolchain.Registries[0].Tools["vendor/widget"] = map[string]any{"type": "http", "url": server.URL + "/widget", "format": "raw"}
	lock, err := systemLockPath(cfg, "brew:"+filepath.Join(root, "1.7"))
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	held := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- filelock.New(lock).WithExclusive(ctx, func() error {
			close(held)
			select {
			case <-downloaded:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()
	<-held
	_, err = RunPackageRequests(ctx, []string{"vendor/widget@1.0", "headers@present"}, PackageOptions{Action: "install", MaxConcurrency: 1})
	require.NoError(t, err)
	require.NoError(t, <-done)
	require.FileExists(t, filepath.Join(root, "openssl@3.ready"))
}

func TestSystemQueuedSelectionReusesNewNativeInstallation(t *testing.T) {
	cfg, root := packageFixture(t)
	pending, err := ResolveSystem(t.Context(), cfg, "system:jq", "1.7", true)
	require.NoError(t, err)
	require.False(t, pending.Ready)
	require.Equal(t, "brew", pending.Manager)
	bin := NewInstallerForConfig(cfg).GetBinaryPath("jqlang", "jq", "1.7", "")
	require.NoError(t, os.MkdirAll(filepath.Dir(bin), 0o700))
	require.NoError(t, os.WriteFile(bin, []byte("#!/bin/sh\nexit 0\n"), 0o700))
	result, err := applySystemGroup(t.Context(), cfg, "brew", []SystemSelection{*pending}, groupExecution{capacity: semaphore.NewWeighted(1), progress: func(string) {}})
	require.NoError(t, err)
	require.Equal(t, resultSkipped, result[0].result)
	require.NoFileExists(t, filepath.Join(root, "invocations"))
}

func TestWindowsIsolatedExecutableWithoutSymlinkPrivilege(t *testing.T) {
	base, from := t.TempDir(), t.TempDir()
	binary := filepath.Join(from, "probe.exe")
	require.NoError(t, os.WriteFile(binary, []byte("one"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(from, "sibling.exe"), []byte("wrong"), 0o700))
	cache, err := os.OpenRoot(base)
	require.NoError(t, err)
	defer cache.Close()
	linked, err := windowsBinaryDir(binary, cache)
	require.NoError(t, err)
	require.Equal(t, base, linked)
	_, err = windowsBinaryDir(binary, cache)
	require.NoError(t, err)
	target, err := os.Lstat(filepath.Join(linked, "probe.exe"))
	require.NoError(t, err)
	require.True(t, target.Mode().IsRegular())
	require.True(t, sameBinaryFile(binary, filepath.Join(linked, "probe.exe")))
	// Replacing a host executable leaves an old hard link on disk. The new
	// invocation must see the new content and expose only the new executable.
	require.NoError(t, os.Remove(binary))
	require.NoError(t, os.WriteFile(binary, []byte("two"), 0o700))
	dir, err := windowsBinaryDir(binary, cache)
	require.NoError(t, err)
	require.NotEqual(t, base, dir)
	require.NoFileExists(t, filepath.Join(dir, "sibling.exe"))
	got, err := os.ReadFile(filepath.Join(dir, "probe.exe"))
	require.NoError(t, err)
	require.Equal(t, "two", string(got))
	again, err := windowsBinaryDir(binary, cache)
	require.NoError(t, err)
	require.Equal(t, dir, again)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "probe.exe"), []byte("tampered"), 0o700))
	_, err = windowsBinaryDir(binary, cache)
	require.ErrorContains(t, err, "unexpected executable content")
}
