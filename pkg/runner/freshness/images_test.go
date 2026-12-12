package freshness

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/schema"
)

// fakeProber records its calls and answers from a fixed existence map.
type fakeProber struct {
	exists map[string]bool
	err    error
	calls  []string
	envs   []map[string]string
}

func (f *fakeProber) probe(_ context.Context, image string, env map[string]string) (bool, error) {
	f.calls = append(f.calls, image)
	f.envs = append(f.envs, env)
	if f.err != nil {
		return false, f.err
	}
	return f.exists[image], nil
}

func imageChecker(store *fakeStateStore, p *fakeProber) *Checker {
	return NewChecker(WithGlobber(fakeGlobber{}), WithStateStore(store), WithImageProber(p.probe))
}

func computeImages(t *testing.T, c *Checker, images []string, env map[string]string) (Facts, error) {
	t.Helper()
	declared := StepDeclarations{Artifacts: &schema.Artifacts{Images: images}}
	dir := t.TempDir()
	return c.Compute(checksumChangedCondition(t), declared, StepIdentity{BaseDir: dir, StateDir: dir, Scope: "wf", StepName: "build", Env: env})
}

func TestCompute_ImagesWithoutInputsIsExistenceOnly(t *testing.T) {
	tests := []struct {
		name        string
		exists      map[string]bool
		wantChanged bool
	}{
		{"all images exist skips with no state record", map[string]bool{"r/a:1": true, "r/b:1": true}, false},
		{"one image missing runs", map[string]bool{"r/a:1": true}, true},
		{"all images missing runs", map[string]bool{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := newFakeStateStore()
			p := &fakeProber{exists: tt.exists}
			facts, err := computeImages(t, imageChecker(store, p), []string{"r/a:1", "r/b:1"}, nil)
			require.NoError(t, err)
			assert.Equal(t, tt.wantChanged, facts.ChecksumChanged)
			assert.Empty(t, store.records, "existence-only mode must not write state")
		})
	}
}

// failingStore fails the test if the state record is ever consulted.
type failingStore struct{ t *testing.T }

func (f failingStore) Load(_, _ string) (Record, bool, error) {
	f.t.Helper()
	f.t.Error("state store must not be consulted in existence-only mode")
	return Record{}, false, nil
}

func (f failingStore) Save(_, _ string, _ Record) error { return nil }

func TestCompute_ImagesExistenceOnlyDoesNotLookUpRecord(t *testing.T) {
	p := &fakeProber{exists: map[string]bool{"r/a:1": true}}
	c := NewChecker(WithGlobber(fakeGlobber{}), WithStateStore(failingStore{t}), WithImageProber(p.probe))
	facts, err := computeImages(t, c, []string{"r/a:1"}, nil)
	require.NoError(t, err)
	assert.False(t, facts.ChecksumChanged)
}

func TestCompute_ImagesWithInputsKeepRecordBehavior(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "main.go")
	require.NoError(t, os.WriteFile(src, []byte("package main"), 0o644))
	glob := fakeGlobber{matches: map[string][]string{"*.go": {src}}}
	inputs := &schema.Inputs{Sources: []string{"*.go"}}
	declared := StepDeclarations{Inputs: inputs, Artifacts: &schema.Artifacts{Images: []string{"r/a:1"}}}
	id := StepIdentity{BaseDir: dir, StateDir: dir, Scope: "wf", StepName: "build"}

	tests := []struct {
		name        string
		record      bool
		exists      bool
		wantChanged bool
	}{
		{"images exist but no record runs", false, true, true},
		{"record matches and image exists skips", true, true, false},
		{"record matches but image missing runs", true, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := &fakeProber{exists: map[string]bool{"r/a:1": tt.exists}}
			c := NewChecker(WithGlobber(glob), WithStateStore(newFakeStateStore()), WithImageProber(p.probe))
			if tt.record {
				require.NoError(t, c.RecordSuccess(inputs, dir, dir, "wf", "build"))
			}
			facts, err := c.Compute(checksumChangedCondition(t), declared, id)
			require.NoError(t, err)
			assert.Equal(t, tt.wantChanged, facts.ChecksumChanged)
		})
	}
}

func TestCompute_ImageProberErrorAborts(t *testing.T) {
	boom := errors.New("registry unreachable")
	p := &fakeProber{err: boom}
	_, err := computeImages(t, imageChecker(newFakeStateStore(), p), []string{"r/a:1"}, nil)
	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrOCIRegistry)
	assert.ErrorIs(t, err, boom)
	assert.Contains(t, err.Error(), "r/a:1")
}

