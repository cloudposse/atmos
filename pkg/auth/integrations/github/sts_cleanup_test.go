package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

func TestGitHubSTSCleanupContinuesAfterGitConfigRemovalFailure(t *testing.T) {
	for _, mode := range []string{GitConfigModeEnv, GitConfigModeFile} {
		for _, partial := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/partial=%t", mode, partial), func(t *testing.T) {
				t.Setenv("ATMOS_XDG_DATA_HOME", t.TempDir())
				integ := newIntegration(t, "realmA", &schema.IntegrationSpec{GitConfigMode: mode, TokenEnv: "GH_TOKEN"}, &schema.IntegrationVia{Provider: "atmos-pro"})
				tokens := []stsToken{
					{Host: "github.com", Owner: "first", Token: "synthetic-first", ExpiresAt: rfc3339(time.Now().Add(time.Hour))},
					{Host: "github.com", Owner: "second", Token: "synthetic-second", ExpiresAt: rfc3339(time.Now().Add(time.Hour))},
				}
				require.NoError(t, integ.writeState(&gitSTSState{Tokens: tokens}))
				// A nonempty directory makes removal fail on every platform, while
				// leaving state writable so failed revocations can still be recorded.
				configPath := filepath.Join(integ.stateDir(), configFileName)
				require.NoError(t, os.Mkdir(configPath, dirPerms))
				marker := filepath.Join(configPath, "block-removal")
				require.NoError(t, os.WriteFile(marker, nil, filePerms))
				var requests atomic.Int32
				var fail atomic.Bool
				fail.Store(partial)
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					requests.Add(1)
					if fail.Load() && r.Header.Get("Authorization") == "Bearer synthetic-second" {
						w.WriteHeader(http.StatusInternalServerError)
						return
					}
					w.WriteHeader(http.StatusNoContent)
				}))
				defer server.Close()
				oldBase := githubAPIBaseURL
				githubAPIBaseURL = server.URL
				defer func() { githubAPIBaseURL = oldBase }()

				cleanupErr := integ.Cleanup(t.Context())

				var pathErr *os.PathError
				require.True(t, errors.As(cleanupErr, &pathErr), "return the config removal error")
				assert.Equal(t, configPath, pathErr.Path)
				assert.EqualValues(t, 2, requests.Load(), "attempt every revocation despite the removal failure")
				assert.False(t, integ.hasFreshState())
				env, err := integ.Environment()
				require.NoError(t, err)
				assert.Empty(t, env, "pending credentials must not be exported through a leftover config")
				if partial {
					assert.ErrorIs(t, cleanupErr, errUtils.ErrGitHubTokenRevokeFailed)
					state, err := integ.readState()
					require.NoError(t, err)
					assert.Empty(t, state.Tokens)
					assert.Equal(t, tokens[1:], state.PendingRevocations)
				} else {
					assert.NotErrorIs(t, cleanupErr, errUtils.ErrGitHubTokenRevokeFailed)
					assert.NoFileExists(t, filepath.Join(integ.stateDir(), stateFileName))
				}
				require.NoError(t, os.Remove(marker))
				require.NoError(t, os.Remove(configPath))
				fail.Store(false)
				require.NoError(t, integ.Cleanup(t.Context()))
				wantRequests := int32(2)
				if partial {
					wantRequests++
				}
				assert.Equal(t, wantRequests, requests.Load(), "retry only failed revocations")
			})
		}
	}
}

func TestGitHubSTSEnvironmentSkipsPendingTokensInExistingConfig(t *testing.T) {
	t.Setenv("ATMOS_XDG_DATA_HOME", t.TempDir())
	integ := newIntegration(t, "realmA", &schema.IntegrationSpec{GitConfigMode: GitConfigModeFile, TokenEnv: "GH_TOKEN"}, &schema.IntegrationVia{Provider: "atmos-pro"})
	tokens := []stsToken{{Host: "github.com", Owner: "first", Token: "synthetic-pending"}}
	require.NoError(t, integ.writeState(&gitSTSState{PendingRevocations: tokens}))
	require.NoError(t, integ.writeGitConfigFile(tokens))

	env, err := integ.Environment()

	require.NoError(t, err)
	assert.Empty(t, env, "an existing config must not reactivate pending tokens")
}

