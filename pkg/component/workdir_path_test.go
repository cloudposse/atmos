package component

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	cfg "github.com/cloudposse/atmos/pkg/config"
	"github.com/cloudposse/atmos/pkg/provisioner"
	provWorkdir "github.com/cloudposse/atmos/pkg/provisioner/workdir"
	"github.com/cloudposse/atmos/pkg/schema"
)

// Compile-time guards: if any of these field names are renamed, the build
// breaks immediately and the test author knows to update all assertions.
var _ = schema.ConfigAndStacksInfo{
	BaseComponentPath: "",
	FinalComponent:    "",
	Stack:             "",
	ComponentSection:  map[string]any{},
}

var _ = schema.AtmosConfiguration{
	BasePath: "",
}

// ResolveWorkdirSubpath ─────────────────────────────────────────────────────.

func TestResolveWorkdirSubpath_JoinedPathExists(t *testing.T) {
	workdir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(workdir, "modules", "iam-policy"), 0o755))

	got, err := ResolveWorkdirSubpath("modules/iam-policy", workdir)

	require.NoError(t, err)
	assert.Equal(t, filepath.Join(workdir, "modules", "iam-policy"), got,
		"joined path exists → use it (issue #2364 fix)")
}

// TestResolveWorkdirSubpath_JoinedPathMissingFallsBack covers the
// inheritance-pointer scenario: metadata.component names an abstract base
// component, the cloned repo has its files at the workdir root, no such
// subdirectory exists. Pre-existing behavior must be preserved.
func TestResolveWorkdirSubpath_JoinedPathMissingFallsBack(t *testing.T) {
	workdir := t.TempDir()

	got, err := ResolveWorkdirSubpath("demo-cluster-codepipeline", workdir)

	require.NoError(t, err)
	assert.Equal(t, workdir, got,
		"missing subpath → fall back to workdir root (inheritance-pointer case)")
}

func TestResolveWorkdirSubpath_EmptySubpathReturnsRoot(t *testing.T) {
	workdir := t.TempDir()
	got, err := ResolveWorkdirSubpath("", workdir)
	require.NoError(t, err)
	assert.Equal(t, workdir, got)
}

// TestResolveWorkdirSubpath_AllowsParentSegment codifies the design decision
// that ".." segments are permitted in metadata.component (issue #2364):
// some upstream modules reference shared files via relative parent paths,
// and metadata.component is YAML-author controlled (same trust class as
// !exec / !template / !terraform.state). The joined sibling directory must
// exist on disk for the resolver to use it.
func TestResolveWorkdirSubpath_AllowsParentSegment(t *testing.T) {
	parent := t.TempDir()
	workdir := filepath.Join(parent, "primary-module")
	require.NoError(t, os.Mkdir(workdir, 0o755))
	sibling := filepath.Join(parent, "sibling-module")
	require.NoError(t, os.Mkdir(sibling, 0o755))

	got, err := ResolveWorkdirSubpath("../sibling-module", workdir)

	require.NoError(t, err)
	assert.Equal(t, sibling, got,
		"\"..\" segment must resolve to the sibling directory when it exists on disk")
}

// TestResolveWorkdirSubpath_RejectsAbsolutePath verifies that an absolute
// metadata.component value fails fast rather than being silently coerced
// into a child of workdirRoot by filepath.Join (metadata.component is
// contractually a relative subpath inside the provisioned workdir).
func TestResolveWorkdirSubpath_RejectsAbsolutePath(t *testing.T) {
	workdir := t.TempDir()

	absSubpath := filepath.Join(workdir, "modules", "iam-policy")
	require.True(t, filepath.IsAbs(absSubpath), "test prerequisite: subpath must be absolute")

	_, err := ResolveWorkdirSubpath(absSubpath, workdir)

	require.Error(t, err)
	assert.True(t, errors.Is(err, errUtils.ErrWorkdirProvision),
		"absolute subpath must wrap ErrWorkdirProvision")
	assert.Contains(t, err.Error(), "must be relative",
		"error message must explain the contract violation")
}

// TestResolveWorkdirSubpath_RejectsWindowsVolumeQualified guards against
// Windows volume-qualified relative paths like "C:modules\iam-policy".
// Filepath.IsAbs returns false for such inputs on Windows (they are "drive
// relative", interpreted against the drive's current directory), so
// VolumeName is checked alongside IsAbs to reject them. On non-Windows
// builds filepath.VolumeName always returns "" so this test is skipped.
func TestResolveWorkdirSubpath_RejectsWindowsVolumeQualified(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("filepath.VolumeName is OS-specific; meaningful only on Windows")
	}
	workdir := t.TempDir()

	_, err := ResolveWorkdirSubpath(`C:modules\iam-policy`, workdir)

	require.Error(t, err)
	assert.True(t, errors.Is(err, errUtils.ErrWorkdirProvision),
		"volume-qualified relative subpath must wrap ErrWorkdirProvision")
	assert.Contains(t, err.Error(), "must be relative",
		"error message must explain the contract violation")
}

// TestResolveWorkdirSubpath_RejectsAbsolutePathOutsideWorkdir is the
// adversarial counterpart: an absolute path pointing outside the workdir
// must also be rejected (not silently joined into a child of workdirRoot).
func TestResolveWorkdirSubpath_RejectsAbsolutePathOutsideWorkdir(t *testing.T) {
	workdir := t.TempDir()

	// Use a path guaranteed to be absolute on both Unix and Windows.
	var absOutside string
	if runtime.GOOS == "windows" {
		absOutside = `C:\Windows\System32`
	} else {
		absOutside = "/etc/passwd"
	}

	_, err := ResolveWorkdirSubpath(absOutside, workdir)

	require.Error(t, err)
	assert.True(t, errors.Is(err, errUtils.ErrWorkdirProvision),
		"absolute subpath outside workdir must wrap ErrWorkdirProvision")
}

func TestResolveWorkdirSubpath_RegularFileAtCandidate(t *testing.T) {
	workdir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(workdir, "exports"), []byte("not a dir"), 0o644))

	_, err := ResolveWorkdirSubpath("exports", workdir)
	require.Error(t, err)
	assert.True(t, errors.Is(err, errUtils.ErrWorkdirProvision),
		"non-directory at candidate must wrap ErrWorkdirProvision")
}