func TestCompute_EmptyImageEntryErrors(t *testing.T) {
	for _, entry := range []string{"", "   "} {
		p := &fakeProber{exists: map[string]bool{}}
		_, err := computeImages(t, imageChecker(newFakeStateStore(), p), []string{entry}, nil)
		require.ErrorIs(t, err, errUtils.ErrOCIRegistry)
		assert.Empty(t, p.calls, "an empty entry must not reach the prober")
	}
}

func TestCompute_ImageIsTrimmedAndEnvReachesProber(t *testing.T) {
	p := &fakeProber{exists: map[string]bool{"r/a:1": true}}
	env := map[string]string{"DOCKER_CONFIG": "/cfg"}
	_, err := computeImages(t, imageChecker(newFakeStateStore(), p), []string{"  r/a:1 "}, env)
	require.NoError(t, err)
	require.Equal(t, []string{"r/a:1"}, p.calls)
	assert.Equal(t, env, p.envs[0])

	// Negative path: no env supplied means the prober sees nil, not stale data.
	p2 := &fakeProber{exists: map[string]bool{"r/a:1": true}}
	_, err = computeImages(t, imageChecker(newFakeStateStore(), p2), []string{"r/a:1"}, nil)
	require.NoError(t, err)
	assert.Nil(t, p2.envs[0])
}

func TestCompute_ProberNotCalledWithoutImagesOrWithoutNeed(t *testing.T) {
	p := &fakeProber{}
	c := imageChecker(newFakeStateStore(), p)
	dir := t.TempDir()
	id := StepIdentity{BaseDir: dir, StateDir: dir, Scope: "wf", StepName: "build"}

	// Paths only: no images declared.
	declared := StepDeclarations{Artifacts: &schema.Artifacts{Paths: []string{"bin/app"}}}
	_, err := c.Compute(checksumChangedCondition(t), declared, id)
	require.NoError(t, err)
	assert.Empty(t, p.calls)

	// Images declared but the effective when: references no freshness artifact fact.
	cond, err := schema.NewCondition("!cel true")
	require.NoError(t, err)
	declared = StepDeclarations{Artifacts: &schema.Artifacts{Images: []string{"r/a:1"}}}
	_, err = c.Compute(cond, declared, id)
	require.NoError(t, err)
	assert.Empty(t, p.calls)

	// Positive counterpart: the same declaration with checksum referenced does probe.
	_, err = c.Compute(checksumChangedCondition(t), declared, id)
	require.NoError(t, err)
	assert.Equal(t, []string{"r/a:1"}, p.calls)
}

func TestCompute_PathsOnlyBehaviorUnchangedByImageSupport(t *testing.T) {
	dir := t.TempDir()
	artifact := filepath.Join(dir, "app")
	require.NoError(t, os.WriteFile(artifact, []byte("x"), 0o644))
	p := &fakeProber{}
	c := NewChecker(WithGlobber(fakeGlobber{matches: map[string][]string{"app": {artifact}}}), WithStateStore(newFakeStateStore()), WithImageProber(p.probe))
	declared := StepDeclarations{Artifacts: &schema.Artifacts{Paths: []string{"app"}}}
	id := StepIdentity{BaseDir: dir, StateDir: dir, Scope: "wf", StepName: "build"}
	// No record: paths-only steps still need one to be considered unchanged.
	facts, err := c.Compute(checksumChangedCondition(t), declared, id)
	require.NoError(t, err)
	assert.True(t, facts.ChecksumChanged)
	require.NoError(t, c.RecordSuccess(nil, dir, dir, "wf", "build"))
	facts, err = c.Compute(checksumChangedCondition(t), declared, id)
	require.NoError(t, err)
	assert.False(t, facts.ChecksumChanged)
}

func TestCompute_ImagesAndPathsBothRequired(t *testing.T) {
	// Paths missing forces a run even when the image exists, and vice versa.
	p := &fakeProber{exists: map[string]bool{"r/a:1": true}}
	c := NewChecker(WithGlobber(fakeGlobber{}), WithStateStore(newFakeStateStore()), WithImageProber(p.probe))
	declared := StepDeclarations{Artifacts: &schema.Artifacts{Paths: []string{"missing"}, Images: []string{"r/a:1"}}}
	dir := t.TempDir()
	facts, err := c.Compute(checksumChangedCondition(t), declared, StepIdentity{BaseDir: dir, StateDir: dir, Scope: "wf", StepName: "build"})
	require.NoError(t, err)
	assert.True(t, facts.ChecksumChanged)
}

func TestCompute_ImageMissingMakesTimestampChanged(t *testing.T) {
	for _, exists := range []bool{false, true} {
		p := &fakeProber{exists: map[string]bool{"r/a:1": exists}}
		c := imageChecker(newFakeStateStore(), p)
		dir := t.TempDir()
		declared := StepDeclarations{Artifacts: &schema.Artifacts{Images: []string{"r/a:1"}}}
		facts, err := c.Compute(timestampChangedCondition(t), declared, StepIdentity{BaseDir: dir, StateDir: dir})
		require.NoError(t, err)
		assert.Equal(t, !exists, facts.TimestampChanged)
	}
}

