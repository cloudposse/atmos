package github

import (
	"context"
	"fmt"
	"time"

	"github.com/google/go-github/v59/github"

	errUtils "github.com/cloudposse/atmos/errors"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
)

// ReleasesOptions contains options for fetching GitHub releases.
type ReleasesOptions struct {
	Owner              string
	Repo               string
	Limit              int
	Offset             int
	IncludePrereleases bool
	Since              *time.Time
}

// GetLatestRelease returns the latest release tag for a GitHub repository.
func GetLatestRelease(owner string, repo string) (string, error) {
	defer perf.Track(nil, "github.GetLatestRelease")()

	log.Debug("Fetching latest release from GitHub API", logFieldOwner, owner, logFieldRepo, repo)

	// Create a new GitHub client with authentication if available.
	ctx := context.Background()
	client, _ := newGitHubClient(ctx)

	return getLatestReleaseWithClient(ctx, client, owner, repo)
}

func getLatestReleaseWithClient(ctx context.Context, client *github.Client, owner, repo string) (string, error) {
	release, resp, err := client.Repositories.GetLatestRelease(ctx, owner, repo)
	if err != nil {
		return "", handleGitHubAPIError(err, resp)
	}

	if release == nil || release.TagName == nil {
		return "", nil
	}

	return *release.TagName, nil
}

// GetReleases fetches GitHub releases with pagination, prerelease filtering, and date
// filtering, scoped to RepoEndpoints (the user's own repositories).
func GetReleases(opts ReleasesOptions) ([]*github.RepositoryRelease, error) {
	defer perf.Track(nil, "github.GetReleases")()

	client, authenticated := newGitHubClient(context.Background())
	return getReleasesWithClient(client, authenticated, opts)
}

// getReleasesWithClient is the client-injectable core of GetReleases, so callers needing a
// different Endpoints scope (e.g. GetReleaseVersions) can reuse the same pagination/filtering
// logic against a differently-scoped client. Authenticated reflects client's actual effective
// auth state (see newGitHubClientForEndpoints) and drives which hints
// checkRateLimitBeforeFetch selects.
func getReleasesWithClient(client *github.Client, authenticated bool, opts ReleasesOptions) ([]*github.RepositoryRelease, error) {
	defer perf.Track(nil, "github.getReleasesWithClient")()

	log.Debug(
		"Fetching releases from GitHub API",
		logFieldOwner, opts.Owner,
		logFieldRepo, opts.Repo,
		"limit", opts.Limit,
		"offset", opts.Offset,
		"includePrereleases", opts.IncludePrereleases,
	)

	ctx := context.Background()

	if err := checkRateLimitBeforeFetch(ctx, client, authenticated); err != nil {
		return nil, err
	}

	// Fetch releases from GitHub API with pagination.
	allReleases, err := fetchAllReleases(ctx, client, opts)
	if err != nil {
		return nil, err
	}

	// Apply filters.
	allReleases = filterPrereleases(allReleases, opts.IncludePrereleases)
	allReleases = filterDrafts(allReleases)
	allReleases = filterByDate(allReleases, opts.Since)

	// Apply offset and limit.
	return applyPagination(allReleases, opts.Offset, opts.Limit), nil
}

// checkRateLimitBeforeFetch queries the current rate limit and returns a user-friendly error
// when remaining requests are below githubAPIMinRateLimitThreshold. A rate-limit lookup
// failure is not itself an error here: the caller's actual fetch will surface any real API
// problem, so this check is best-effort and silently skipped on error. Authenticated reflects
// the client's actual effective auth state (see newGitHubClientForEndpoints), not merely
// whether some token happens to be present in the environment: a token can be resolved by
// GetGitHubTokenFromEnv/GetGitHubToken yet still be withheld from this client, e.g. by the `gh
// auth token` fallback being unavailable, or a repo-scoped token being withheld from a
// cross-host toolchain client (see tokenForToolchainHost).
func checkRateLimitBeforeFetch(ctx context.Context, client *github.Client, authenticated bool) error {
	return checkRateLimitWithPolicy(ctx, client, authenticated, rateLimitPolicy{minimumRemaining: githubAPIMinRateLimitThreshold})
}

