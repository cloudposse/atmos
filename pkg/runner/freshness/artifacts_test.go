package freshness

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

// writeArtifact writes content to dir/name, creating parent directories.
func writeArtifact(t *testing.T, dir, name, content string) {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(name))
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
}

func TestCompute_DirectoryArtifactTracksItsFiles(t *testing.T) {
	dir := t.TempDir()
	writeArtifact(t, dir, "main.go", "package main")
	writeArtifact(t, dir, "dist/a.txt", "one")
	writeArtifact(t, dir, "dist/nested/b.txt", "two")
	c := NewChecker()
	declared := StepDeclarations{
		Inputs:    &schema.Inputs{Sources: []string{"main.go"}},
		Artifacts: &schema.Artifacts{Paths: []string{"dist"}},
	}
	id := StepIdentity{BaseDir: dir, StateDir: filepath.Join(dir, "state"), Scope: "wf", StepName: "build"}
	require.NoError(t, c.RecordStepSuccess(declared, id))

	facts, err := c.Compute(checksumChangedCondition(t), declared, id)
	require.NoError(t, err)
	assert.False(t, facts.ChecksumChanged, "the directory still holds the files the step produced")

	writeArtifact(t, dir, "dist/nested/b.txt", "rewritten")
	facts, err = c.Compute(checksumChangedCondition(t), declared, id)
	require.NoError(t, err)
	assert.True(t, facts.ChecksumChanged, "an edited file under the directory changes the digest")

	require.NoError(t, os.RemoveAll(filepath.Join(dir, "dist")))
	facts, err = c.Compute(checksumChangedCondition(t), declared, id)
	require.NoError(t, err)
	assert.True(t, facts.ChecksumChanged, "a missing directory is a missing artifact")
}

func TestArtifactsHash_FileMatchedTwiceHashesOnce(t *testing.T) {
	dir := t.TempDir()
	writeArtifact(t, dir, "dist/a.txt", "one")
	c := NewChecker()
	direct, err := c.artifactsHash([]string{filepath.Join(dir, "dist")})
	require.NoError(t, err)
	both, err := c.artifactsHash([]string{filepath.Join(dir, "dist", "a.txt"), filepath.Join(dir, "dist")})
	require.NoError(t, err)
	assert.Equal(t, direct, both)
}

func TestArtifactsHash_DirectoryLinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creating symbolic links needs extra privileges on Windows")
	}
	dir := t.TempDir()
	writeArtifact(t, dir, "dist/a.txt", "one")
	c := NewChecker()
	want, err := c.artifactsHash([]string{filepath.Join(dir, "dist")})
	require.NoError(t, err)

	require.NoError(t, os.Symlink(filepath.Join(dir, "gone"), filepath.Join(dir, "dist", "dangling")))
	got, err := c.artifactsHash([]string{filepath.Join(dir, "dist")})
	require.NoError(t, err, "a dangling link is not content the step produced")
	assert.Equal(t, want, got)

	loop := filepath.Join(dir, "dist", "loop")
	require.NoError(t, os.Symlink(loop, loop))
	_, err = c.artifactsHash([]string{filepath.Join(dir, "dist")})
	require.ErrorIs(t, err, errUtils.ErrFreshnessArtifactInspect, "an entry that cannot be inspected fails the digest instead of being left out")
}

func TestCompute_ImagesWithLocalPathsCompareTheLocalDigest(t *testing.T) {
	dir := t.TempDir()
	writeArtifact(t, dir, "dist/a.txt", "one")
	p := &fakeProber{exists: map[string]bool{"r/a:1": true}}
	c := NewChecker(WithImageProber(p.probe))
	declared := StepDeclarations{Artifacts: &schema.Artifacts{Paths: []string{"dist/a.txt"}, Images: []string{"r/a:1"}}}
	id := StepIdentity{BaseDir: dir, StateDir: filepath.Join(dir, "state"), Scope: "wf", StepName: "build"}

	facts, err := c.Compute(checksumChangedCondition(t), declared, id)
	require.NoError(t, err)
	assert.False(t, facts.ChecksumChanged, "without a record, existence decides, as on a fresh CI runner")

	require.NoError(t, c.RecordStepSuccess(declared, id))
	facts, err = c.Compute(checksumChangedCondition(t), declared, id)
	require.NoError(t, err)
	assert.False(t, facts.ChecksumChanged, "the local file is the one the recorded run produced")

	writeArtifact(t, dir, "dist/a.txt", "rewritten")
	facts, err = c.Compute(checksumChangedCondition(t), declared, id)
	require.NoError(t, err)
	assert.True(t, facts.ChecksumChanged, "a rewritten local artifact runs the step even though the image exists")

	p.exists["r/a:1"] = false
	require.NoError(t, c.RecordStepSuccess(declared, id))
	facts, err = c.Compute(checksumChangedCondition(t), declared, id)
	require.NoError(t, err)
	assert.True(t, facts.ChecksumChanged, "a missing image still runs the step")
}

// lockPathsFor returns the lock file paths for patterns under baseDir.
func lockPathsFor(t *testing.T, stateDir, baseDir string, patterns ...string) []string {
	t.Helper()
	paths, err := artifactLockPaths(stateDir, baseDir, patterns)
	require.NoError(t, err)
	return paths
}