// ApplyWorkdirSubpathToSection ──────────────────────────────────────────────.

func TestApplyWorkdirSubpathToSection_JoinsSubpath(t *testing.T) {
	workdirRoot := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(workdirRoot, "modules", "iam-policy"), 0o755))
	info := &schema.ConfigAndStacksInfo{
		BaseComponentPath: "modules/iam-policy",
		ComponentSection: map[string]any{
			provWorkdir.WorkdirPathKey: workdirRoot,
		},
	}

	got, err := ApplyWorkdirSubpathToSection(info)
	require.NoError(t, err)

	expected := filepath.Join(workdirRoot, "modules", "iam-policy")
	assert.Equal(t, expected, got)
	assert.Equal(t, expected, info.ComponentSection[provWorkdir.WorkdirPathKey],
		"WorkdirPathKey should be mutated in place to the joined subpath")
	_, applied := info.ComponentSection[workdirSubpathAppliedKey].(subpathAppliedMarker)
	assert.True(t, applied, "sentinel marker should be set")
}

// TestApplyWorkdirSubpathToSection_InheritancePointerPreservesRoot is the
// regression guard for the case where metadata.component is used as an
// inheritance/identity pointer (an abstract base component name) rather than
// as a real subdirectory. The cloned repo has files at its root and no
// matching subdirectory; WorkdirPathKey must stay at the workdir root.
func TestApplyWorkdirSubpathToSection_InheritancePointerPreservesRoot(t *testing.T) {
	workdirRoot := t.TempDir()
	// Note: no subdirectory is created for "demo-cluster-codepipeline".
	info := &schema.ConfigAndStacksInfo{
		BaseComponentPath: "demo-cluster-codepipeline",
		ComponentSection: map[string]any{
			provWorkdir.WorkdirPathKey: workdirRoot,
		},
	}

	got, err := ApplyWorkdirSubpathToSection(info)
	require.NoError(t, err)

	assert.Equal(t, workdirRoot, got, "missing subpath must fall back to workdir root")
	assert.Equal(t, workdirRoot, info.ComponentSection[provWorkdir.WorkdirPathKey],
		"WorkdirPathKey should remain at the workdir root for inheritance-pointer use")
	_, applied := info.ComponentSection[workdirSubpathAppliedKey].(subpathAppliedMarker)
	assert.True(t, applied, "sentinel marker is set even when no join happens, so repeat calls are no-ops")
}

func TestApplyWorkdirSubpathToSection_NoWorkdirPathKey(t *testing.T) {
	info := &schema.ConfigAndStacksInfo{
		BaseComponentPath: "exports",
		ComponentSection:  map[string]any{},
	}

	got, err := ApplyWorkdirSubpathToSection(info)
	require.NoError(t, err)

	assert.Empty(t, got)
	_, mutated := info.ComponentSection[provWorkdir.WorkdirPathKey]
	assert.False(t, mutated, "must not introduce WorkdirPathKey when it was absent")
	_, applied := info.ComponentSection[workdirSubpathAppliedKey]
	assert.False(t, applied, "must not set the sentinel when nothing was joined")
}

func TestApplyWorkdirSubpathToSection_EmptyWorkdirPath(t *testing.T) {
	info := &schema.ConfigAndStacksInfo{
		BaseComponentPath: "exports",
		ComponentSection: map[string]any{
			provWorkdir.WorkdirPathKey: "",
		},
	}

	got, err := ApplyWorkdirSubpathToSection(info)
	require.NoError(t, err)

	assert.Empty(t, got)
	assert.Equal(t, "", info.ComponentSection[provWorkdir.WorkdirPathKey])
}

// TestApplyWorkdirSubpathToSection_DoubleCallAppliesOnce verifies idempotency:
// the second call must not produce <workdir>/<subpath>/<subpath>.
func TestApplyWorkdirSubpathToSection_DoubleCallAppliesOnce(t *testing.T) {
	workdirRoot := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(workdirRoot, "exports"), 0o755))
	info := &schema.ConfigAndStacksInfo{
		BaseComponentPath: "exports",
		ComponentSection: map[string]any{
			provWorkdir.WorkdirPathKey: workdirRoot,
		},
	}
	expected := filepath.Join(workdirRoot, "exports")

	first, err := ApplyWorkdirSubpathToSection(info)
	require.NoError(t, err)
	assert.Equal(t, expected, first)

	second, err := ApplyWorkdirSubpathToSection(info)
	require.NoError(t, err)
	assert.Equal(t, expected, second)
	assert.Equal(t, expected, info.ComponentSection[provWorkdir.WorkdirPathKey])
}

// TestApplyWorkdirSubpathToSection_SentinelGatesDoubleJoin is the negative-path
// counterpart to DoubleCallAppliesOnce: deleting the sentinel must re-enable
// the join, proving the sentinel (not some other invariant) is what gates
// idempotency. Required by CLAUDE.md "Include negative-path tests for
// recovery logic".
func TestApplyWorkdirSubpathToSection_SentinelGatesDoubleJoin(t *testing.T) {
	workdirRoot := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(workdirRoot, "exports"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(workdirRoot, "exports", "exports"), 0o755))
	info := &schema.ConfigAndStacksInfo{
		BaseComponentPath: "exports",
		ComponentSection: map[string]any{
			provWorkdir.WorkdirPathKey: workdirRoot,
		},
	}

	first, err := ApplyWorkdirSubpathToSection(info)
	require.NoError(t, err)
	require.Equal(t, filepath.Join(workdirRoot, "exports"), first)

	delete(info.ComponentSection, workdirSubpathAppliedKey)

	second, err := ApplyWorkdirSubpathToSection(info)
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(workdirRoot, "exports", "exports"), second,
		"with the sentinel removed the second call must re-join, proving the sentinel is the gate")
}