func TestGitHubSTSExecuteConfigWriteFailureKeepsTokensPending(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires Unix file permissions enforced for an unprivileged user")
	}
	t.Setenv("ATMOS_XDG_DATA_HOME", t.TempDir())
	integ := newIntegration(t, "realmA", &schema.IntegrationSpec{GitConfigMode: GitConfigModeFile, TokenEnv: "GH_TOKEN"}, &schema.IntegrationVia{Provider: "atmos-pro"})
	oldTokens := []stsToken{{Host: "github.com", Owner: "first", Token: "synthetic-pending"}}
	require.NoError(t, integ.writeState(&gitSTSState{PendingRevocations: oldTokens}))
	require.NoError(t, integ.writeGitConfigFile(oldTokens))
	configPath := filepath.Join(integ.stateDir(), configFileName)
	require.NoError(t, os.Chmod(configPath, 0o400))
	t.Cleanup(func() { _ = os.Chmod(configPath, filePerms) })
	newTokens := []stsToken{{Host: "github.com", Owner: "first", Token: "synthetic-new", ExpiresAt: rfc3339(time.Now().Add(time.Hour))}}
	server := stsServer(t, http.StatusOK, stsResponse{Tokens: newTokens})
	defer server.Close()

	require.ErrorIs(t, integ.Execute(t.Context(), proCreds(server.URL)), errUtils.ErrGitSTSStateWrite)

	env, err := integ.Environment()
	require.NoError(t, err)
	assert.Empty(t, env, "failed publication must not expose the old pending config")
	assert.False(t, integ.hasFreshState(), "failed publication must not suppress the next mint")
	state, err := integ.readState()
	require.NoError(t, err)
	assert.Empty(t, state.Tokens)
	assert.Equal(t, append(oldTokens, newTokens...), state.PendingRevocations, "both old and new tokens must remain retryable")
}

func TestGitHubSTSExecutePreservesUnreadableState(t *testing.T) {
	for _, corrupt := range []bool{false, true} {
		t.Run(fmt.Sprintf("corrupt JSON=%t", corrupt), func(t *testing.T) {
			if !corrupt && (runtime.GOOS == "windows" || os.Geteuid() == 0) {
				t.Skip("requires Unix file permissions enforced for an unprivileged user")
			}
			t.Setenv("ATMOS_XDG_DATA_HOME", t.TempDir())
			integ := newIntegration(t, "realmA", nil, &schema.IntegrationVia{Provider: "atmos-pro"})
			require.NoError(t, integ.writeState(&gitSTSState{PendingRevocations: []stsToken{{Token: "synthetic-pending"}}}))
			path := filepath.Join(integ.stateDir(), stateFileName)
			original, err := os.ReadFile(path)
			require.NoError(t, err)
			if corrupt {
				original = append(original, '{')
				require.NoError(t, os.WriteFile(path, original, filePerms))
			} else {
				require.NoError(t, os.Chmod(path, 0))
				t.Cleanup(func() { _ = os.Chmod(path, filePerms) })
			}
			var mints atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				mints.Add(1)
				assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{"success": true, "data": stsResponse{
					Tokens: []stsToken{{Token: "synthetic-new"}},
				}}))
			}))
			defer server.Close()

			err = integ.Execute(t.Context(), proCreds(server.URL))

			assert.ErrorIs(t, err, errUtils.ErrGitSTSStateRead)
			assert.Zero(t, mints.Load(), "do not mint tokens when existing retry state cannot be read")
			require.NoError(t, os.Chmod(path, filePerms))
			current, err := os.ReadFile(path)
			require.NoError(t, err)
			assert.Equal(t, original, current, "failed reads must not replace existing retry records")
		})
	}
}

