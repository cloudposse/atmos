//go:build mage

package qualitygate

import (
	"fmt"
	"maps"
	"strings"
	"testing"

	"github.com/cloudposse/atmos/magefiles/internal/githubapi"
	"github.com/cloudposse/atmos/magefiles/internal/githubtest"
	"github.com/stretchr/testify/require"
)

// The close run on #3854 was created one second after GitHub recorded its reopen.
const (
	previewHead = "30870971f7c503c483fc5e5e561df7455c2e2484"
	previewBase = "9545c05f9c5cc06cb60236dd68b3c40d9a32dc4b"
)

type previewReceipt struct {
	run, suite    map[string]any
	secondRun     map[string]any
	timeline      []map[string]string
	blob, prState string
}

func recordedPreview() previewReceipt {
	return previewReceipt{
		run: map[string]any{
			"id": 48638035901, "check_suite_id": 131487457369, "run_attempt": 1,
			"head_repository": map[string]string{"full_name": githubtest.Repo},
			"head_sha":        previewHead, "path": previewCleanupPath, "event": "pull_request_target",
			"status": "completed", "conclusion": "startup_failure", "created_at": "2026-12-10T20:16:39Z",
			"pull_requests": []any{map[string]any{
				"number": 3854, "head": map[string]string{"sha": previewHead},
				"base": map[string]string{"sha": previewBase},
			}},
		},
		suite: map[string]any{"conclusion": "startup_failure", "latest_check_runs_count": 0, "app": map[string]string{"slug": "github-actions"}, "head_sha": previewHead},
		timeline: []map[string]string{
			{"event": "closed", "created_at": "2026-12-10T20:16:36Z"},
			{"event": "reopened", "created_at": "2026-12-10T20:16:38Z"},
		},
		blob: legacyCloseOnlyBlob, prState: "open",
	}
}

func TestHistoricalPreviewCleanup(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*previewReceipt)
		omit   bool
	}{
		{"recorded reopen", func(*previewReceipt) {}, true},
		{"two runs across two complete cycles", func(f *previewReceipt) {
			f.timeline = append(f.timeline,
				map[string]string{"event": "closed", "created_at": "2026-12-10T21:00:00Z"},
				map[string]string{"event": "reopened", "created_at": "2026-12-10T21:30:00Z"})
			f.secondRun = maps.Clone(f.run)
			f.secondRun["id"], f.secondRun["check_suite_id"] = 48639999999, 131488888888
			f.secondRun["created_at"] = "2026-12-10T21:00:01Z"
		}, true},
		{"same path has a real failure", func(*previewReceipt) {}, true},
		{"real cleanup failure", func(f *previewReceipt) { f.run["conclusion"] = "failure" }, false},
		{"manual event", func(f *previewReceipt) { f.run["event"] = "workflow_dispatch" }, false},
		{"different workflow", func(f *previewReceipt) { f.run["path"] = ".github/workflows/another.yml" }, false},
		{"retry", func(f *previewReceipt) { f.run["run_attempt"] = 2 }, false},
		{"closed PR", func(f *previewReceipt) { f.prState = "closed" }, false},
		{"no association", func(f *previewReceipt) { delete(f.run, "pull_requests") }, false},
		{"ambiguous association", func(f *previewReceipt) {
			f.run["pull_requests"] = append(f.run["pull_requests"].([]any), map[string]any{"number": 3855})
		}, false},
		{"wrong PR", func(f *previewReceipt) { f.run["pull_requests"].([]any)[0].(map[string]any)["number"] = 3855 }, false},
		{"different associated head", func(f *previewReceipt) {
			f.run["pull_requests"].([]any)[0].(map[string]any)["head"] = map[string]string{"sha": previewBase}
		}, false},
		{"unknown workflow revision", func(f *previewReceipt) { f.blob = "other" }, false},
		{"incomplete suite", func(f *previewReceipt) { delete(f.suite, "latest_check_runs_count") }, false},
		{"job actually ran", func(f *previewReceipt) { f.suite["latest_check_runs_count"] = 1 }, false},
		{"wrong suite head", func(f *previewReceipt) { f.suite["head_sha"] = previewBase }, false},
		{"missing timeline", func(f *previewReceipt) { f.timeline = nil }, false},
		{"no reopen", func(f *previewReceipt) { f.timeline = f.timeline[:1] }, false},
		{"another closure", func(f *previewReceipt) {
			f.timeline = append(f.timeline, map[string]string{"event": "closed", "created_at": "2026-12-10T20:20:00Z"})
		}, false},
		{"run predates closure", func(f *previewReceipt) { f.run["created_at"] = "2026-12-09T00:00:00Z" }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := recordedPreview()
			tc.change(&f)
			other := map[string]any{"id": 123, "head_sha": previewHead, "path": ".github/workflows/test.yml", "event": "pull_request", "status": "completed", "conclusion": "failure"}
			q := qualityTestClient(t, func(path string, response any) error {
				switch {
				case strings.Contains(path, "actions/runs?"):
					runs := []any{other, f.run}
					if f.secondRun != nil {
						runs = append(runs, f.secondRun)
					}
					if tc.name == "same path has a real failure" {
						runs = append(runs, map[string]any{
							"id": 124, "head_sha": previewHead, "path": previewCleanupPath, "event": "workflow_dispatch",
							"status": "completed", "conclusion": "failure", "created_at": "2026-12-08T10:00:00Z",
						})
					}
					return githubtest.Respond(map[string]any{"workflow_runs": runs}, response)
				case strings.HasSuffix(path, "contents/"+previewCleanupPath+"?ref="+previewBase):
					return githubtest.Respond(map[string]string{"sha": f.blob}, response)
				case strings.HasSuffix(path, "check-suites/131487457369"), strings.HasSuffix(path, "check-suites/131488888888"):
					return githubtest.Respond(f.suite, response)
				case strings.HasSuffix(path, "issues/3854/timeline?per_page=100&page=1"):
					if f.timeline == nil {
						return fmt.Errorf("timeline unavailable")
					}
					return githubtest.Respond(f.timeline, response)
				default:
					t.Fatalf("unexpected request: %s", path)
					return nil
				}
			})
			pr := githubapi.PR{Number: 3854, State: f.prState}
			pr.Head.SHA, pr.Base.Repo.FullName, pr.Head.Repo.FullName = previewHead, githubtest.Repo, githubtest.Repo
			states := map[string]string{}
			require.NoError(t, q.readinessWorkflowStates(&pr, states, map[int64]bool{}))
			require.Equal(t, "failure", states["workflow: .github/workflows/test.yml"])
			key := "workflow: " + f.run["path"].(string)
			switch {
			case tc.name == "same path has a real failure":
				require.Equal(t, "failure", states[key], "the historical exception must preserve a real failure at the same path")
			case tc.omit:
				require.NotContains(t, states, key)
			default:
				require.Equal(t, f.run["conclusion"], states[key])
			}
		})
	}
}
