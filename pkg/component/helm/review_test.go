package helm

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	release "helm.sh/helm/v4/pkg/release/v1"

	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
)

func reviewTestChart(t *testing.T) *chartSpec {
	t.Helper()
	spec := testdataChartSpec(t, "review")
	spec.Chart = t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(spec.Chart, "Chart.yaml"), []byte("apiVersion: v2\nname: reviewed\nversion: 0.1.0\n"), 0o600))
	require.NoError(t, os.Mkdir(filepath.Join(spec.Chart, "templates"), 0o700))
	manifest := `apiVersion: v1
kind: ConfigMap
metadata:
  name: reviewed
data:
  operation: "{{ if .Release.IsUpgrade }}upgrade{{ else }}install{{ end }}"
  revision: "{{ .Release.Revision }}"
`
	require.NoError(t, os.WriteFile(filepath.Join(spec.Chart, "templates", "config.yaml"), []byte(manifest), 0o600))
	return spec
}

func previewTestRelease(t *testing.T, spec *chartSpec) (string, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "digest")
	_, desired, err := diffManifests(t.Context(), nil, nil, map[string]any{ReviewDigestFileFlag: path}, spec)
	require.NoError(t, err)
	digest, err := os.ReadFile(path)
	require.NoError(t, err)
	require.True(t, validReviewDigest(string(digest)))
	return string(digest), desired
}

func TestReviewedHelmInstallAndUpgrade(t *testing.T) {
	actx := memoryActionContext(t)
	stubActionContext(t, actx)
	spec := reviewTestChart(t)
	install, rendered := previewTestRelease(t, spec)
	require.Contains(t, rendered, "install")
	require.Contains(t, rendered, `revision: "1"`)
	spec.review = newReleaseReview(spec, install)
	first, err := applyRelease(t.Context(), spec, false)
	require.NoError(t, err)
	require.Equal(t, rendered, first.Manifest)

	upgrade, rendered := previewTestRelease(t, spec)
	require.NotEqual(t, install, upgrade)
	require.Contains(t, rendered, "upgrade")
	require.Contains(t, rendered, `revision: "2"`)
	// A rejected guard must also bypass Atmos's automatic failure rollback.
	spec.review = newReleaseReview(spec, install)
	_, err = applyRelease(t.Context(), spec, false)
	require.ErrorContains(t, err, "differs from the reviewed digest")
	history, err := actx.cfg.Releases.History(spec.ReleaseName)
	require.NoError(t, err)
	require.Len(t, history, 1)

	spec.review = newReleaseReview(spec, upgrade)
	second, err := applyRelease(t.Context(), spec, false)
	require.NoError(t, err)
	require.Equal(t, rendered, second.Manifest)
}

func TestReviewedHelmGuardsHooksBeforeMutation(t *testing.T) {
	actx, kube := recordingActionContext(t)
	stubActionContext(t, actx)
	spec := reviewTestChart(t)
	spec.CreateNamespace = true
	hook := `apiVersion: v1
kind: ConfigMap
metadata:
  name: release-hook
  annotations:
    helm.sh/hook: pre-install
data:
  version: "{{ .Values.hook }}"
`
	require.NoError(t, os.WriteFile(filepath.Join(spec.Chart, "templates", "hook.yaml"), []byte(hook), 0o600))
	spec.Values["hook"] = "reviewed"
	digest, rendered := previewTestRelease(t, spec)
	require.Contains(t, rendered, "release-hook")

	spec.Values["hook"] = "changed"
	spec.review = newReleaseReview(spec, digest)
	kube.BuiltDocs = nil
	_, err := applyRelease(t.Context(), spec, false)
	require.ErrorContains(t, err, "differs from the reviewed digest")
	require.Empty(t, kube.BuiltDocs)
	deployed, err := getDeployedManifest(spec.ReleaseName, spec.Namespace)
	require.NoError(t, err)
	require.Empty(t, deployed)
}

