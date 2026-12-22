package qualitygate

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/cloudposse/atmos/magefiles/internal/githubapi"
	"github.com/cloudposse/atmos/magefiles/release/milestone"
)

// Repository evidence is shared by evaluator copies for one reporter run.
// Errors are cached too: unavailable evidence must never imply eligibility.
type releaseEvidenceCache struct {
	ctx         context.Context
	stateLoad   releaseLoad
	historyLoad releaseLoad
	milestones  []milestone.Milestone
	baseline    string
	err         error
	historyErr  error
}

// releaseLoad runs one shared load at most once.
type releaseLoad struct {
	once sync.Once
	done chan struct{}
}

// wait starts the load if needed and waits for it until shortly before ctx ends, so the caller can still publish
// its other gates. The load itself uses the run context, so it goes on for the PRs behind one that stopped waiting.
func (l *releaseLoad) wait(ctx, run context.Context, load func()) error {
	ctx, cancel := githubapi.ReserveContext(ctx, qualityPublishReserve)
	defer cancel()
	l.once.Do(func() {
		l.done = make(chan struct{})
		go func() {
			defer close(l.done)
			load()
		}()
	})
	select {
	case <-l.done:
		return nil
	case <-ctx.Done():
	}
	select {
	case <-run.Done():
		// The run ended too, which ends the load. Its result is the cached failure.
		<-l.done
		return nil
	default:
		return ctx.Err()
	}
}

func (q *qualityClient) initReleaseEvidence() {
	if q.releaseEvidence == nil {
		q.releaseEvidence = &releaseEvidenceCache{ctx: q.ctx}
	}
}

func (q *qualityClient) releaseState() (*releaseEvidenceCache, error) {
	q.initReleaseEvidence()
	state := q.releaseEvidence
	err := state.stateLoad.wait(q.ctx, state.ctx, func() {
		c := milestone.Client{Context: state.ctx, API: q.api, Repo: q.repo}
		state.milestones, state.err = c.ListMilestones()
		if state.err != nil {
			return
		}
		state.baseline, state.err = c.LatestStable()
	})
	if err != nil {
		return nil, err
	}
	return state, state.err
}

func (q *qualityClient) releaseHistory(state *releaseEvidenceCache) error {
	err := state.historyLoad.wait(q.ctx, state.ctx, func() {
		c := milestone.Client{Context: state.ctx, API: q.api, Repo: q.repo}
		state.historyErr = c.CheckReleaseHistory(state.milestones, state.baseline)
	})
	if err != nil {
		return err
	}
	return state.historyErr
}

// releasePolicy uses the merge guard's policy and live repository state. A past
// successful commit status cannot establish eligibility after metadata changes.
func (q *qualityClient) releasePolicy(pr *githubapi.PR) (qualityGate, error) {
	releasePR := milestone.ReleasePR{Number: pr.Number, Labels: pr.Labels}
	if pr.Milestone != nil {
		releasePR.Milestone = &milestone.Milestone{
			Number: pr.Milestone.Number, Title: pr.Milestone.Title, State: pr.Milestone.State,
		}
	}
	label, err := milestone.ReleaseLabel(&releasePR)
	if err != nil {
		return releasePolicyFailure(err), nil
	}
	if label == "no-release" {
		return qualityGate{Passed: true, Detail: "no-release: no release milestone required"}, nil
	}
	state, err := q.releaseState()
	if err != nil {
		return qualityGate{}, err
	}
	if err = milestone.CheckMilestonePR(&releasePR, state.milestones, state.baseline); err != nil {
		return releasePolicyFailure(err), nil
	}
	if err = q.releaseHistory(state); err != nil {
		if errors.Is(err, milestone.ErrMilestonePolicy) {
			return releasePolicyFailure(err), nil
		}
		return qualityGate{}, err
	}
	return qualityGate{Passed: true, Detail: fmt.Sprintf("%s fits next release %s (published baseline %s)", label, pr.Milestone.Title, state.baseline)}, nil
}

func releasePolicyFailure(err error) qualityGate {
	return qualityGate{Detail: err.Error(), Problem: "The PR's release label or milestone does not satisfy the release policy."}
}

// Compare only policy labels; readiness and other automation labels do not
// invalidate a report. Sorting also ignores GitHub's label response order.
func releaseLabels(pr *githubapi.PR) []string {
	var labels []string
	for _, label := range pr.Labels {
		switch label.Name {
		case "major", "minor", "patch", "no-release":
			labels = append(labels, label.Name)
		}
	}
	slices.Sort(labels)
	return labels
}

func sameReleaseAssignment(pr, current *githubapi.PR) bool {
	if !slices.Equal(releaseLabels(pr), releaseLabels(current)) {
		return false
	}
	if pr.Milestone == nil || current.Milestone == nil {
		return pr.Milestone == current.Milestone
	}
	return *pr.Milestone == *current.Milestone
}