const percentScale = 100

type rateLimitPolicy struct {
	minimumRemaining int
	minimumPercent   int
	strict           bool
}

func (p rateLimitPolicy) validBudget(limit, remaining int) bool {
	return !p.strict || (limit > 0 && remaining >= 0 && remaining <= limit)
}

func checkRateLimitWithPolicy(ctx context.Context, client *github.Client, authenticated bool, policy rateLimitPolicy) error {
	rateLimits, _, err := client.RateLimit.Get(ctx)
	if err != nil || rateLimits == nil || rateLimits.Core == nil {
		if policy.strict {
			if err != nil {
				return fmt.Errorf("%w: %w", errUtils.ErrGitHubRateLimitLookup, err)
			}
			return errUtils.ErrGitHubRateLimitExceeded
		}
		return nil //nolint:nilerr // Best-effort rate-limit check: a lookup failure isn't fatal, the actual fetch call surfaces any real API problem.
	}

	remaining := rateLimits.Core.Remaining
	limit := rateLimits.Core.Limit

	log.Debug(
		"GitHub API rate limits",
		"remaining", remaining,
		"limit", limit,
		"resetAt", rateLimits.Core.Reset.Time,
	)

	if !policy.validBudget(limit, remaining) {
		return errUtils.ErrGitHubRateLimitExceeded
	}
	if remaining >= policy.minimumRemaining && float64(remaining) >= float64(limit)*float64(policy.minimumPercent)/percentScale {
		return nil
	}

	resetTime := rateLimits.Core.Reset.Time
	waitDuration := time.Until(resetTime)

	builder := errUtils.Build(errUtils.ErrGitHubRateLimitExceeded).
		WithExplanation(fmt.Sprintf("Only %d requests remaining, resets at %s (in %s)",
			remaining,
			resetTime.Format(time.RFC3339),
			waitDuration.Round(time.Second)))

	if authenticated {
		builder.
			WithHint("Your GitHub token may be invalid or expired").
			WithHint("Verify your token: `gh auth status`").
			WithHint("Try re-authenticating: `gh auth login`")
	} else {
		builder.
			WithHint("Authenticate with GitHub CLI: `gh auth login`").
			WithHint("Or set `ATMOS_GITHUB_TOKEN` or `GITHUB_TOKEN` environment variable")
	}

	return builder.Err()
}

// fetchAllReleases fetches releases from GitHub API with pagination.
func fetchAllReleases(ctx context.Context, client *github.Client, opts ReleasesOptions) ([]*github.RepositoryRelease, error) {
	defer perf.Track(nil, "github.fetchAllReleases")()

	startPage := (opts.Offset / githubAPIMaxPerPage) + 1
	allReleases := make([]*github.RepositoryRelease, 0)

	page := startPage
	for {
		listOpts := &github.ListOptions{Page: page, PerPage: githubAPIMaxPerPage}
		releases, resp, err := client.Repositories.ListReleases(ctx, opts.Owner, opts.Repo, listOpts)
		if err != nil {
			// GitHub caps to 1000 results; treat 422 as end-of-results.
			if resp != nil && resp.StatusCode == githubAPIStatus422 {
				break
			}
			return nil, handleGitHubAPIError(err, resp)
		}

		allReleases = append(allReleases, releases...)

		// Stop early only when a positive limit is satisfied.
		if opts.Limit > 0 && len(allReleases) >= opts.Offset+opts.Limit {
			break
		}
		if resp.NextPage == 0 {
			break
		}
		page = resp.NextPage
	}

	return allReleases, nil
}

// filterPrereleases removes prerelease versions if requested.
func filterPrereleases(releases []*github.RepositoryRelease, includePrereleases bool) []*github.RepositoryRelease {
	defer perf.Track(nil, "github.filterPrereleases")()

	if includePrereleases {
		return releases
	}

	filtered := make([]*github.RepositoryRelease, 0, len(releases))
	for _, release := range releases {
		if !release.GetPrerelease() {
			filtered = append(filtered, release)
		}
	}

	return filtered
}

