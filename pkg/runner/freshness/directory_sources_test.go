package freshness

import (
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/bmatcuk/doublestar/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cloudposse/atmos/pkg/schema"
)

// uncachedGlobber resolves patterns with doublestar directly, bypassing the process-wide glob
// cache so a test can add a file and observe it on the next call.
type uncachedGlobber struct{}

func (uncachedGlobber) Glob(baseDir, pattern string) ([]string, error) {
	base, clean := doublestar.SplitPattern(filepath.ToSlash(filepath.Join(baseDir, pattern)))
	matches, err := doublestar.Glob(os.DirFS(base), clean)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		out = append(out, filepath.Join(base, m))
	}
	return out, nil
}

func writeTestFile(t *testing.T, elems ...string) {
	t.Helper()
	path := filepath.Join(elems...)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(path), 0o644))
}

func TestGlobAll_SourcesDropDirectoriesAndExpandBareDirectories(t *testing.T) {
	tests := []struct {
		name     string
		patterns []string
		want     [][]string // Paths relative to the base dir, as path segments.
	}{
		{
			name:     "dir/** covers nested files only",
			patterns: []string{"deployment/**"},
			want:     [][]string{{"deployment", "a.yaml"}, {"deployment", "sub", "b.yaml"}},
		},
		{
			name:     "bare dir expands recursively",
			patterns: []string{"deployment"},
			want:     [][]string{{"deployment", "a.yaml"}, {"deployment", "sub", "b.yaml"}},
		},
		{
			name:     "bare dir with trailing slash expands recursively",
			patterns: []string{"deployment/"},
			want:     [][]string{{"deployment", "a.yaml"}, {"deployment", "sub", "b.yaml"}},
		},
		{
			name:     "pattern matching a file and a directory keeps the file only",
			patterns: []string{"d*"},
			want:     [][]string{{"dockerfile"}},
		},
		{
			name:     "overlapping patterns are deduplicated",
			patterns: []string{"deployment", "deployment/**", "deployment/a.yaml"},
			want:     [][]string{{"deployment", "a.yaml"}, {"deployment", "sub", "b.yaml"}},
		},
		{
			name:     "empty directory yields no files",
			patterns: []string{"empty", "empty/**"},
			want:     nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			base := t.TempDir()
			writeTestFile(t, base, "deployment", "a.yaml")
			writeTestFile(t, base, "deployment", "sub", "b.yaml")
			writeTestFile(t, base, "dockerfile")
			require.NoError(t, os.MkdirAll(filepath.Join(base, "empty"), 0o755))

			got, err := globAll(NewGlobber(), base, tt.patterns)
			require.NoError(t, err)

			var want []string
			for _, segs := range tt.want {
				want = append(want, filepath.Join(append([]string{base}, segs...)...))
			}
			sort.Strings(got)
			sort.Strings(want)
			assert.Equal(t, want, got)
		})
	}
}

func TestChecker_DirectorySources_ChecksumLifecycle(t *testing.T) {
	for _, pattern := range []string{"deployment/**", "deployment", "deployment/"} {
		t.Run(pattern, func(t *testing.T) {
			base := t.TempDir()
			stateDir := t.TempDir()
			writeTestFile(t, base, "deployment", "a.yaml")
			c := NewChecker(WithGlobber(uncachedGlobber{}), WithStateStore(newFakeStateStore()))
			inputs := &schema.Inputs{Sources: []string{pattern}}
			when := checksumChangedCondition(t)

			facts, err := computeFor(c, when, inputs, nil, nil, base, stateDir, "scope", "step")
			require.NoError(t, err, "a directory match must not reach the hasher")
			assert.True(t, facts.ChecksumChanged, "first run is always changed")

			require.NoError(t, c.RecordSuccess(inputs, base, stateDir, "scope", "step"))
			facts, err = computeFor(c, when, inputs, nil, nil, base, stateDir, "scope", "step")
			require.NoError(t, err)
			assert.False(t, facts.ChecksumChanged, "unchanged after RecordSuccess")

			writeTestFile(t, base, "deployment", "nested", "new.yaml")
			facts, err = computeFor(c, when, inputs, nil, nil, base, stateDir, "scope", "step")
			require.NoError(t, err)
			assert.True(t, facts.ChecksumChanged, "a file added under the directory changes the checksum")
		})
	}
}

func TestChecker_DirectoryArtifactsStillCountAsExisting(t *testing.T) {
	base := t.TempDir()
	stateDir := t.TempDir()
	writeTestFile(t, base, "src.txt")
	require.NoError(t, os.MkdirAll(filepath.Join(base, "dist"), 0o755))
	c := NewChecker(WithGlobber(uncachedGlobber{}), WithStateStore(newFakeStateStore()))
	inputs := &schema.Inputs{Sources: []string{"src.txt"}}
	artifacts := &schema.Artifacts{Paths: []string{"dist"}}
	when := checksumChangedCondition(t)

	require.NoError(t, c.RecordSuccess(inputs, base, stateDir, "scope", "step"))
	facts, err := computeFor(c, when, inputs, artifacts, nil, base, stateDir, "scope", "step")
	require.NoError(t, err)
	assert.False(t, facts.ChecksumChanged, "an existing directory artifact counts as present")

	// Per-file artifact records skip the directory instead of failing to hash it.
	records := sourcesRecordsCondition(t)
	facts, err = computeFor(c, records, inputs, artifacts, nil, base, stateDir, "scope", "step")
	require.NoError(t, err)
	assert.Empty(t, facts.Artifacts)
	assert.Len(t, facts.Sources, 1)

	// A missing artifact directory still forces a rerun.
	missing := &schema.Artifacts{Paths: []string{"nope"}}
	facts, err = computeFor(c, when, inputs, missing, nil, base, stateDir, "scope", "step")
	require.NoError(t, err)
	assert.True(t, facts.ChecksumChanged)
}