func TestLockArtifacts(t *testing.T) {
	// A test run inside an Atmos step would otherwise inherit that step's locks.
	t.Setenv(ArtifactLocksEnv, "")
	dir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	declared := StepDeclarations{Artifacts: &schema.Artifacts{Paths: []string{"out.txt", "./out.txt", "dist/**"}}}
	id := StepIdentity{BaseDir: dir, StateDir: stateDir, StepName: "build"}

	lock, err := LockArtifacts(t.Context(), declared, id)
	require.NoError(t, err)
	paths := lockPathsFor(t, stateDir, dir, declared.Artifacts.Paths...)
	require.Len(t, paths, 2, "two spellings of one path share a lock")
	assert.Equal(t, ArtifactLocksEnv+"="+paths[0]+string(os.PathListSeparator)+paths[1], lock.Env())

	t.Run("a held lock blocks another run until it is released", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		_, err := LockArtifacts(ctx, declared, id)
		require.Error(t, err, "the lock is held, and the waiting run gives up when its context ends")
	})

	t.Run("a nested run skips the locks its caller holds", func(t *testing.T) {
		t.Setenv(ArtifactLocksEnv, paths[0]+string(os.PathListSeparator)+paths[1])
		nested, err := LockArtifacts(t.Context(), declared, id)
		require.NoError(t, err)
		assert.Empty(t, nested.releases, "no lock is taken twice")
		nested.Release()
	})

	lock.Release()
	lock.Release()
	again, err := LockArtifacts(t.Context(), declared, id)
	require.NoError(t, err, "released locks can be taken again")
	again.Release()

	t.Run("a relative and an absolute base directory share one lock", func(t *testing.T) {
		resolved, err := filepath.EvalSymlinks(dir)
		require.NoError(t, err)
		t.Chdir(resolved)
		assert.Equal(t, lockPathsFor(t, stateDir, resolved, "out.txt"), lockPathsFor(t, stateDir, ".", "out.txt"))
		assert.NotEqual(t, lockPathsFor(t, stateDir, resolved, "out.txt"), lockPathsFor(t, stateDir, ".", "other.txt"))
	})

	t.Run("a relative and an absolute state directory name one absolute lock file", func(t *testing.T) {
		resolved, err := filepath.EvalSymlinks(dir)
		require.NoError(t, err)
		t.Chdir(resolved)
		relative := lockPathsFor(t, "state", ".", "out.txt")
		absolute := lockPathsFor(t, filepath.Join(resolved, "state"), resolved, "out.txt")
		require.Len(t, relative, 1)
		assert.True(t, filepath.IsAbs(relative[0]), "the exported lock file is absolute: %s", relative[0])
		assert.Equal(t, absolute, relative, "a nested run with another base path recognizes the inherited lock")
	})

	t.Run("no artifact paths take no lock", func(t *testing.T) {
		none, err := LockArtifacts(t.Context(), StepDeclarations{Inputs: &schema.Inputs{Sources: []string{"a"}}}, id)
		require.NoError(t, err)
		assert.Empty(t, none.Env())
		var nilLock *ArtifactLock
		assert.Empty(t, nilLock.Env())
		nilLock.Release()
	})
}

func TestLockArtifactsOrderAcrossNestedRuns(t *testing.T) {
	t.Setenv(ArtifactLocksEnv, "")
	dir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	id := StepIdentity{BaseDir: dir, StateDir: stateDir, StepName: "nested"}
	// Name the two artifacts by the order of their lock paths.
	low, high := "a.txt", "b.txt"
	lowPath, highPath := lockPathsFor(t, stateDir, dir, low)[0], lockPathsFor(t, stateDir, dir, high)[0]
	if highPath < lowPath {
		low, high = high, low
		lowPath, highPath = highPath, lowPath
	}
	only := func(pattern string) StepDeclarations {
		return StepDeclarations{Artifacts: &schema.Artifacts{Paths: []string{pattern}}}
	}

	t.Run("a nested run fails instead of waiting for a lock that sorts before an inherited one", func(t *testing.T) {
		other, err := LockArtifacts(t.Context(), only(low), id)
		require.NoError(t, err)
		defer other.Release()

		t.Setenv(ArtifactLocksEnv, highPath)
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		_, err = LockArtifacts(ctx, only(low), id)
		require.ErrorIs(t, err, errUtils.ErrFreshnessArtifactLockOrder)
		require.NoError(t, ctx.Err(), "the run fails at once rather than waiting")
	})

	t.Run("a nested run waits for a lock that sorts after every inherited one", func(t *testing.T) {
		other, err := LockArtifacts(t.Context(), only(high), id)
		require.NoError(t, err)
		defer other.Release()

		t.Setenv(ArtifactLocksEnv, lowPath)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		_, err = LockArtifacts(ctx, only(high), id)
		require.ErrorIs(t, err, errUtils.ErrFreshnessArtifactLock)
		assert.NotErrorIs(t, err, errUtils.ErrFreshnessArtifactLockOrder, "the wait is in order, so it ends only with the context")
	})

	t.Run("an uncontended lock is taken even out of order", func(t *testing.T) {
		t.Setenv(ArtifactLocksEnv, highPath)
		lock, err := LockArtifacts(t.Context(), only(low), id)
		require.NoError(t, err)
		lock.Release()
	})
}