// ctxProber records the context each probe receives.
type ctxProber struct {
	deadlines []time.Time
	errs      []error
}

func (p *ctxProber) probe(ctx context.Context, _ string, _ map[string]string) (bool, error) {
	deadline, _ := ctx.Deadline()
	p.deadlines = append(p.deadlines, deadline)
	p.errs = append(p.errs, ctx.Err())
	if err := ctx.Err(); err != nil {
		return false, err
	}
	return true, nil
}

func computeImagesWithContext(ctx context.Context, t *testing.T, p *ctxProber) error {
	t.Helper()
	c := NewChecker(WithGlobber(fakeGlobber{}), WithStateStore(newFakeStateStore()), WithImageProber(p.probe))
	declared := StepDeclarations{Artifacts: &schema.Artifacts{Images: []string{"registry.example.com/app:1"}}}
	dir := t.TempDir()
	id := StepIdentity{BaseDir: dir, StateDir: dir, Scope: "wf", StepName: "build"}
	if ctx == nil {
		_, err := c.Compute(checksumChangedCondition(t), declared, id)
		return err
	}
	_, err := c.ComputeWithContext(ctx, checksumChangedCondition(t), declared, id)
	return err
}

// A caller deadline shorter than the registry cap bounds the image probes.
func TestComputeWithContext_ShorterDeadlineBoundsImageProbe(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	p := &ctxProber{}

	require.NoError(t, computeImagesWithContext(ctx, t, p))

	require.Len(t, p.deadlines, 1)
	assert.WithinDuration(t, time.Now().Add(time.Second), p.deadlines[0], 2*time.Second)
}

// Without a caller deadline, and through Compute, the probes keep the registry cap.
func TestComputeWithContext_KeepsRegistryCapWithoutShorterDeadline(t *testing.T) {
	longer, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	for name, ctx := range map[string]context.Context{"Compute": nil, "background": context.Background(), "longer deadline": longer} {
		t.Run(name, func(t *testing.T) {
			p := &ctxProber{}

			require.NoError(t, computeImagesWithContext(ctx, t, p))

			require.Len(t, p.deadlines, 1)
			assert.WithinDuration(t, time.Now().Add(imageProbeTimeout), p.deadlines[0], 5*time.Second)
		})
	}
}

// A cancelled caller context ends the probe with a registry error, never a "does not exist".
func TestComputeWithContext_CancelledContextFailsProbe(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	p := &ctxProber{}

	err := computeImagesWithContext(ctx, t, p)

	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrOCIRegistry)
	assert.ErrorIs(t, err, context.Canceled)
}

// A probe that ignores its context, as a stalled credential helper does, cannot hold Compute
// past the caller's deadline. The answer is a registry error, never a "does not exist".
func TestComputeWithContext_DeadlineEndsProbeThatIgnoresContext(t *testing.T) {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	stalled := func(context.Context, string, map[string]string) (bool, error) {
		<-release
		return false, nil
	}
	c := NewChecker(WithGlobber(fakeGlobber{}), WithStateStore(newFakeStateStore()), WithImageProber(stalled))
	declared := StepDeclarations{Artifacts: &schema.Artifacts{Images: []string{"registry.example.com/app:1"}}}
	dir := t.TempDir()
	id := StepIdentity{BaseDir: dir, StateDir: dir, Scope: "wf", StepName: "build"}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err := c.ComputeWithContext(ctx, checksumChangedCondition(t), declared, id)

	require.Error(t, err)
	assert.ErrorIs(t, err, errUtils.ErrOCIRegistry)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Less(t, time.Since(start), 10*time.Second)
}

// A probe that answers before the deadline keeps its own answer, including "does not exist".
func TestComputeWithContext_ProbeAnswerWinsBeforeDeadline(t *testing.T) {
	missing := func(context.Context, string, map[string]string) (bool, error) { return false, nil }
	c := NewChecker(WithGlobber(fakeGlobber{}), WithStateStore(newFakeStateStore()), WithImageProber(missing))
	declared := StepDeclarations{Artifacts: &schema.Artifacts{Images: []string{"registry.example.com/app:1"}}}
	dir := t.TempDir()
	id := StepIdentity{BaseDir: dir, StateDir: dir, Scope: "wf", StepName: "build"}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	facts, err := c.ComputeWithContext(ctx, checksumChangedCondition(t), declared, id)

	require.NoError(t, err)
	assert.True(t, facts.ChecksumChanged)
}