func TestReviewedHelmRejectsPreRenderCRDCreation(t *testing.T) {
	actx, kube := recordingActionContext(t)
	stubActionContext(t, actx)
	spec := reviewTestChart(t)
	digest, _ := previewTestRelease(t, spec)
	require.NoError(t, os.Mkdir(filepath.Join(spec.Chart, "crds"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(spec.Chart, "crds", "widget.yaml"), []byte("kind: CustomResourceDefinition\n"), 0o600))
	kube.BuiltDocs = nil
	for _, dry := range []bool{true, false} {
		spec.review = newReleaseReview(spec, digest)
		_, err := applyRelease(t.Context(), spec, dry)
		require.ErrorIs(t, err, errUtils.ErrHelmDiffFailed)
		require.ErrorContains(t, err, "manage CRDs separately")
	}
	require.Empty(t, kube.BuiltDocs)

	_, _, err := diffManifests(t.Context(), nil, nil, map[string]any{ReviewDigestFileFlag: filepath.Join(t.TempDir(), "digest"), "crds": "skip"}, spec)
	require.NoError(t, err)
}

func TestReviewedHelmRejectsConcurrentBaselineChange(t *testing.T) {
	actx := memoryActionContext(t)
	spec := reviewTestChart(t)
	review := newReleaseReview(spec, "")
	review.releases = actx.cfg.Releases
	first := release.Mock(&release.MockReleaseOptions{Name: spec.ReleaseName, Namespace: spec.Namespace, Version: 1})
	require.NoError(t, review.releases.Create(first))
	history, err := review.releases.History(spec.ReleaseName)
	require.NoError(t, err)
	require.NoError(t, review.setBaseline(history))
	later := release.Mock(&release.MockReleaseOptions{Name: spec.ReleaseName, Namespace: spec.Namespace, Version: 2})
	require.NoError(t, review.releases.Create(later))
	_, err = review.Run(bytes.NewBufferString("same desired resources"))
	require.ErrorContains(t, err, "baseline changed")
	require.False(t, review.permitsRecovery())
}

func TestReviewedHelmInstallProcessesConditionalCRDs(t *testing.T) {
	actx, kube := recordingActionContext(t)
	stubActionContext(t, actx)
	spec := reviewTestChart(t)
	parentChart := "apiVersion: v2\nname: parent\nversion: 0.1.0\ndependencies:\n- name: optional\n  version: 0.1.0\n  condition: optional.enabled\n"
	require.NoError(t, os.WriteFile(filepath.Join(spec.Chart, "Chart.yaml"), []byte(parentChart), reviewFileMode))
	child := filepath.Join(spec.Chart, "charts", "optional")
	require.NoError(t, os.MkdirAll(filepath.Join(child, "crds"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(child, "Chart.yaml"), []byte("apiVersion: v2\nname: optional\nversion: 0.1.0\n"), reviewFileMode))
	require.NoError(t, os.WriteFile(filepath.Join(child, "crds", "widget.yaml"), []byte(planTestCRD), reviewFileMode))

	spec.Values["optional"] = map[string]any{"enabled": true}
	for _, dry := range []bool{true, false} {
		spec.review = newReleaseReview(spec, "")
		_, err := applyRelease(t.Context(), spec, dry)
		require.ErrorIs(t, err, errUtils.ErrHelmDiffFailed)
		require.Empty(t, kube.BuiltDocs)
	}
	spec.Values["optional"] = map[string]any{"enabled": false}
	digest, _ := previewTestRelease(t, spec)
	spec.review = newReleaseReview(spec, digest)
	_, err := applyRelease(t.Context(), spec, false)
	require.NoError(t, err)
	for _, doc := range kube.BuiltDocs {
		require.NotContains(t, doc, "CustomResourceDefinition")
	}
}

func TestReviewedHelmLifecycleOverridesAndFileErrors(t *testing.T) {
	actx := memoryActionContext(t)
	stubActionContext(t, actx)
	spec := reviewTestChart(t)
	_, _, err := diffManifests(t.Context(), nil, nil, map[string]any{"timeout": "10m"}, spec)
	require.ErrorIs(t, err, errUtils.ErrInvalidConfig)
	flags := map[string]any{"timeout": "10m", ReviewDigestFileFlag: filepath.Join(t.TempDir(), "missing", "digest")}
	_, _, err = diffManifests(t.Context(), nil, nil, flags, spec)
	require.ErrorIs(t, err, errUtils.ErrHelmDiffFailed)
	require.ErrorIs(t, err, os.ErrNotExist)
	path := filepath.Join(t.TempDir(), "digest")
	flags[ReviewDigestFileFlag] = path
	_, _, err = diffManifests(t.Context(), nil, nil, flags, spec)
	require.NoError(t, err)
	digest, err := os.ReadFile(path)
	require.NoError(t, err)
	spec.LifecycleFlags = nil
	spec.review = newReleaseReview(spec, string(digest))
	_, err = applyRelease(t.Context(), spec, false)
	require.ErrorContains(t, err, "differs from the reviewed digest")
	spec.LifecycleFlags = map[string]any{"timeout": "10m"}
	spec.review = newReleaseReview(spec, string(digest))
	_, err = applyRelease(t.Context(), spec, false)
	require.NoError(t, err)
}
