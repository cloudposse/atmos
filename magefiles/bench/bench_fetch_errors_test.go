//go:build mage

package bench

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/cloudposse/atmos/magefiles/internal/githubapi"
	"github.com/cloudposse/atmos/magefiles/internal/githubtest"
	"github.com/stretchr/testify/require"
)

func TestBenchDownloadBoundsAndReadErrors(t *testing.T) {
	for _, scenario := range []string{"request error", "body error", "oversized"} {
		t.Run(scenario, func(t *testing.T) {
			fake := &githubtest.FakeAPI{T: t, Download: func(_ string) (*http.Response, error) {
				if scenario == "request error" {
					return nil, errors.New("download failed")
				}
				var body io.ReadCloser
				if scenario == "body error" {
					reader, writer := io.Pipe()
					require.NoError(t, writer.CloseWithError(errors.New("body failed")))
					body = reader
				} else {
					body = io.NopCloser(bytes.NewReader(bytes.Repeat([]byte("x"), benchArchiveLimit+1)))
				}
				return &http.Response{Body: body}, nil
			}}
			dir := t.TempDir()
			require.Error(t, benchDownload(context.Background(), fake, githubtest.Repo, benchArtifact{ID: 1}, dir))
			entries, err := os.ReadDir(dir)
			require.NoError(t, err)
			require.Empty(t, entries)
		})
	}
}

func TestBenchFetchFailuresAndExpirationRace(t *testing.T) {
	for _, scenario := range []string{"runs", "ancestor", "artifacts", "download", "expired", "malformed", "provenance", "incompatible"} {
		t.Run(scenario, func(t *testing.T) {
			run := githubtest.Run()
			candidate := benchTestSnapshot(100)
			candidate.Manifest.Started = run.Updated
			if scenario == "incompatible" {
				candidate.Manifest.CPU = "another CPU"
			}
			archive := benchSnapshotArchive(t, run)
			if scenario == "malformed" {
				archive = benchZip(t, map[string][]byte{"manifest.json": []byte("{}"), "bench.txt": []byte("bad")})
			}
			if scenario == "provenance" {
				other := run
				other.Attempt++
				archive = benchSnapshotArchive(t, other)
			}
			fake := &githubtest.FakeAPI{T: t, Archive: archive}
			fake.Get = func(path string, response any) error {
				switch {
				case strings.Contains(path, "/workflows/"):
					if scenario == "runs" {
						return errors.New("runs failed")
					}
					return githubtest.Respond(map[string]any{"workflow_runs": []githubapi.Run{run}}, response)
				case strings.Contains(path, "/compare/"):
					if scenario == "ancestor" {
						return errors.New("ancestor failed")
					}
					return githubtest.Respond(map[string]string{"status": "identical"}, response)
				default:
					if scenario == "artifacts" {
						return errors.New("artifacts failed")
					}
					return githubtest.Respond(map[string]any{"artifacts": []benchArtifact{{ID: 1, Name: benchArtifactName(&run)}}}, response)
				}
			}
			if scenario == "download" || scenario == "expired" {
				fake.Download = func(_ string) (*http.Response, error) {
					if scenario == "expired" {
						return nil, &api.HTTPError{StatusCode: 410}
					}
					return nil, errors.New("download failed")
				}
			}
			dir := t.TempDir()
			err := benchFetch(context.Background(), fake, githubtest.Repo, githubtest.Base, dir, candidate)
			if scenario == "expired" || scenario == "incompatible" {
				require.NoError(t, err)
				data, err := os.ReadFile(filepath.Join(dir, "unavailable.json"))
				require.NoError(t, err)
				require.Contains(t, string(data), scenario)
				if scenario == "incompatible" {
					var reasons []string
					require.NoError(t, json.Unmarshal(data, &reasons))
					require.Contains(t, reasons[0], `incompatible CPU: baseline="test-cpu", candidate="another CPU"`)
				}
			} else {
				require.Error(t, err)
			}
			entries, err := os.ReadDir(dir)
			require.NoError(t, err)
			for _, entry := range entries {
				require.False(t, entry.IsDir(), "failed downloads must be cleaned up")
			}
		})
	}
}

// hangingAPI answers requests until hang returns true for one, which then blocks until its context ends.
type hangingAPI struct {
	*githubtest.FakeAPI
	hang func(path string) bool
}

func (h *hangingAPI) DoWithContext(ctx context.Context, method, path string, body io.Reader, response interface{}) error {
	if h.hang(path) {
		<-ctx.Done()
		return ctx.Err()
	}
	return h.FakeAPI.DoWithContext(ctx, method, path, body, response)
}

// TestBenchFetchStopsSearchBeforeDeadline verifies a history search that runs out of time keeps the snapshots it
// found and leaves time for the comparison, instead of spending the caller's whole deadline and failing the report.
func TestBenchFetchStopsSearchBeforeDeadline(t *testing.T) {
	newer, older := githubtest.Run(), githubtest.Run()
	older.ID, older.HeadSHA = 9, githubtest.Base
	newClient := func() *hangingAPI {
		fake := &githubtest.FakeAPI{T: t, Archive: benchSnapshotArchive(t, newer)}
		fake.Get = func(path string, response any) error {
			switch {
			case strings.Contains(path, "/workflows/"):
				return githubtest.Respond(map[string]any{"workflow_runs": []githubapi.Run{newer, older}}, response)
			case strings.Contains(path, "/compare/"):
				return githubtest.Respond(map[string]string{"status": "identical"}, response)
			default:
				return githubtest.Respond(map[string]any{"artifacts": []benchArtifact{{ID: 1, Name: benchArtifactName(&newer)}}}, response)
			}
		}
		// The first run answers, and the search runs out of time on the second one.
		return &hangingAPI{FakeAPI: fake, hang: func(path string) bool { return strings.HasSuffix(path, "..."+older.HeadSHA) }}
	}
	candidate := benchTestSnapshot(100)
	candidate.Manifest.Started = newer.Updated

	t.Run("search time limit keeps the found snapshots", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		dir := t.TempDir()
		require.NoError(t, benchFetch(ctx, newClient(), githubtest.Repo, githubtest.SHA, dir, candidate))
		require.NoError(t, ctx.Err(), "the caller must have time left to compare and publish")
		require.DirExists(t, filepath.Join(dir, "10"))
		data, err := os.ReadFile(filepath.Join(dir, "unavailable.json"))
		require.NoError(t, err)
		var reasons []string
		require.NoError(t, json.Unmarshal(data, &reasons))
		require.Equal(t, []string{"History search stopped at its time limit with 1 of 10 compatible snapshots"}, reasons)
	})
	t.Run("canceled caller is still an error", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		client := newClient()
		hang := client.hang
		client.hang = func(path string) bool {
			if hang(path) {
				cancel()
				return true
			}
			return false
		}
		require.ErrorIs(t, benchFetch(ctx, client, githubtest.Repo, githubtest.SHA, t.TempDir(), candidate), context.Canceled)
	})
}