func TestGitHubSTSExecuteAfterPartialCleanupMintsCompleteState(t *testing.T) {
	for _, mode := range []string{GitConfigModeEnv, GitConfigModeFile} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("ATMOS_XDG_DATA_HOME", t.TempDir())
			var mints, pendingRevocations atomic.Int32
			mintServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				mint := mints.Add(1)
				var tokens []stsToken
				for _, owner := range []string{"first", "second"} {
					tokens = append(tokens, stsToken{Host: "github.com", Owner: owner,
						Token: fmt.Sprintf("synthetic-%s-%d", owner, mint), ExpiresAt: rfc3339(time.Now().Add(time.Hour))})
				}
				assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{"success": true, "data": stsResponse{Tokens: tokens}}))
			}))
			defer mintServer.Close()
			revokeServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") == "Bearer synthetic-second-1" && pendingRevocations.Add(1) == 1 {
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				w.WriteHeader(http.StatusNoContent)
			}))
			defer revokeServer.Close()
			oldBase := githubAPIBaseURL
			githubAPIBaseURL = revokeServer.URL
			defer func() { githubAPIBaseURL = oldBase }()
			integ := newIntegration(t, "realmA", &schema.IntegrationSpec{GitConfigMode: mode}, &schema.IntegrationVia{Provider: "atmos-pro"})
			require.NoError(t, integ.Execute(t.Context(), proCreds(mintServer.URL)))
			require.ErrorIs(t, integ.Cleanup(t.Context()), errUtils.ErrGitHubTokenRevokeFailed)

			assert.False(t, integ.hasFreshState(), "retry records must not count as complete authentication")
			require.NoError(t, integ.Execute(t.Context(), proCreds(mintServer.URL)))

			assert.EqualValues(t, 2, mints.Load(), "authentication must mint the complete owner set again")
			state, err := integ.readState()
			require.NoError(t, err)
			require.Len(t, state.Tokens, 2)
			assert.Equal(t, "synthetic-first-2", state.Tokens[0].Token)
			assert.Equal(t, "synthetic-second-2", state.Tokens[1].Token)
			require.NoError(t, integ.Cleanup(t.Context()))
			assert.EqualValues(t, 2, pendingRevocations.Load(), "the failed old token must still be retried after minting")
		})
	}
}

func TestGitHubSTSWriteStateReplacesCompletedFile(t *testing.T) {
	t.Setenv("ATMOS_XDG_DATA_HOME", t.TempDir())
	integ := newIntegration(t, "realmA", nil, &schema.IntegrationVia{Provider: "atmos-pro"})
	original := &gitSTSState{Tokens: []stsToken{{Token: "synthetic-original"}}}
	require.NoError(t, integ.writeState(original))
	path := filepath.Join(integ.stateDir(), stateFileName)
	replacement := &gitSTSState{Tokens: []stsToken{{Token: "synthetic-replacement"}}}

	require.NoError(t, integ.writeState(replacement))

	current, err := integ.readState()
	require.NoError(t, err)
	assert.Equal(t, replacement, current)
	if runtime.GOOS != "windows" {
		info, statErr := os.Stat(path)
		require.NoError(t, statErr)
		assert.Zero(t, info.Mode().Perm()&0o077, "state must remain private")
	}
	entries, err := os.ReadDir(integ.stateDir())
	require.NoError(t, err)
	assert.Len(t, entries, 1, "temporary files must be removed")
}