// TestApplyWorkdirSubpathToSection_UserYAMLCannotForgeSentinel guards against
// a YAML-author setting `_workdir_subpath_applied: <anything>` and silently
// bypassing the join. The sentinel must be a typed marker, not a presence
// check.
func TestApplyWorkdirSubpathToSection_UserYAMLCannotForgeSentinel(t *testing.T) {
	workdirRoot := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(workdirRoot, "exports"), 0o755))
	for _, forged := range []any{true, "applied", 1, map[string]any{}} {
		info := &schema.ConfigAndStacksInfo{
			BaseComponentPath: "exports",
			ComponentSection: map[string]any{
				provWorkdir.WorkdirPathKey: workdirRoot,
				workdirSubpathAppliedKey:   forged,
			},
		}

		got, err := ApplyWorkdirSubpathToSection(info)
		require.NoError(t, err)

		assert.Equal(t, filepath.Join(workdirRoot, "exports"), got,
			"forged sentinel %T(%v) must not bypass the join", forged, forged)
	}
}

// BuildAndResolveWorkdirPath ────────────────────────────────────────────────.

func TestBuildAndResolveWorkdirPath_ExistingDir(t *testing.T) {
	basePath := t.TempDir()
	stack := "dev"
	componentName := "null-label-exports"
	subpath := "exports"

	// Independent oracle: hand-computed rather than via provWorkdir.BuildPath, so this test
	// still catches a regression in BuildPath's own encoding. Both this setup and
	// BuildAndResolveWorkdirPath itself would otherwise call the same BuildPath -- if it
	// silently produced the wrong segment, setup and assertion would agree with each other
	// (and each other only) without ever exercising the real encoding contract.
	// "dev" + "null-label-exports" hashes (sha256, first 8 hex chars) to "83954218" --
	// verified independently with `printf 'dev\x00null-label-exports' | shasum -a 256`.
	expectedRoot := filepath.Join(basePath, provWorkdir.WorkdirPath, cfg.TerraformComponentType, "dev-null-label-exports-83954218")
	expectedCandidate := filepath.Join(expectedRoot, subpath)
	require.NoError(t, os.MkdirAll(expectedCandidate, 0o755))

	atmosConfig := &schema.AtmosConfiguration{BasePath: basePath}
	info := &schema.ConfigAndStacksInfo{
		FinalComponent:    componentName,
		Stack:             stack,
		BaseComponentPath: subpath,
		ComponentSection:  map[string]any{},
	}

	candidate, exists, err := BuildAndResolveWorkdirPath(atmosConfig, info, cfg.TerraformComponentType)
	require.NoError(t, err)
	assert.True(t, exists)
	assert.Equal(t, expectedCandidate, candidate)
}

// TestBuildAndResolveWorkdirPath_AllComponentTypes verifies the componentType
// parameter is honored across all four executors: each must resolve under
// .workdir/<componentType>/, not curve-fitted to terraform. This is the
// component-type parity check osterman called for in PR #2371.
func TestBuildAndResolveWorkdirPath_AllComponentTypes(t *testing.T) {
	for _, componentType := range []string{
		cfg.TerraformComponentType,
		cfg.HelmfileComponentType,
		cfg.PackerComponentType,
		cfg.AnsibleComponentType,
	} {
		t.Run(componentType, func(t *testing.T) {
			basePath := t.TempDir()
			stack := "dev"
			componentName := "my-component"

			// "dev" + "my-component" hashes (sha256, first 8 hex chars) to "586812c3" --
			// verified independently with `printf 'dev\x00my-component' | shasum -a 256`,
			// computed here rather than via provWorkdir.BuildPath so this still catches a
			// regression in BuildPath's own encoding.
			expectedRoot := filepath.Join(basePath, provWorkdir.WorkdirPath, componentType, "dev-my-component-586812c3")
			require.NoError(t, os.MkdirAll(expectedRoot, 0o755))

			atmosConfig := &schema.AtmosConfiguration{BasePath: basePath}
			info := &schema.ConfigAndStacksInfo{
				FinalComponent:   componentName,
				Stack:            stack,
				ComponentSection: map[string]any{},
			}

			candidate, exists, err := BuildAndResolveWorkdirPath(atmosConfig, info, componentType)
			require.NoError(t, err)
			assert.True(t, exists)
			assert.Equal(t, expectedRoot, candidate,
				"%s component must resolve under .workdir/%s/", componentType, componentType)
			assert.Contains(t, candidate, string(filepath.Separator)+componentType+string(filepath.Separator),
				"resolved path must include the %s subdirectory", componentType)
		})
	}
}

// TestBuildAndResolveWorkdirPath_AllComponentTypesWithSubpath verifies
// metadata.component subpath join works uniformly across all four executors —
// not curve-fitted to terraform.
func TestBuildAndResolveWorkdirPath_AllComponentTypesWithSubpath(t *testing.T) {
	for _, componentType := range []string{
		cfg.TerraformComponentType,
		cfg.HelmfileComponentType,
		cfg.PackerComponentType,
		cfg.AnsibleComponentType,
	} {
		t.Run(componentType, func(t *testing.T) {
			basePath := t.TempDir()
			stack := "dev"
			componentName := "my-component"
			// Production input mirrors a YAML-derived metadata.component value
			// ("modules/foo"); compose the expected on-disk path with split
			// segments so we never feed forward slashes into filepath.Join.
			subpathYAML := "modules/foo"

			// "dev" + "my-component" hashes (sha256, first 8 hex chars) to "586812c3" --
			// verified independently with `printf 'dev\x00my-component' | shasum -a 256`,
			// computed here rather than via provWorkdir.BuildPath so this still catches a
			// regression in BuildPath's own encoding.
			workdirRoot := filepath.Join(basePath, provWorkdir.WorkdirPath, componentType, "dev-my-component-586812c3")
			expectedCandidate := filepath.Join(workdirRoot, "modules", "foo")
			require.NoError(t, os.MkdirAll(expectedCandidate, 0o755))

			atmosConfig := &schema.AtmosConfiguration{BasePath: basePath}
			info := &schema.ConfigAndStacksInfo{
				FinalComponent:    componentName,
				Stack:             stack,
				BaseComponentPath: subpathYAML,
				ComponentSection:  map[string]any{},
			}

			candidate, exists, err := BuildAndResolveWorkdirPath(atmosConfig, info, componentType)
			require.NoError(t, err)
			assert.True(t, exists)
			assert.Equal(t, expectedCandidate, candidate,
				"%s must honor metadata.component subpath %q (issue #2364)", componentType, subpathYAML)
		})
	}
}

