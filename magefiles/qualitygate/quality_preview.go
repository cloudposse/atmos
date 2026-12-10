package qualitygate

import (
	"fmt"
	"slices"
	"time"

	"github.com/cloudposse/atmos/magefiles/internal/githubapi"
)

const previewCleanupPath = ".github/workflows/website-preview-destroy.yml"

// This reviewed blob only subscribes to "closed" on pull_request_target.
// GitHub's run record does not expose the original webhook activity type.
const legacyCloseOnlyBlob = "38d93b199d8c967c83d0df3f0ac688f76cbe681e"

// Scheduling and completion only inspect whether a run is pending. Fetch the
// additional lifecycle receipts only when evaluating the open PR's readiness.
func (q *qualityClient) readinessWorkflowStates(pr *githubapi.PR, states map[string]string, superseded map[int64]bool) error {
	runs, err := q.workflowRuns(pr.Head.SHA)
	if err != nil {
		return err
	}
	runs = slices.DeleteFunc(runs, func(r qualityWorkflowRun) bool { return q.obsoletePreviewClose(pr, &r) })
	selectWorkflowStates(runs, states, superseded)
	return nil
}

// An unreadable or ambiguous receipt leaves the failure in the report. The
// original run remains visible to cleanup operators even when no longer
// applicable to an open PR's readiness.
func (q *qualityClient) obsoletePreviewClose(pr *githubapi.PR, r *qualityWorkflowRun) bool {
	if !r.legacyPreviewStartupFailure() || !r.associatedWithOpenPR(pr, q.repo) {
		return false
	}
	var file struct{ SHA string }
	ref := r.PullRequests[0].Base.SHA
	if err := q.get("contents/"+previewCleanupPath+"?ref="+ref, &file); err != nil || file.SHA != legacyCloseOnlyBlob {
		return false
	}
	return q.emptyPreviewSuite(r) && q.reopenedAfterClose(pr.Number, r.Created)
}

func (r *qualityWorkflowRun) legacyPreviewStartupFailure() bool {
	return r.Path == previewCleanupPath && r.Event == "pull_request_target" &&
		r.Status == "completed" && r.Conclusion == "startup_failure" && r.Attempt == 1 &&
		r.ID > 0 && r.CheckSuiteID > 0 && !r.Created.IsZero()
}

func (r *qualityWorkflowRun) associatedWithOpenPR(pr *githubapi.PR, repo string) bool {
	if pr.State != "open" || pr.Number <= 0 || pr.Base.Repo.FullName != repo || len(r.PullRequests) != 1 {
		return false
	}
	link := r.PullRequests[0]
	return link.Number == pr.Number && link.Head.SHA == pr.Head.SHA &&
		githubapi.SHAPattern.MatchString(link.Base.SHA) && r.matchesPreviewHead(pr)
}

func (r *qualityWorkflowRun) matchesPreviewHead(pr *githubapi.PR) bool {
	return githubapi.SHAPattern.MatchString(r.HeadSHA) && r.HeadSHA == pr.Head.SHA &&
		pr.Head.Repo.FullName != "" && r.HeadRepository.FullName == pr.Head.Repo.FullName
}

func (q *qualityClient) emptyPreviewSuite(r *qualityWorkflowRun) bool {
	var suite struct {
		HeadSHA    string                `json:"head_sha"`
		Conclusion string                `json:"conclusion"`
		Count      *int                  `json:"latest_check_runs_count"`
		App        struct{ Slug string } `json:"app"`
	}
	err := q.get(fmt.Sprintf("check-suites/%d", r.CheckSuiteID), &suite)
	return err == nil && suite.App.Slug == "github-actions" && suite.Count != nil &&
		*suite.Count == 0 && suite.HeadSHA == r.HeadSHA && suite.Conclusion == "startup_failure"
}

func (q *qualityClient) reopenedAfterClose(number int, created time.Time) bool {
	var closed, reopened time.Time
	for page := 1; page <= githubapi.PageLimit; page++ {
		var events []struct {
			Event string
			At    time.Time `json:"created_at"`
		}
		if err := q.get(fmt.Sprintf("issues/%d/timeline?per_page=%d&page=%d", number, githubapi.PageSize, page), &events); err != nil {
			return false
		}
		for _, event := range events {
			switch event.Event {
			case "closed":
				closed, reopened = event.At, time.Time{}
			case "reopened":
				reopened = event.At
			}
		}
		if len(events) < githubapi.PageSize {
			// Actions can create the close run after the reopen is already recorded.
			return !closed.IsZero() && !reopened.Before(closed) && !created.Before(closed)
		}
	}
	return false
}