func TestGitHubSTSWriteStatePreservesOpenReader(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("ordinary Go file handles on Windows do not permit delete sharing")
	}
	t.Setenv("ATMOS_XDG_DATA_HOME", t.TempDir())
	integ := newIntegration(t, "realmA", nil, &schema.IntegrationVia{Provider: "atmos-pro"})
	original := &gitSTSState{Tokens: []stsToken{{Token: "synthetic-original"}}}
	require.NoError(t, integ.writeState(original))
	reader, err := os.Open(filepath.Join(integ.stateDir(), stateFileName))
	require.NoError(t, err)
	defer reader.Close()
	require.NoError(t, integ.writeState(&gitSTSState{Tokens: []stsToken{{Token: "synthetic-replacement"}}}))
	var previous gitSTSState
	require.NoError(t, json.NewDecoder(reader).Decode(&previous))
	assert.Equal(t, original, &previous, "replacement must not truncate an existing reader's state")
}

func TestGitHubSTSCleanupWriteFailureCannotReuseRevokedTokens(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires Unix directory permissions enforced for an unprivileged user")
	}
	for _, mode := range []string{GitConfigModeEnv, GitConfigModeFile} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("ATMOS_XDG_DATA_HOME", t.TempDir())
			integ := newIntegration(t, "realmA", &schema.IntegrationSpec{GitConfigMode: mode}, &schema.IntegrationVia{Provider: "atmos-pro"})
			tokens := []stsToken{
				{Host: "github.com", Owner: "first", Token: "synthetic-first", ExpiresAt: rfc3339(time.Now().Add(time.Hour))},
				{Host: "github.com", Owner: "second", Token: "synthetic-second", ExpiresAt: rfc3339(time.Now().Add(time.Hour))},
			}
			require.NoError(t, integ.writeState(&gitSTSState{Tokens: tokens}))
			if mode == GitConfigModeFile {
				require.NoError(t, integ.writeGitConfigFile(tokens))
			}
			directory := integ.stateDir()
			t.Cleanup(func() { require.NoError(t, os.Chmod(directory, dirPerms)) })
			var attempts atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if attempts.Add(1) == 1 {
					assert.NoError(t, os.Chmod(directory, 0o500)) // Fail the post-revocation state replacement.
					w.WriteHeader(http.StatusNoContent)
					return
				}
				w.WriteHeader(http.StatusInternalServerError)
			}))
			defer server.Close()
			oldBase := githubAPIBaseURL
			githubAPIBaseURL = server.URL
			defer func() { githubAPIBaseURL = oldBase }()

			require.ErrorIs(t, integ.Cleanup(t.Context()), errUtils.ErrGitSTSStateWrite)

			assert.False(t, integ.hasFreshState(), "revoked tokens must not remain reusable after a failed state replacement")
			state, err := integ.readState()
			require.NoError(t, err)
			assert.Empty(t, state.Tokens)
			assert.Equal(t, tokens, state.PendingRevocations, "the durable retry records must survive replacement failure")
			env, err := integ.Environment()
			require.NoError(t, err)
			assert.Empty(t, env)
		})
	}
}

func TestGitHubSTSWriteStateFailurePreservesRetryRecords(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires Unix directory permissions enforced for an unprivileged user")
	}
	t.Setenv("ATMOS_XDG_DATA_HOME", t.TempDir())
	integ := newIntegration(t, "realmA", nil, &schema.IntegrationVia{Provider: "atmos-pro"})
	original := &gitSTSState{Tokens: []stsToken{{Token: "synthetic-retry"}}}
	require.NoError(t, integ.writeState(original))
	directory := integ.stateDir()
	require.NoError(t, os.Chmod(directory, 0o500))
	t.Cleanup(func() { require.NoError(t, os.Chmod(directory, dirPerms)) })

	err := integ.writeState(&gitSTSState{Tokens: []stsToken{{Token: "synthetic-replacement"}}})

	require.ErrorIs(t, err, errUtils.ErrGitSTSStateWrite)
	current, err := integ.readState()
	require.NoError(t, err)
	assert.Equal(t, original, current, "failed replacement must preserve retry records")
	entries, err := os.ReadDir(directory)
	require.NoError(t, err)
	assert.Len(t, entries, 1, "failed writes must not leave temporary files")
}