// TestBuildAndResolveWorkdirPath_InheritancePointerFallsBack covers the
// case where metadata.component is an inheritance pointer: the workdir root
// exists (provisioned earlier) but the named subdirectory does not. The
// resolver returns the workdir root with exists=true so plan-diff and
// verify-plan can still locate the planfile.
func TestBuildAndResolveWorkdirPath_InheritancePointerFallsBack(t *testing.T) {
	basePath := t.TempDir()
	stack := "dev"
	componentName := "demo-cluster-codepipeline-iac"
	// "dev" + "demo-cluster-codepipeline-iac" hashes (sha256, first 8 hex chars) to
	// "a654c9b7" -- verified independently with
	// `printf 'dev\x00demo-cluster-codepipeline-iac' | shasum -a 256`, computed here
	// rather than via provWorkdir.BuildPath so this still catches a regression in
	// BuildPath's own encoding.
	root := filepath.Join(basePath, provWorkdir.WorkdirPath, cfg.TerraformComponentType, "dev-demo-cluster-codepipeline-iac-a654c9b7")
	require.NoError(t, os.MkdirAll(root, 0o755))
	// Note: no "demo-cluster-codepipeline" subdirectory inside root.

	atmosConfig := &schema.AtmosConfiguration{BasePath: basePath}
	info := &schema.ConfigAndStacksInfo{
		FinalComponent:    componentName,
		Stack:             stack,
		BaseComponentPath: "demo-cluster-codepipeline",
		ComponentSection:  map[string]any{},
	}

	candidate, exists, err := BuildAndResolveWorkdirPath(atmosConfig, info, cfg.TerraformComponentType)
	require.NoError(t, err)
	assert.True(t, exists, "workdir root exists; resolver must return exists=true")
	assert.Equal(t, root, candidate, "inheritance-pointer subpath missing → fall back to workdir root")
}

// TestBuildAndResolveWorkdirPath_NonExistentDir returns exists=false, no
// error so callers retain their fallback path. Workdir not provisioned yet.
func TestBuildAndResolveWorkdirPath_NonExistentDir(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{BasePath: t.TempDir()}
	info := &schema.ConfigAndStacksInfo{
		FinalComponent:    "missing-component",
		Stack:             "dev",
		BaseComponentPath: "exports",
		ComponentSection:  map[string]any{},
	}
	// "dev" + "missing-component" hashes (sha256, first 8 hex chars) to "0fc0795a" --
	// verified independently with `printf 'dev\x00missing-component' | shasum -a 256`,
	// computed here rather than via provWorkdir.BuildPath so this still catches a
	// regression in BuildPath's own encoding.
	expectedRoot := filepath.Join(atmosConfig.BasePath, provWorkdir.WorkdirPath, cfg.TerraformComponentType, "dev-missing-component-0fc0795a")

	candidate, exists, err := BuildAndResolveWorkdirPath(atmosConfig, info, cfg.TerraformComponentType)
	require.NoError(t, err)
	assert.False(t, exists)
	assert.Equal(t, expectedRoot, candidate,
		"workdir not provisioned → ResolveWorkdirSubpath falls back to root and stat returns ENOENT")
}

// TestBuildAndResolveWorkdirPath_RegularFileAtCandidate surfaces a
// non-directory at the candidate path as a wrapped error rather than a silent
// exists=false, so corrupt state is not masked.
func TestBuildAndResolveWorkdirPath_RegularFileAtCandidate(t *testing.T) {
	basePath := t.TempDir()
	stack := "dev"
	componentName := "corrupt"
	subpath := "exports"

	// root is built via the real BuildPath (not a hand-joined literal) because this test
	// exercises BuildAndResolveWorkdirPath's stat-handling branch, not BuildPath's own
	// encoding -- using the real function as the oracle here keeps it correct regardless of
	// BuildPath's naming formula.
	root, err := provWorkdir.BuildPath(basePath, cfg.TerraformComponentType, componentName, stack, nil)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(root, 0o755))
	candidate := filepath.Join(root, subpath)
	require.NoError(t, os.WriteFile(candidate, []byte("not a directory"), 0o644))

	atmosConfig := &schema.AtmosConfiguration{BasePath: basePath}
	info := &schema.ConfigAndStacksInfo{
		FinalComponent:    componentName,
		Stack:             stack,
		BaseComponentPath: subpath,
		ComponentSection:  map[string]any{},
	}

	_, exists, err := BuildAndResolveWorkdirPath(atmosConfig, info, cfg.TerraformComponentType)
	require.Error(t, err)
	assert.False(t, exists)
	assert.True(t, errors.Is(err, errUtils.ErrWorkdirProvision),
		"non-directory at candidate must wrap ErrWorkdirProvision")
}

func TestBuildAndResolveWorkdirPath_StatErrorPropagates(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("os.Chmod cannot deny directory traversal on Windows, and os.Getuid is not meaningful there")
	}
	if os.Getuid() == 0 {
		t.Skip("test relies on POSIX permission denial; root bypasses chmod")
	}
	basePath := t.TempDir()
	stack := "dev"
	componentName := "guarded"
	subpath := "exports"

	// Create the workdir root, then chmod the parent so the candidate stat
	// fails with EACCES rather than ENOENT. root is built via the real BuildPath (not a
	// hand-joined literal) because this test exercises BuildAndResolveWorkdirPath's
	// stat-handling branch, not BuildPath's own encoding.
	root, err := provWorkdir.BuildPath(basePath, cfg.TerraformComponentType, componentName, stack, nil)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(root, 0o755))
	require.NoError(t, os.Chmod(root, 0o000))
	t.Cleanup(func() { _ = os.Chmod(root, 0o755) })

	atmosConfig := &schema.AtmosConfiguration{BasePath: basePath}
	info := &schema.ConfigAndStacksInfo{
		FinalComponent:    componentName,
		Stack:             stack,
		BaseComponentPath: subpath,
		ComponentSection:  map[string]any{},
	}

	_, _, err = BuildAndResolveWorkdirPath(atmosConfig, info, cfg.TerraformComponentType)
	require.Error(t, err)
	assert.True(t, errors.Is(err, errUtils.ErrWorkdirProvision),
		"non-ENOENT stat failures must wrap ErrWorkdirProvision")
}