// filterDrafts removes draft releases; drafts are never eligible for resolution or listing.
func filterDrafts(releases []*github.RepositoryRelease) []*github.RepositoryRelease {
	defer perf.Track(nil, "github.filterDrafts")()

	filtered := make([]*github.RepositoryRelease, 0, len(releases))
	for _, release := range releases {
		if !release.GetDraft() {
			filtered = append(filtered, release)
		}
	}

	return filtered
}

// filterByDate filters releases by published date.
func filterByDate(releases []*github.RepositoryRelease, since *time.Time) []*github.RepositoryRelease {
	defer perf.Track(nil, "github.filterByDate")()

	if since == nil {
		return releases
	}

	filtered := make([]*github.RepositoryRelease, 0, len(releases))
	for _, release := range releases {
		publishedAt := release.GetPublishedAt().Time
		if publishedAt.After(*since) || publishedAt.Equal(*since) {
			filtered = append(filtered, release)
		}
	}

	return filtered
}

// applyPagination applies offset and limit to the releases slice.
func applyPagination(releases []*github.RepositoryRelease, offset, limit int) []*github.RepositoryRelease {
	defer perf.Track(nil, "github.applyPagination")()

	n := len(releases)
	if offset < 0 {
		offset = 0
	}
	if offset >= n {
		return []*github.RepositoryRelease{}
	}
	// Treat limit<=0 as "no upper bound".
	if limit <= 0 || offset+limit > n {
		return releases[offset:]
	}
	return releases[offset : offset+limit]
}

// GetReleaseByTag fetches a specific GitHub release by tag name.
func GetReleaseByTag(owner, repo, tag string) (*github.RepositoryRelease, error) {
	defer perf.Track(nil, "github.GetReleaseByTag")()

	log.Debug("Fetching release by tag from GitHub API", logFieldOwner, owner, logFieldRepo, repo, "tag", tag)

	ctx := context.Background()
	client, _ := newGitHubClient(ctx)

	release, resp, err := client.Repositories.GetReleaseByTag(ctx, owner, repo, tag)
	if err != nil {
		return nil, handleGitHubAPIError(err, resp)
	}

	return release, nil
}

// GetLatestReleaseInfo fetches the latest stable release from GitHub.
func GetLatestReleaseInfo(owner, repo string) (*github.RepositoryRelease, error) {
	defer perf.Track(nil, "github.GetLatestReleaseInfo")()

	log.Debug("Fetching latest release from GitHub API", logFieldOwner, owner, logFieldRepo, repo)

	ctx := context.Background()
	client, _ := newGitHubClient(ctx)

	release, resp, err := client.Repositories.GetLatestRelease(ctx, owner, repo)
	if err != nil {
		return nil, handleGitHubAPIError(err, resp)
	}

	return release, nil
}

// GetReleaseVersions fetches release versions as strings (tag names without 'v' prefix).
// Returns only non-prerelease versions, for toolchain version management: it is scoped to
// ToolchainEndpoints, not RepoEndpoints, since toolchain-managed tool releases live on public
// github.com by default even for GHES users.
func GetReleaseVersions(owner, repo string, limit int) ([]string, error) {
	defer perf.Track(nil, "github.GetReleaseVersions")()

	log.Debug("Fetching release versions from GitHub API", logFieldOwner, owner, logFieldRepo, repo, "limit", limit)

	client, authenticated := newToolchainGitHubClient(context.Background())
	releases, err := getReleasesWithClient(client, authenticated, ReleasesOptions{
		Owner:              owner,
		Repo:               repo,
		Limit:              limit,
		IncludePrereleases: false,
	})
	if err != nil {
		return nil, err
	}

	versions := make([]string, 0, len(releases))
	for _, release := range releases {
		if release.TagName != nil {
			// Remove 'v' prefix if present
			version := *release.TagName
			if len(version) > 0 && version[0] == 'v' {
				version = version[1:]
			}
			versions = append(versions, version)
		}
	}

	if len(versions) == 0 {
		return nil, fmt.Errorf("%w: no non-prerelease versions for %s/%s", ErrNoVersionsFound, owner, repo)
	}

	return versions, nil
}
