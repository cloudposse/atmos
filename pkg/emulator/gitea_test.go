package emulator

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/container"
)

// fakeGiteaExecer is a giteaExecer stub: it records the last command/options and
// returns a configured error, optionally writing canned text to the exec streams.
type fakeGiteaExecer struct {
	err     error
	stdout  string
	stderr  string
	lastCmd []string
	lastOpt *container.ExecOptions
}

func (f *fakeGiteaExecer) Exec(_ context.Context, _ string, cmd []string, opts *container.ExecOptions) error {
	f.lastCmd = cmd
	f.lastOpt = opts
	if opts != nil {
		if opts.Stdout != nil && f.stdout != "" {
			_, _ = io.WriteString(opts.Stdout, f.stdout)
		}
		if opts.Stderr != nil && f.stderr != "" {
			_, _ = io.WriteString(opts.Stderr, f.stderr)
		}
	}
	return f.err
}

func TestEnsureGiteaAdmin(t *testing.T) {
	t.Run("creates admin as git user against the installed config", func(t *testing.T) {
		exec := &fakeGiteaExecer{}
		require.NoError(t, ensureGiteaAdmin(context.Background(), exec, "cid"))

		// Command must target the admin-create CLI with the throwaway creds + config.
		joined := strings.Join(exec.lastCmd, " ")
		assert.Contains(t, joined, "admin user create")
		assert.Contains(t, joined, "--username "+giteaAdminUser)
		assert.Contains(t, joined, "--config "+giteaConfigPath)
		// Must run as the unprivileged image account so files/DB stay correctly owned.
		require.NotNil(t, exec.lastOpt)
		assert.Equal(t, giteaRunAsUser, exec.lastOpt.User)
	})

	t.Run("idempotent when the user already exists", func(t *testing.T) {
		// Gitea reports "user already exists" on a repeat run; treat it as success.
		exec := &fakeGiteaExecer{err: errors.New("exit status 1"), stderr: "Command error: user already exists [name: atmos]"}
		assert.NoError(t, ensureGiteaAdmin(context.Background(), exec, "cid"))
	})

	t.Run("propagates a genuine failure", func(t *testing.T) {
		exec := &fakeGiteaExecer{err: errors.New("exit status 1"), stderr: "permission denied"}
		assert.Error(t, ensureGiteaAdmin(context.Background(), exec, "cid"))
	})
}

func TestEnsureGiteaRepo(t *testing.T) {
	t.Run("created (201) is success and uses admin basic auth", func(t *testing.T) {
		var gotAuth bool
		var gotPath string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			user, pass, ok := r.BasicAuth()
			gotAuth = ok && user == giteaAdminUser && pass == giteaAdminPassword
			gotPath = r.URL.Path
			w.WriteHeader(http.StatusCreated)
		}))
		defer srv.Close()

		require.NoError(t, ensureGiteaRepo(context.Background(), srv.URL))
		assert.True(t, gotAuth, "must authenticate as the gitea admin")
		assert.Equal(t, "/api/v1/user/repos", gotPath)
	})

	t.Run("conflict (409) is an idempotent success", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusConflict)
		}))
		defer srv.Close()

		assert.NoError(t, ensureGiteaRepo(context.Background(), srv.URL))
	})

	t.Run("cancelled context aborts the retry loop", func(t *testing.T) {
		// A 500 keeps the loop retrying; a cancelled context must end it promptly.
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer srv.Close()

		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		assert.Error(t, ensureGiteaRepo(ctx, srv.URL))
	})
}

type privateGitea struct {
	fakeGiteaExecer
	inspectErr error
}

func (p *privateGitea) InternalInstanceID(_ context.Context, _, _, network string) (string, error) {
	if network != "private" {
		return "", errors.New("unexpected network")
	}
	return "verified", p.inspectErr
}

func TestInternalGiteaBootstrap(t *testing.T) {
	for _, code := range []string{"201", "409"} {
		t.Run(code, func(t *testing.T) {
			runtime := &privateGitea{fakeGiteaExecer: fakeGiteaExecer{stdout: code}}
			require.NoError(t, bootstrapInternalGitea(t.Context(), runtime, "cid", "local/emulator/gitea", []string{"--network", "private"}))
			cmd := strings.Join(runtime.lastCmd, " ")
			require.Contains(t, cmd, "http://127.0.0.1:3000/api/v1/user/repos")
			require.NotContains(t, cmd, giteaAdminUser+":"+giteaAdminPassword)
			require.True(t, runtime.lastOpt.AttachStdin)
			data, err := io.ReadAll(runtime.lastOpt.Stdin)
			require.NoError(t, err)
			require.Contains(t, string(data), giteaAdminUser+":"+giteaAdminPassword)
		})
	}
	t.Run("inspection", func(t *testing.T) {
		runtime := &privateGitea{inspectErr: errors.New("inspect failed")}
		require.ErrorIs(t, bootstrapInternalGitea(t.Context(), runtime, "cid", "instance", []string{"--net=private"}), runtime.inspectErr)
		require.Empty(t, runtime.lastCmd)
	})
	t.Run("no-override", func(t *testing.T) {
		runtime := &privateGitea{}
		require.Error(t, bootstrapInternalGitea(t.Context(), runtime, "cid", "instance", nil))
		require.Empty(t, runtime.lastCmd)
	})
	t.Run("cancel", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		runtime := &privateGitea{fakeGiteaExecer: fakeGiteaExecer{stdout: "403"}}
		require.ErrorIs(t, bootstrapInternalGitea(ctx, runtime, "cid", "instance", []string{"--network=private"}), context.Canceled)
	})
}