// TestBuildAndResolveWorkdirPath_PathTraversalPropagates verifies that when the
// stack name attempts to escape basePath (e.g. via "../" segments), the
// errUtils.ErrPathTraversal returned by provWorkdir.BuildPath propagates through
// BuildAndResolveWorkdirPath as ("", false, err) instead of being silently
// swallowed. Mirrors provWorkdir.TestBuildPath_RejectsStackTraversal but exercises
// this package's own error-handling branch added alongside BuildPath's (string,
// error) signature change.
func TestBuildAndResolveWorkdirPath_PathTraversalPropagates(t *testing.T) {
	atmosConfig := &schema.AtmosConfiguration{BasePath: t.TempDir()}
	info := &schema.ConfigAndStacksInfo{
		FinalComponent:   "vpc",
		Stack:            "../../../../../../evil",
		ComponentSection: map[string]any{},
	}

	candidate, exists, err := BuildAndResolveWorkdirPath(atmosConfig, info, cfg.TerraformComponentType)
	require.Error(t, err)
	assert.True(t, errors.Is(err, errUtils.ErrPathTraversal),
		"a stack name escaping basePath must surface ErrPathTraversal, not be silently resolved")
	assert.False(t, exists)
	assert.Empty(t, candidate)
}

// ProvisionAndResolveComponentPath ──────────────────────────────────────────.

func TestProvisionAndResolveComponentPathDryRunDoesNotCreateSourceOrWorkdir(t *testing.T) {
	for _, source := range []bool{false, true} {
		t.Run(map[bool]string{false: "local", true: "source"}[source], func(t *testing.T) {
			base := t.TempDir()
			section := map[string]any{
				"component": "vpc", "atmos_component": "vpc", "atmos_stack": "dev",
				"provision": map[string]any{"workdir": map[string]any{"enabled": true}},
			}
			if source {
				section["source"] = map[string]any{"uri": "./does-not-exist"}
			}
			info := &schema.ConfigAndStacksInfo{DryRun: true, FinalComponent: "vpc", Stack: "dev", ComponentSection: section}
			path, exists, err := ProvisionAndResolveComponentPath(context.Background(), provisioner.OutputWriters{}, &schema.AtmosConfiguration{BasePath: base}, info, cfg.TerraformComponentType, filepath.Join(base, "components", "vpc"))
			require.NoError(t, err)
			assert.False(t, exists)
			assert.NotEmpty(t, path)
			entries, err := os.ReadDir(base)
			require.NoError(t, err)
			assert.Empty(t, entries, "dry-run must not download source or create an empty workdir")
		})
	}
}

func TestResolveRetainedWorkdirRecordsPathWithoutProvisioning(t *testing.T) {
	base := t.TempDir()
	fallback := filepath.Join(base, "components", "vpc")
	config := &schema.AtmosConfiguration{BasePath: base}
	section := map[string]any{
		"component": "vpc", "atmos_component": "vpc", "atmos_stack": "dev",
		"provision": map[string]any{"workdir": map[string]any{"enabled": true}},
		"source":    map[string]any{"uri": "./module"},
	}
	info := &schema.ConfigAndStacksInfo{FinalComponent: "vpc", Stack: "dev", ComponentSection: section}

	path, err := ResolveRetainedWorkdir(config, info, cfg.TerraformComponentType, fallback)

	require.NoError(t, err)
	assert.Equal(t, path, section[provWorkdir.WorkdirPathKey], "the retained workdir becomes the component's working directory")
	assert.Contains(t, filepath.ToSlash(path), "/.workdir/terraform/dev-vpc-")
	entries, err := os.ReadDir(base)
	require.NoError(t, err)
	assert.Empty(t, entries, "locating a retained workdir must not create or download anything")

	// A reviewed plan ran with the provider's module source. Without a discovered source, an
	// enabled workdir still follows source target rules, including an explicit working_directory.
	chosen := filepath.Join(base, "chosen")
	unsourced := &schema.ConfigAndStacksInfo{FinalComponent: "vpc", Stack: "dev", ComponentSection: map[string]any{
		"component": "vpc", "atmos_component": "vpc", "atmos_stack": "dev",
		"provision": map[string]any{"workdir": map[string]any{"enabled": true}},
		"metadata":  map[string]any{"working_directory": chosen},
	}}
	path, err = ResolveRetainedWorkdir(config, unsourced, cfg.TerraformComponentType, fallback)
	require.NoError(t, err)
	assert.Equal(t, chosen, path)
	assert.Equal(t, chosen, unsourced.ComponentSection[provWorkdir.WorkdirPathKey])
	entries, err = os.ReadDir(base)
	require.NoError(t, err)
	assert.Empty(t, entries, "locating a retained workdir must not create or download anything")

	// Without a workdir the component keeps its own directory and nothing is recorded.
	plain := &schema.ConfigAndStacksInfo{FinalComponent: "vpc", Stack: "dev", ComponentSection: map[string]any{}}
	path, err = ResolveRetainedWorkdir(config, plain, cfg.TerraformComponentType, base)
	require.NoError(t, err)
	assert.Equal(t, base, path)
	assert.NotContains(t, plain.ComponentSection, provWorkdir.WorkdirPathKey)
}

// A retained workdir is located again for each phase of a command. Replacing the selected path with the
// workdir root also clears the applied marker, so the next resolution selects source_subdir again
// instead of returning the root.
func TestResolveRetainedWorkdirSelectsSourceSubdirOnEveryCall(t *testing.T) {
	base := t.TempDir()
	fallback := filepath.Join(base, "components", "vpc")
	config := &schema.AtmosConfiguration{BasePath: base}
	section := map[string]any{
		"component": "vpc", "atmos_component": "vpc", "atmos_stack": "dev",
		"provision": map[string]any{"workdir": map[string]any{"enabled": true}},
		"source":    map[string]any{"uri": "./module"},
		"metadata":  map[string]any{"source_subdir": "modules/app"},
	}
	info := &schema.ConfigAndStacksInfo{FinalComponent: "vpc", Stack: "dev", ComponentSection: section}
	root, err := provWorkdir.BuildPath(base, cfg.TerraformComponentType, "vpc", "dev", section)
	require.NoError(t, err)
	module := filepath.Join(root, "modules", "app")
	require.NoError(t, os.MkdirAll(module, 0o755))

	for call := 1; call <= 2; call++ {
		path, err := ResolveRetainedWorkdir(config, info, cfg.TerraformComponentType, fallback)
		require.NoError(t, err)
		assert.Equal(t, module, path, "call %d selects the source subdirectory", call)
		assert.Equal(t, module, section[provWorkdir.WorkdirPathKey], "call %d records the selected path", call)
	}
}