func TestGitHubSTSCleanupRetriesOnlyFailedTokens(t *testing.T) {
	t.Setenv("ATMOS_XDG_DATA_HOME", t.TempDir())
	var mu sync.Mutex
	fail := true
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		token := r.Header.Get("Authorization")
		requests = append(requests, token)
		if fail && token == "Bearer synthetic-first" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	oldBase := githubAPIBaseURL
	githubAPIBaseURL = server.URL
	defer func() { githubAPIBaseURL = oldBase }()
	integ := newIntegration(t, "realmA", &schema.IntegrationSpec{GitConfigMode: GitConfigModeFile}, &schema.IntegrationVia{Provider: "atmos-pro"})
	tokens := []stsToken{
		{Host: "github.com", Owner: "first", Token: "synthetic-first"},
		{Host: "github.com", Owner: "second", Token: "synthetic-second"},
	}
	require.NoError(t, integ.writeState(&gitSTSState{Tokens: tokens}))
	require.NoError(t, integ.writeGitConfigFile(tokens))

	require.ErrorIs(t, integ.Cleanup(t.Context()), errUtils.ErrGitHubTokenRevokeFailed)

	state, err := integ.readState()
	require.NoError(t, err)
	assert.Empty(t, state.Tokens)
	assert.Equal(t, tokens[:1], state.PendingRevocations)
	assert.NoFileExists(t, stateFilePath(os.Getenv("ATMOS_XDG_DATA_HOME"), configFileName))
	env, err := integ.Environment()
	require.NoError(t, err)
	assert.Empty(t, env, "revocation retries must not be exported as active credentials")
	mu.Lock()
	fail = false
	mu.Unlock()

	require.NoError(t, integ.Cleanup(t.Context()))
	assert.NoFileExists(t, stateFilePath(os.Getenv("ATMOS_XDG_DATA_HOME"), stateFileName))
	assert.NoFileExists(t, stateFilePath(os.Getenv("ATMOS_XDG_DATA_HOME"), configFileName))
	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, []string{"Bearer synthetic-first", "Bearer synthetic-second", "Bearer synthetic-first"}, requests)
}

type revokeRoundTripper func(*http.Request) (*http.Response, error)

func (f revokeRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestGitHubSTSCleanupGivesEachRequestItsOwnTimeout(t *testing.T) {
	t.Setenv("ATMOS_XDG_DATA_HOME", t.TempDir())
	const timeout = 100 * time.Millisecond
	var firstDeadline time.Time
	oldClient := revokeHTTPClient
	revokeHTTPClient = &http.Client{Timeout: timeout, Transport: revokeRoundTripper(func(req *http.Request) (*http.Response, error) {
		deadline, ok := req.Context().Deadline()
		assert.True(t, ok, "each revocation must have a bounded HTTP timeout")
		if req.Header.Get("Authorization") == "Bearer synthetic-slow" {
			firstDeadline = deadline
			<-req.Context().Done()
			return nil, req.Context().Err()
		}
		assert.True(t, deadline.After(firstDeadline), "the later token must receive a fresh timeout")
		assert.NoError(t, req.Context().Err(), "the earlier timeout must not cancel the later request")
		return &http.Response{StatusCode: http.StatusNoContent, Body: io.NopCloser(strings.NewReader("")), Header: make(http.Header)}, nil
	})}
	defer func() { revokeHTTPClient = oldClient }()
	integ := newIntegration(t, "realmA", nil, &schema.IntegrationVia{Provider: "atmos-pro"})
	tokens := []stsToken{{Token: "synthetic-slow"}, {Token: "synthetic-fast"}}
	require.NoError(t, integ.writeState(&gitSTSState{Tokens: tokens}))

	require.ErrorIs(t, integ.Cleanup(context.Background()), errUtils.ErrGitHubTokenRevokeFailed)

	state, err := integ.readState()
	require.NoError(t, err)
	assert.Empty(t, state.Tokens)
	assert.Equal(t, tokens[:1], state.PendingRevocations, "only the timed-out token should need another cleanup")
}
