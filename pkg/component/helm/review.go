package helm

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"helm.sh/helm/v4/pkg/action"
	helmchart "helm.sh/helm/v4/pkg/chart"
	chartv2 "helm.sh/helm/v4/pkg/chart/v2"
	helmrelease "helm.sh/helm/v4/pkg/release"
	rcommon "helm.sh/helm/v4/pkg/release/common"
	release "helm.sh/helm/v4/pkg/release/v1"
	"helm.sh/helm/v4/pkg/storage"
	"helm.sh/helm/v4/pkg/storage/driver"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/component/helm/operation"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

const (
	// ReviewDigestFileFlag selects a server-side Helm preview and exports its digest.
	ReviewDigestFileFlag = operation.ReviewDigestFileFlag
	// RequireReviewDigestFlag binds the Helm action to the reviewed render.
	RequireReviewDigestFlag = operation.RequireReviewDigestFlag
	reviewFileMode          = 0o600
)

func validReviewDigest(value string) bool {
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == sha256.Size
}

// Helm v4's combined post-renderer receives regular resources and hooks before
// it creates a namespace, writes release history, or executes a hook.
type releaseReview struct {
	releases                   *storage.Storage
	installChart               *chartv2.Chart
	spec                       *chartSpec
	expected, digest, baseline string
	previousVersion            int
	accepted                   bool
}

func newReleaseReview(spec *chartSpec, expected string) *releaseReview {
	return &releaseReview{spec: spec, expected: expected}
}

// Confirm Helm's stored release still matches the baseline used to select the
// action. A concurrent upgrade might otherwise change the deletion set while
// leaving every newly rendered resource byte-for-byte identical.
func (r *releaseReview) confirmBaseline() error {
	current, err := r.releases.Last(r.spec.ReleaseName)
	if errors.Is(err, driver.ErrReleaseNotFound) && r.previousVersion == 0 {
		return nil
	}
	if err != nil {
		return err
	}
	latest, ok := current.(*release.Release)
	if !ok || latest.Info == nil || latest.Info.Status != rcommon.StatusDeployed || latest.Version != r.previousVersion || renderReleaseManifest(latest) != r.baseline {
		return fmt.Errorf("%w: release baseline changed during Helm render", errUtils.ErrHelmDiffFailed)
	}
	return nil
}

// Only a deployed revision is an unambiguous upgrade baseline; failed or
// pending releases may make Helm select a different revision for recovery.
func (r *releaseReview) setBaseline(history []helmrelease.Releaser) error {
	var latest *release.Release
	for _, entry := range history {
		rel, ok := entry.(*release.Release)
		if !ok {
			return fmt.Errorf("%w: unsupported Helm release type %T", errUtils.ErrHelmDiffFailed, entry)
		}
		if latest == nil || rel.Version > latest.Version {
			latest = rel
		}
	}
	if latest == nil || latest.Info == nil || latest.Info.Status != rcommon.StatusDeployed {
		return fmt.Errorf("%w: reviewed upgrade requires a deployed release revision", errUtils.ErrHelmDiffFailed)
	}
	r.previousVersion = latest.Version
	r.baseline = renderReleaseManifest(latest)
	return nil
}

func (r *releaseReview) guardInstall(client *action.Install, loaded helmchart.Charter) error {
	chart, ok := loaded.(*chartv2.Chart)
	if !ok {
		return fmt.Errorf("%w: unsupported Helm chart type %T", errUtils.ErrHelmDiffFailed, loaded)
	}
	if !client.SkipCRDs {
		// Helm processes dependency conditions and tags before its pre-render
		// CRD writes. Suppress those writes and inspect that same chart in Run
		// once Helm has removed disabled dependencies.
		client.SkipCRDs = true
		r.installChart = chart
	}
	client.PostRenderer = r
	return nil
}

func (r *releaseReview) Run(rendered *bytes.Buffer) (*bytes.Buffer, error) {
	defer perf.Track(nil, "helm.releaseReview.Run")()
	if r.installChart != nil && len(r.installChart.CRDObjects()) > 0 {
		return nil, fmt.Errorf("%w: reviewed install cannot create chart CRDs before Helm renders; manage CRDs separately and set release.install.crds to skip", errUtils.ErrHelmDiffFailed)
	}
	if err := r.confirmBaseline(); err != nil {
		return nil, err
	}
	h := sha256.New()
	header := struct {
		Namespace, Release string
		PreviousVersion    int
		Baseline           [sha256.Size]byte
		CreateNamespace    bool
		Lifecycle          effectiveReleasePolicy
	}{
		Namespace: r.spec.Namespace, Release: r.spec.ReleaseName, PreviousVersion: r.previousVersion,
		Baseline: sha256.Sum256([]byte(r.baseline)), CreateNamespace: r.spec.CreateNamespace, Lifecycle: r.spec.Lifecycle.Policy,
	}
	if err := json.NewEncoder(h).Encode(header); err != nil {
		return nil, err
	}
	h.Write(rendered.Bytes())
	r.digest = hex.EncodeToString(h.Sum(nil))
	if r.expected != "" && r.expected != r.digest {
		return nil, fmt.Errorf("%w: rendered Helm release differs from the reviewed digest", errUtils.ErrHelmDiffFailed)
	}
	r.accepted = true
	return rendered, nil
}

func (r *releaseReview) permitsRecovery() bool {
	return r == nil || r.accepted
}

func diffManifests(ctx context.Context, config *schema.AtmosConfiguration, info *schema.ConfigAndStacksInfo,
	flags map[string]any, spec *chartSpec,
) (string, string, error) {
	if path, reviewed := flags[ReviewDigestFileFlag].(string); reviewed {
		return reviewedReleaseDiff(ctx, spec, flags, path)
	}
	if hasExplicitLifecycleFlags(flags) {
		return "", "", fmt.Errorf("%w: Helm lifecycle overrides on a preview require --%s", errUtils.ErrInvalidConfig, ReviewDigestFileFlag)
	}
	baseline, renderSpec, err := prepareDiff(ctx, config, info, flags, spec)
	if err != nil {
		return "", "", err
	}
	desired, err := renderChartManifest(ctx, renderSpec)
	return baseline, desired, err
}

func reviewedReleaseDiff(ctx context.Context, spec *chartSpec, flags map[string]any, path string) (string, string, error) {
	if against := flagString(flags, flagAgainst); path == "" || flagString(flags, flagFromManifest) != "" || (against != "" && against != againstRelease) {
		return "", "", fmt.Errorf("%w: --%s requires an output file and the live release baseline", errUtils.ErrInvalidConfig, ReviewDigestFileFlag)
	}
	spec.LifecycleFlags = flags
	spec.review = newReleaseReview(spec, "")
	result, err := applyHelmRelease(ctx, spec, true)
	if err != nil {
		return "", "", err
	}
	if !spec.review.accepted {
		return "", "", fmt.Errorf("%w: Helm did not render the release", errUtils.ErrHelmDiffFailed)
	}
	if err := os.WriteFile(path, []byte(spec.review.digest), reviewFileMode); err != nil {
		return "", "", fmt.Errorf("%w: write review digest %q: %w", errUtils.ErrHelmDiffFailed, path, err)
	}
	return spec.review.baseline, result.Manifest, nil
}