// TestProvisionAndResolveComponentPath_NoSourceReturnsFallback verifies the
// short-circuit when no source is configured: the orchestrator must skip
// AutoProvisionSource entirely and report whether the fallback exists.
func TestProvisionAndResolveComponentPath_NoSourceReturnsFallback(t *testing.T) {
	componentDir := t.TempDir()
	atmosConfig := &schema.AtmosConfiguration{BasePath: componentDir}
	info := &schema.ConfigAndStacksInfo{
		FinalComponent:   "no-source-component",
		Stack:            "dev",
		ComponentSection: map[string]any{},
	}

	got, exists, err := ProvisionAndResolveComponentPath(
		context.Background(), provisioner.OutputWriters{}, atmosConfig, info, cfg.TerraformComponentType, componentDir,
	)

	require.NoError(t, err)
	assert.True(t, exists, "fallback dir exists on disk → exists=true")
	assert.Equal(t, componentDir, got, "no source declared → return fallback verbatim")
}

// TestProvisionAndResolveComponentPath_NoSourceFallbackIsRegularFile verifies
// the no-source path surfaces an explicit error (rather than silently
// reporting exists=false) when the fallback path exists on disk but is a
// regular file instead of a directory. The previous u.IsDirectory-based
// implementation collapsed this case into ENOENT, hiding corrupt/wrong-type
// state from callers.
func TestProvisionAndResolveComponentPath_NoSourceFallbackIsRegularFile(t *testing.T) {
	tempDir := t.TempDir()
	regularFile := filepath.Join(tempDir, "components-as-a-file")
	require.NoError(t, os.WriteFile(regularFile, []byte("not a directory"), 0o644))

	atmosConfig := &schema.AtmosConfiguration{BasePath: tempDir}
	info := &schema.ConfigAndStacksInfo{
		FinalComponent:   "regular-file-fallback",
		Stack:            "dev",
		ComponentSection: map[string]any{},
	}

	_, exists, err := ProvisionAndResolveComponentPath(
		context.Background(), provisioner.OutputWriters{}, atmosConfig, info, cfg.TerraformComponentType, regularFile,
	)

	require.Error(t, err)
	assert.False(t, exists)
	assert.True(t, errors.Is(err, errUtils.ErrInvalidComponent),
		"non-directory fallback must wrap ErrInvalidComponent (matches the pattern in cmd/describe_component.go)")
	assert.Contains(t, err.Error(), "exists but is not a directory",
		"error message must distinguish 'exists but not a dir' from ENOENT")
}

// TestProvisionAndResolveComponentPath_NoSourceMissingDir verifies the
// no-source path correctly reports exists=false when the fallback directory
// has not been created.
func TestProvisionAndResolveComponentPath_NoSourceMissingDir(t *testing.T) {
	missingDir := filepath.Join(t.TempDir(), "does-not-exist")
	atmosConfig := &schema.AtmosConfiguration{BasePath: t.TempDir()}
	info := &schema.ConfigAndStacksInfo{
		FinalComponent:   "missing",
		Stack:            "dev",
		ComponentSection: map[string]any{},
	}

	got, exists, err := ProvisionAndResolveComponentPath(
		context.Background(), provisioner.OutputWriters{}, atmosConfig, info, cfg.TerraformComponentType, missingDir,
	)

	require.NoError(t, err, "missing dir is not an error — caller decides what to do")
	assert.False(t, exists)
	assert.Equal(t, missingDir, got)
}

// TestProvisionAndResolveComponentPath_LocalComponentWorkdirProvisionedEarly is the
// regression test for #3192: a LOCAL component (no JIT source) with
// `provision.workdir.enabled: true` must have its isolated workdir provisioned HERE —
// before backend.tf.json / varfile generation — so those generated files land in the
// per-run workdir rather than in the shared source component directory. Previously the
// workdir provisioner only ran at the before.terraform.init hook (after generation), so
// generated files were written to the source dir, and concurrent `atmos terraform plan
// --all` runs raced on the same source backend.tf.json ("JSON data ends prematurely").
func TestProvisionAndResolveComponentPath_LocalComponentWorkdirProvisionedEarly(t *testing.T) {
	basePath := t.TempDir()
	// A local component source on disk (no JIT `source:` declared).
	sourceDir := filepath.Join(basePath, "components", "terraform", "vpc")
	require.NoError(t, os.MkdirAll(sourceDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(sourceDir, "main.tf"), []byte("# vpc\n"), 0o644))

	atmosConfig := &schema.AtmosConfiguration{BasePath: basePath}
	info := &schema.ConfigAndStacksInfo{
		FinalComponent: "vpc",
		Stack:          "dev",
		ComponentSection: map[string]any{
			"component":       "vpc",
			"atmos_component": "vpc",
			"atmos_stack":     "dev",
			"provision": map[string]any{
				"workdir": map[string]any{"enabled": true},
			},
		},
	}

	got, exists, err := ProvisionAndResolveComponentPath(
		context.Background(), provisioner.OutputWriters{}, atmosConfig, info, cfg.TerraformComponentType, sourceDir,
	)
	require.NoError(t, err)
	assert.True(t, exists, "provisioned workdir must exist on disk")

	// The resolved path must be the isolated workdir, NOT the shared source component dir.
	workdirRoot := filepath.Join(basePath, provWorkdir.WorkdirPath, cfg.TerraformComponentType)
	assert.Truef(t, strings.HasPrefix(got, workdirRoot),
		"resolved path %q must be under the workdir root %q, not the source dir", got, workdirRoot)
	assert.NotEqual(t, sourceDir, got, "must not resolve to the shared source directory")

	// WorkdirPathKey must be set so downstream backend/varfile writes target the workdir.
	wp, ok := info.ComponentSection[provWorkdir.WorkdirPathKey].(string)
	require.True(t, ok, "WorkdirPathKey must be set after early workdir provisioning")
	assert.True(t, strings.HasPrefix(wp, workdirRoot))

	// The local component files must have been synced into the workdir.
	assert.FileExists(t, filepath.Join(got, "main.tf"))
}

