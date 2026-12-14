package freshness

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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

func TestLockArtifacts(t *testing.T) {
	dir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	declared := StepDeclarations{Artifacts: &schema.Artifacts{Paths: []string{"out.txt", "./out.txt", "dist/**"}}}
	id := StepIdentity{BaseDir: dir, StateDir: stateDir, StepName: "build"}

	lock, err := LockArtifacts(t.Context(), declared, id)
	require.NoError(t, err)
	paths := artifactLockPaths(stateDir, dir, declared.Artifacts.Paths)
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

	t.Run("no artifact paths take no lock", func(t *testing.T) {
		none, err := LockArtifacts(t.Context(), StepDeclarations{Inputs: &schema.Inputs{Sources: []string{"a"}}}, id)
		require.NoError(t, err)
		assert.Empty(t, none.Env())
		var nilLock *ArtifactLock
		assert.Empty(t, nilLock.Env())
		nilLock.Release()
	})
}
