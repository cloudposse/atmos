package qualitygate

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cloudposse/atmos/magefiles/bench"
)

const (
	// Run budget for one reporter run; the workflow job allows 25 minutes.
	qualityRunBudget = 20 * time.Minute
	// Per-PR timeout so a slow or hung PR cannot spend the shared budget and
	// turn every later PR into a deadline error.
	qualityPRTimeout = 3 * time.Minute
	// Time kept back from a PR's benchmark report, and from its wait for shared
	// release data, to publish the other gates when either runs out of time.
	qualityPublishReserve = 45 * time.Second
)

// reconcileAll reconciles each PR under its own deadline and keeps going after
// a failure. Every failure is printed as a workflow warning annotation, but the
// run fails only when every attempted PR failed: that points at something
// systemic (credentials, an outage), while isolated failures are retried by the
// next scheduled run and stay visible in the annotations. PRs left unvisited
// when the run budget ends are not failures; the next run selects them again.
func (q *qualityClient) reconcileAll(numbers []int) error {
	// Every reporter run gets fresh repository evidence, shared by scoped copies.
	// Shared loads use the run budget, not the first PR's shorter deadline.
	q.releaseEvidence = &releaseEvidenceCache{ctx: q.ctx}
	timeout := q.prTimeout
	if timeout <= 0 {
		timeout = qualityPRTimeout
	}
	var failures []error
	attempted := 0
	for i, number := range numbers {
		if q.ctx.Err() != nil {
			fmt.Printf("Quality report: run budget exhausted; %d of %d PRs not visited\n", len(numbers)-i, len(numbers))
			break
		}
		attempted++
		prCtx, cancel := q.prContext(timeout)
		scoped := *q
		scoped.ctx = prCtx
		err := scoped.reconcile(number)
		cancel()
		if err != nil {
			err = fmt.Errorf("PR #%d: %w", number, err)
			failures = append(failures, err)
			fmt.Printf("::warning title=Quality gate reconcile failed::%s\n", qualityAnnotation(err.Error()))
			fmt.Printf("Quality report: %v\n", err)
		}
	}
	switch {
	case len(numbers) > 0 && attempted == 0:
		return bench.Error("run budget exhausted before any PR was reconciled")
	case attempted > 0 && len(failures) == attempted:
		return errors.Join(failures...)
	}
	if len(failures) > 0 {
		fmt.Printf("Quality report: %d of %d PRs failed; the next run retries them\n", len(failures), attempted)
	}
	return nil
}

// prContext bounds one PR's reconcile. A run that explicitly names one PR
// (quality:reportPR) has no queue behind it to protect, so that PR gets the
// whole run budget: recovering its benchmark report can walk a long baseline
// history, for example after a runner CPU change makes recent baselines
// incompatible. Event-selected and scheduled runs keep the per-PR deadline even
// when they select a single PR, so a slow PR still cannot starve a true-up.
func (q *qualityClient) prContext(timeout time.Duration) (context.Context, context.CancelFunc) {
	if q.explicitPR {
		return context.WithCancel(q.ctx)
	}
	return context.WithTimeout(q.ctx, timeout)
}

// qualityAnnotation escapes a workflow command message.
func qualityAnnotation(message string) string {
	return strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A").Replace(message)
}