// TestProvisionAndResolveComponentPath_NonTerraformWorkdirNotProvisioned is the negative-path
// counterpart to the test above: the early workdir provisioning is gated to Terraform, because
// ProvisionWorkdir builds a terraform-specific workdir. A LOCAL non-Terraform (e.g. Helmfile)
// component with provision.workdir.enabled must NOT be resolved through a terraform workdir — it
// falls back to its source directory and leaves WorkdirPathKey unset.
func TestProvisionAndResolveComponentPath_NonTerraformWorkdirNotProvisioned(t *testing.T) {
	basePath := t.TempDir()
	sourceDir := filepath.Join(basePath, "components", "helmfile", "nginx")
	require.NoError(t, os.MkdirAll(sourceDir, 0o755))

	atmosConfig := &schema.AtmosConfiguration{BasePath: basePath}
	info := &schema.ConfigAndStacksInfo{
		FinalComponent: "nginx",
		Stack:          "dev",
		ComponentSection: map[string]any{
			"component":       "nginx",
			"atmos_component": "nginx",
			"atmos_stack":     "dev",
			"provision": map[string]any{
				"workdir": map[string]any{"enabled": true},
			},
		},
	}

	got, exists, err := ProvisionAndResolveComponentPath(
		context.Background(), provisioner.OutputWriters{}, atmosConfig, info, cfg.HelmfileComponentType, sourceDir,
	)
	require.NoError(t, err)
	assert.True(t, exists)
	assert.Equal(t, sourceDir, got, "non-Terraform component must resolve to its source dir, not a terraform workdir")
	_, hasWorkdir := info.ComponentSection[provWorkdir.WorkdirPathKey]
	assert.False(t, hasWorkdir, "WorkdirPathKey must not be set for a non-Terraform component")
}

// TestProvisionAndResolveComponentPath_TerraformWorkdirProvisionError exercises the error return
// when the up-front workdir provisioning fails (here: a workdir-enabled local component missing the
// required atmos_stack). The failure must surface wrapped in ErrWorkdirProvision.
func TestProvisionAndResolveComponentPath_TerraformWorkdirProvisionError(t *testing.T) {
	basePath := t.TempDir()
	atmosConfig := &schema.AtmosConfiguration{BasePath: basePath}
	info := &schema.ConfigAndStacksInfo{
		FinalComponent: "vpc",
		Stack:          "dev",
		ComponentSection: map[string]any{
			"component":       "vpc",
			"atmos_component": "vpc",
			// atmos_stack intentionally omitted → workdir provisioning fails.
			"provision": map[string]any{"workdir": map[string]any{"enabled": true}},
		},
	}

	_, exists, err := ProvisionAndResolveComponentPath(
		context.Background(), provisioner.OutputWriters{}, atmosConfig, info,
		cfg.TerraformComponentType, filepath.Join(basePath, "components", "terraform", "vpc"),
	)

	require.Error(t, err)
	assert.False(t, exists)
	assert.True(t, errors.Is(err, errUtils.ErrWorkdirProvision),
		"workdir provisioning failure must wrap ErrWorkdirProvision")
}

// TestProvisionAndResolveComponentPath_LocalWorkdirSubpathError exercises the subpath-resolution
// error return: after the workdir is provisioned, an absolute metadata.component
// (BaseComponentPath) is rejected by ApplyWorkdirSubpathToSection (metadata.component must be a
// relative subpath), and the error must propagate wrapped in ErrWorkdirProvision.
func TestProvisionAndResolveComponentPath_LocalWorkdirSubpathError(t *testing.T) {
	basePath := t.TempDir()
	sourceDir := filepath.Join(basePath, "components", "terraform", "vpc")
	require.NoError(t, os.MkdirAll(sourceDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(sourceDir, "main.tf"), []byte("# vpc\n"), 0o644))

	// t.TempDir() is absolute, so this is an absolute metadata.component subpath — rejected.
	absSubpath := filepath.Join(t.TempDir(), "abs-subpath")

	atmosConfig := &schema.AtmosConfiguration{BasePath: basePath}
	info := &schema.ConfigAndStacksInfo{
		FinalComponent:    "vpc",
		Stack:             "dev",
		BaseComponentPath: absSubpath,
		ComponentSection: map[string]any{
			"component":       "vpc",
			"atmos_component": "vpc",
			"atmos_stack":     "dev",
			"provision":       map[string]any{"workdir": map[string]any{"enabled": true}},
		},
	}

	_, exists, err := ProvisionAndResolveComponentPath(
		context.Background(), provisioner.OutputWriters{}, atmosConfig, info, cfg.TerraformComponentType, sourceDir,
	)

	require.Error(t, err)
	assert.False(t, exists)
	assert.True(t, errors.Is(err, errUtils.ErrWorkdirProvision),
		"absolute metadata.component subpath must wrap ErrWorkdirProvision")
}

func TestSourceMisplacedUnderMetadata(t *testing.T) {
	tests := []struct {
		name    string
		section schema.AtmosSectionMapType
		want    bool
	}{
		{
			name:    "source nested under metadata is flagged",
			section: schema.AtmosSectionMapType{"metadata": map[string]any{"source": "github.com/org/repo//mod"}},
			want:    true,
		},
		{
			name:    "source map nested under metadata is flagged",
			section: schema.AtmosSectionMapType{"metadata": map[string]any{"source": map[string]any{"uri": "github.com/org/repo"}}},
			want:    true,
		},
		{
			name:    "top-level source is not flagged",
			section: schema.AtmosSectionMapType{"source": "github.com/org/repo//mod", "metadata": map[string]any{"component": "vpc"}},
			want:    false,
		},
		{
			name:    "empty-string source under metadata is treated as absent",
			section: schema.AtmosSectionMapType{"metadata": map[string]any{"source": ""}},
			want:    false,
		},
		{
			name:    "no metadata section",
			section: schema.AtmosSectionMapType{"vars": map[string]any{"x": 1}},
			want:    false,
		},
		{
			name:    "metadata without source",
			section: schema.AtmosSectionMapType{"metadata": map[string]any{"component": "vpc"}},
			want:    false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, sourceMisplacedUnderMetadata(tt.section))
		})
	}
}

