package exec

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth"
	"github.com/cloudposse/atmos/pkg/pro/dtos"
	"github.com/cloudposse/atmos/pkg/schema"
)

const (
	testHeadSHA     = "9fceb02aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	testBaseSHA     = "a1b2c3d4bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	testPRHeadSHA   = "0123456789abcdef0123456789abcdef01234567"
	testRefHeadName = "refs/heads/head"
	testRefBaseName = "refs/heads/base"
)

func TestAffectedCommitsFrom(t *testing.T) {
	head := plumbing.NewHashReference(testRefHeadName, plumbing.NewHash(testHeadSHA))
	base := plumbing.NewHashReference(testRefBaseName, plumbing.NewHash(testBaseSHA))

	tests := []struct {
		name         string
		headOverride string
		head         *plumbing.Reference
		base         *plumbing.Reference
		wantHead     string
		wantBase     string
	}{
		{name: "pull request head wins over the checked-out commit", headOverride: testPRHeadSHA, head: head, base: base, wantHead: testPRHeadSHA, wantBase: testBaseSHA},
		{name: "push uses the checked-out commit", head: head, base: base, wantHead: testHeadSHA, wantBase: testBaseSHA},
		{name: "forced push with no base sends an empty base", head: head, wantHead: testHeadSHA},
		{name: "merge queue override with no base", headOverride: testPRHeadSHA, head: head, wantHead: testPRHeadSHA},
		{name: "no refs at all sends empty values", wantHead: "", wantBase: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := affectedCommitsFrom(tt.headOverride, tt.head, tt.base)
			assert.Equal(t, tt.wantHead, got.HeadSHA)
			assert.Equal(t, tt.wantBase, got.BaseSHA)
		})
	}
}