// TestProvisionAndResolveComponentPath_TerraformWorkdirErrorKeepsCause verifies the rendered error
// of a failed workdir provisioning keeps the inner explanation and path and prints the sentinel
// text only once (errors.Join of a second sentinel used to duplicate it and drop the explanation).
func TestProvisionAndResolveComponentPath_TerraformWorkdirErrorKeepsCause(t *testing.T) {
	basePath := t.TempDir()
	atmosConfig := &schema.AtmosConfiguration{BasePath: basePath}
	missing := filepath.Join(basePath, "components", "terraform", "vpc")
	info := &schema.ConfigAndStacksInfo{
		FinalComponent: "vpc",
		Stack:          "dev",
		ComponentSection: map[string]any{
			"component":       "vpc",
			"atmos_component": "vpc",
			"atmos_stack":     "dev",
			"provision":       map[string]any{"workdir": map[string]any{"enabled": true}},
		},
	}

	_, _, err := ProvisionAndResolveComponentPath(
		context.Background(), provisioner.OutputWriters{}, atmosConfig, info,
		cfg.TerraformComponentType, missing,
	)

	require.ErrorIs(t, err, errUtils.ErrWorkdirProvision)
	rendered := errUtils.Format(err, errUtils.FormatterConfig{})
	assert.Contains(t, rendered, "local component path does not exist")
	assert.Equal(t, 1, strings.Count(rendered, errUtils.ErrWorkdirProvision.Error()),
		"the sentinel text must not be duplicated in %q", rendered)
}

// TestWrapWorkdirProvisionError verifies sentinel classification without duplicating the sentinel.
func TestWrapWorkdirProvisionError(t *testing.T) {
	cause := errors.New("disk full")
	tests := []struct {
		name         string
		err          error
		wantSame     bool
		wantContains string
	}{
		{name: "already classified is returned unchanged", err: errUtils.Build(errUtils.ErrWorkdirProvision).WithExplanation("boom").Err(), wantSame: true},
		{name: "unclassified is wrapped with its cause", err: cause, wantContains: "disk full"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := wrapWorkdirProvisionError(tt.err)
			require.ErrorIs(t, got, errUtils.ErrWorkdirProvision)
			if tt.wantSame {
				assert.Equal(t, tt.err, got)
				return
			}
			require.ErrorIs(t, got, tt.err)
			assert.Contains(t, got.Error(), tt.wantContains)
		})
	}
}

func TestDryRunDefersMissingPath(t *testing.T) {
	source := map[string]any{"source": map[string]any{"uri": "github.com/acme/mod"}}
	tests := []struct {
		name string
		info *schema.ConfigAndStacksInfo
		want bool
	}{
		{"dry run with a source component", &schema.ConfigAndStacksInfo{DryRun: true, ComponentSection: source}, true},
		{"dry run without a source", &schema.ConfigAndStacksInfo{DryRun: true, ComponentSection: map[string]any{}}, false},
		{"real run with a source component", &schema.ConfigAndStacksInfo{ComponentSection: source}, false},
		{"nil info", nil, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.want, DryRunDefersMissingPath(test.info))
		})
	}
}

func TestSharedSourceSelectsOverride(t *testing.T) {
	for _, kind := range []string{cfg.HelmComponentType, cfg.KubernetesComponentType} {
		for _, section := range []string{"metadata", "settings"} {
			base := t.TempDir()
			local, selected := filepath.Join(base, "local"), filepath.Join(base, "selected")
			for _, dir := range []string{local, selected} {
				require.NoError(t, os.Mkdir(dir, 0o755))
				require.NoError(t, os.WriteFile(filepath.Join(dir, "file"), []byte(dir), 0o600))
			}
			info := &schema.ConfigAndStacksInfo{Stack: "dev", FinalComponent: "demo", ComponentSection: map[string]any{
				"atmos_stack": "dev", "atmos_component": "demo", "source": "./library",
				section:     map[string]any{"working_directory": selected},
				"provision": map[string]any{"workdir": map[string]any{"enabled": false}},
			}}
			config := &schema.AtmosConfiguration{BasePath: base}
			path, exists, err := ProvisionAndResolveComponentPath(t.Context(), provisioner.OutputWriters{}, config, info, kind, local)
			require.NoError(t, err)
			require.True(t, exists)
			require.Equal(t, selected, path)

			info.BaseComponentPath = "demo"
			require.NoError(t, os.WriteFile(filepath.Join(selected, "demo"), []byte("ordinary file"), 0o600))
			for _, dry := range []bool{false, true} {
				info.DryRun = dry
				root, rootErr := resolveSourceTargetPath(config, info, kind)
				require.NoError(t, rootErr)
				require.Equal(t, selected, root)
				hook, ok, hookErr := BuildAndResolveWorkdirPath(config, info, kind)
				require.NoError(t, hookErr)
				require.True(t, ok)
				require.Equal(t, root, hook)
			}
			info.DryRun = false
			metadata, _ := info.ComponentSection["metadata"].(map[string]any)
			if metadata == nil {
				metadata = map[string]any{}
				info.ComponentSection["metadata"] = metadata
			}
			metadata["source_subdir"] = "module"
			module := filepath.Join(selected, "module")
			info.DryRun = true
			path, exists, err = ProvisionAndResolveComponentPath(t.Context(), provisioner.OutputWriters{}, config, info, kind, local)
			require.NoError(t, err)
			require.False(t, exists)
			require.Equal(t, module, path)
			info.DryRun = false
			_, _, err = ProvisionAndResolveComponentPath(t.Context(), provisioner.OutputWriters{}, config, info, kind, local)
			require.Error(t, err)
			require.NoError(t, os.Mkdir(module, 0o755))
			path, exists, err = ProvisionAndResolveComponentPath(t.Context(), provisioner.OutputWriters{}, config, info, kind, local)
			require.NoError(t, err)
			require.True(t, exists)
			require.Equal(t, module, path)
		}
	}
}