// TestExecute_SendsCommitsInVersion2Extension proves the describe affected
// record carries head_sha and base_sha with extension version 2.
func TestExecute_SendsCommitsInVersion2Extension(t *testing.T) {
	tests := []struct {
		name         string
		headOverride string
		base         *plumbing.Reference
		wantHead     string
		wantBase     string
	}{
		{name: "pull request", headOverride: testPRHeadSHA, base: plumbing.NewHashReference(testRefBaseName, plumbing.NewHash(testBaseSHA)), wantHead: testPRHeadSHA, wantBase: testBaseSHA},
		{name: "push", base: plumbing.NewHashReference(testRefBaseName, plumbing.NewHash(testBaseSHA)), wantHead: testHeadSHA, wantBase: testBaseSHA},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("CI", "true")

			var mu sync.Mutex
			var received []dtos.ExecUploadRequest
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !strings.HasSuffix(r.URL.Path, "/atmos/exec") {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				var req dtos.ExecUploadRequest
				require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
				mu.Lock()
				received = append(received, req)
				mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"success":true}`))
			}))
			defer server.Close()

			atmosConfig := &schema.AtmosConfiguration{}
			atmosConfig.Settings.Pro.BaseURL = server.URL
			atmosConfig.Settings.Pro.Token = "test-token"

			d := stubDescribeAffectedExec(atmosConfig)
			head := plumbing.NewHashReference(testRefHeadName, plumbing.NewHash(testHeadSHA))
			base := tt.base
			d.executeDescribeAffectedWithTargetRefCheckout = func(
				_ *schema.AtmosConfiguration, _, _, _ string, _, _ bool, _ string, _, _ bool,
				_ []string, _ AffectedFilter, _ auth.AuthManager, _ bool, _ DescribeStacksErrorOptions,
			) ([]schema.Affected, *plumbing.Reference, *plumbing.Reference, string, error) {
				return []schema.Affected{{Stack: "ue1-dev", Component: "vpc", ComponentType: "terraform"}}, head, base, "", nil
			}

			err := d.Execute(&DescribeAffectedCmdArgs{
				Format:           "matrix",
				GithubOutputFile: filepath.Join(t.TempDir(), "github_output"),
				CLIConfig:        atmosConfig,
				HeadSHAOverride:  tt.headOverride,
			})
			require.NoError(t, err)

			mu.Lock()
			defer mu.Unlock()
			require.Len(t, received, 1)
			var decoded map[string]any
			require.NoError(t, json.Unmarshal(received[0].Data, &decoded))
			assert.Equal(t, float64(2), decoded["version"])
			assert.Equal(t, tt.wantHead, decoded["head_sha"])
			assert.Equal(t, tt.wantBase, decoded["base_sha"])
			stacks, ok := decoded["stacks"].([]any)
			require.True(t, ok)
			require.Len(t, stacks, 1)
		})
	}
}

// TestExecute_UnknownBaseFailsButRecordsKnownHead proves that when the strategy cannot find the base
// reference, Execute still returns the error while the record carries exit code 1, the known head and
// an empty base_sha.
func TestExecute_UnknownBaseFailsButRecordsKnownHead(t *testing.T) {
	t.Setenv("CI", "true")

	var mu sync.Mutex
	var received []dtos.ExecUploadRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/atmos/exec") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var req dtos.ExecUploadRequest
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		mu.Lock()
		received = append(received, req)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true}`))
	}))
	defer server.Close()

	atmosConfig := &schema.AtmosConfiguration{}
	atmosConfig.Settings.Pro.BaseURL = server.URL
	atmosConfig.Settings.Pro.Token = "test-token"

	d := stubDescribeAffectedExec(atmosConfig)
	d.executeDescribeAffectedWithTargetRefCheckout = func(
		_ *schema.AtmosConfiguration, _, _, _ string, _, _ bool, _ string, _, _ bool,
		_ []string, _ AffectedFilter, _ auth.AuthManager, _ bool, _ DescribeStacksErrorOptions,
	) ([]schema.Affected, *plumbing.Reference, *plumbing.Reference, string, error) {
		return nil, nil, nil, "", fmt.Errorf("resolving base: %w", errUtils.ErrGitRefNotFound)
	}

	err := d.Execute(&DescribeAffectedCmdArgs{
		Format:           "matrix",
		GithubOutputFile: filepath.Join(t.TempDir(), "github_output"),
		CLIConfig:        atmosConfig,
		HeadSHAOverride:  testPRHeadSHA,
	})
	require.ErrorIs(t, err, errUtils.ErrGitRefNotFound)

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, received, 1)
	assert.Equal(t, 1, received[0].ExitCode)
	var decoded map[string]any
	require.NoError(t, json.Unmarshal(received[0].Data, &decoded))
	assert.Equal(t, testPRHeadSHA, decoded["head_sha"])
	assert.Equal(t, "", decoded["base_sha"])
}

func TestAffectedCommitsOnResolveError(t *testing.T) {
	headRef := plumbing.NewHashReference("refs/heads/feature", plumbing.NewHash("1111111111111111111111111111111111111111"))
	localHead := func() (*plumbing.Reference, error) { return headRef, nil }
	failingHead := func() (*plumbing.Reference, error) { return nil, errors.New("no repo") }
	unreadable := func() (*plumbing.Reference, error) {
		t.Fatal("the local head must not be read when a PR head is known")
		return nil, nil
	}

	t.Run("no PR head reports the local head with an empty base", func(t *testing.T) {
		got := affectedCommitsOnResolveError("", localHead)
		assert.Equal(t, affectedCommits{HeadSHA: headRef.Hash().String()}, got)
	})

	t.Run("PR head override wins and the local head is not read", func(t *testing.T) {
		got := affectedCommitsOnResolveError("prhead", unreadable)
		assert.Equal(t, affectedCommits{HeadSHA: "prhead"}, got)
	})

	t.Run("unreadable local head leaves the head empty", func(t *testing.T) {
		got := affectedCommitsOnResolveError("", failingHead)
		assert.Equal(t, affectedCommits{}, got)
	})
}
