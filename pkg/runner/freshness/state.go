package freshness

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/cache"
	"github.com/cloudposse/atmos/pkg/filelock"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
)

// ArtifactLocksEnv names the environment variable that lists the artifact lock files a step holds
// while it runs. A nested Atmos run started by that step reads it and does not wait for a lock its
// own caller holds.
const ArtifactLocksEnv = "ATMOS_FRESHNESS_ARTIFACT_LOCKS"

// artifactLockDir is the directory under the state directory that holds the artifact lock files.
const artifactLockDir = "locks"

// stateDirMode is the permission mode used when creating the freshness state directory.
const stateDirMode = 0o755

// Record is the persisted state for one step's checksum-based freshness check.
type Record struct {
	SourcesHash string `json:"sources_hash"`
	// ArtifactsHash is the hash of the artifact files the step left behind when it succeeded. It
	// is empty when the step declared no artifacts or the record predates it. A step whose
	// artifacts no longer hash the same (another run, for example the same step for another
	// target, rewrote them) is not skipped.
	ArtifactsHash string `json:"artifacts_hash,omitempty"`
}

// StateStore persists/retrieves the last-recorded Record for a step, keyed by a caller-computed
// stable identity (see Checker.stateKey). Abstracted for testability -- the real implementation
// is one JSON file per key under stateDir, guarded by pkg/cache.FileLock on platforms where it
// provides real mutual exclusion. On Windows, pkg/cache.FileLock is explicitly best-effort (no
// native locking there); Save always writes to a uniquely-named temp file before the final
// rename, so concurrent writers never collide on the temp file itself regardless of platform,
// but a concurrent Save and Load can still transiently fail against each other on Windows if
// they land on the exact same instant -- callers already treat a Save/RecordSuccess failure as
// log-and-continue, not fatal, which is the correct posture for a best-effort cache.
type StateStore interface {
	Load(stateDir, key string) (Record, bool, error)
	Save(stateDir, key string, r Record) error
}

type fileStateStore struct{}

// NewStateStore returns the real, production StateStore.
func NewStateStore() StateStore {
	defer perf.Track(nil, "freshness.NewStateStore")()

	return fileStateStore{}
}

func (fileStateStore) Load(stateDir, key string) (Record, bool, error) {
	defer perf.Track(nil, "freshness.StateStore.Load")()

	// Nothing has ever been recorded yet -- avoid creating a lock file (which requires the
	// parent directory to already exist) for a directory that doesn't exist at all.
	if _, err := os.Stat(stateDir); os.IsNotExist(err) {
		return Record{}, false, nil
	}

	path, err := recordPath(stateDir, key)
	if err != nil {
		return Record{}, false, err
	}
	lock := cache.NewFileLock(path)

	var record Record
	found := false
	err = lock.WithRLock(func() error {
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			if os.IsNotExist(readErr) {
				return nil
			}
			return readErr
		}
		if unmarshalErr := json.Unmarshal(data, &record); unmarshalErr != nil {
			// A corrupted state file is a cache miss, never a hard failure -- the step
			// just reruns and overwrites it on success.
			//nolint:nilerr // intentional: corrupted state degrades to a cache miss, not an error.
			return nil
		}
		found = true
		return nil
	})
	if err != nil {
		return Record{}, false, err
	}
	return record, found, nil
}

func (fileStateStore) Save(stateDir, key string, r Record) error {
	defer perf.Track(nil, "freshness.StateStore.Save")()

	if err := os.MkdirAll(stateDir, stateDirMode); err != nil {
		return err
	}
	path, err := recordPath(stateDir, key)
	if err != nil {
		return err
	}
	lock := cache.NewFileLock(path)

	return lock.WithLock(func() error {
		data, err := json.Marshal(r)
		if err != nil {
			return err
		}
		// Remove any *.tmp leftover from a previous Save that was interrupted (e.g. a killed
		// process) before it could rename its temp file into place -- otherwise these accumulate
		// forever in stateDir. Safe to do here, inside this key's own lock: a temp file matching
		// this pattern can only be a stale leftover, never one a concurrent Save for the SAME key
		// is actively writing (that call would be blocked on this same lock). Best-effort --
		// removal failures never block the actual save.
		removeStaleTempFiles(stateDir, key)
		// A uniquely-named temp file (rather than a fixed "<path>.tmp") means concurrent
		// writers never collide on the temp file itself -- required on Windows, where
		// pkg/cache.FileLock provides no real mutual exclusion (see the StateStore doc
		// comment), so a fixed temp name would let two writers race on the same open handle.
		tmpFile, err := os.CreateTemp(stateDir, key+".*.tmp")
		if err != nil {
			return err
		}
		tmp := tmpFile.Name()
		_, writeErr := tmpFile.Write(data)
		closeErr := tmpFile.Close()
		if writeErr != nil {
			_ = os.Remove(tmp) //nolint:gosec // G703: path is from os.CreateTemp, not user input.
			return writeErr
		}
		if closeErr != nil {
			_ = os.Remove(tmp) //nolint:gosec // G703: path is from os.CreateTemp, not user input.
			return closeErr
		}
		if err := os.Rename(tmp, path); err != nil { //nolint:gosec // G703: path is from os.CreateTemp, not user input.
			_ = os.Remove(tmp) //nolint:gosec // G703: path is from os.CreateTemp, not user input.
			return err
		}
		return nil
	})
}

// recordPath joins stateDir and key into the record's JSON path, rejecting a key that could
// escape stateDir (absolute, containing a path separator, or a "." /".." traversal component) --
// Save also uses key as an os.CreateTemp pattern, where the same characters would be equally
// unsafe.
func recordPath(stateDir, key string) (string, error) {
	switch {
	case key == "":
		return "", fmt.Errorf("%w: state key must not be empty", errUtils.ErrPathTraversal)
	case filepath.IsAbs(key):
		return "", fmt.Errorf("%w: state key %q must not be an absolute path", errUtils.ErrPathTraversal, key)
	case strings.ContainsAny(key, `/\`):
		return "", fmt.Errorf("%w: state key %q must not contain a path separator", errUtils.ErrPathTraversal, key)
	case key == ".." || key == ".":
		return "", fmt.Errorf("%w: state key %q must not be a traversal component", errUtils.ErrPathTraversal, key)
	}
	return filepath.Join(stateDir, key+".json"), nil
}

// removeStaleTempFiles best-effort removes every leftover Save temp file for key in stateDir.
// Glob/Remove errors are ignored: this is opportunistic cleanup, never a save-blocking operation.
func removeStaleTempFiles(stateDir, key string) {
	matches, err := filepath.Glob(filepath.Join(stateDir, key+".*.tmp"))
	if err != nil {
		return
	}
	for _, m := range matches {
		_ = os.Remove(m)
	}
}

// ArtifactLock is the set of artifact locks a step holds from the start of its command until its
// success record is saved, so no other Atmos run writes the step's artifact paths in between and
// the record hashes the bytes this run produced.
type ArtifactLock struct {
	releases []func()
	held     []string
}

// LockArtifacts takes an exclusive lock for each `artifacts.paths` pattern in declared, keyed by
// the pattern's absolute form under id.BaseDir, waiting while another run holds one. Locks are
// taken in sorted order, so two runs that lock the same paths never deadlock. A lock listed in
// ArtifactLocksEnv is held by the run that started this one and is not taken again. A nested run
// waits only for a lock that sorts after every lock its parent runs hold; waiting for an earlier
// one could form a cycle with another run, so it fails with ErrFreshnessArtifactLockOrder
// instead. The locks are advisory: they order Atmos runs that declare the same artifact pattern,
// not other writers.
func LockArtifacts(ctx context.Context, declared StepDeclarations, id StepIdentity) (*ArtifactLock, error) {
	defer perf.Track(nil, "freshness.LockArtifacts")()

	lock := &ArtifactLock{held: inheritedArtifactLocks()}
	if declared.Artifacts == nil || len(declared.Artifacts.Paths) == 0 || id.StateDir == "" {
		return lock, nil
	}
	paths, err := artifactLockPaths(id.StateDir, id.BaseDir, declared.Artifacts.Paths)
	if err != nil {
		return nil, fmt.Errorf(errUtils.ErrWrapFormat, errUtils.ErrFreshnessArtifactLock, err)
	}
	if len(paths) == 0 {
		return lock, nil
	}
	if err := os.MkdirAll(filepath.Join(id.StateDir, artifactLockDir), stateDirMode); err != nil {
		return nil, fmt.Errorf(errUtils.ErrWrapFormat, errUtils.ErrFreshnessArtifactLock, err)
	}
	if err := lock.acquire(ctx, paths, id.StepName); err != nil {
		lock.Release()
		return nil, err
	}
	return lock, nil
}

// acquire takes each sorted lock path that the parent runs do not already hold. A path that sorts
// before the highest inherited lock is out of order (see acquireArtifactLock).
func (l *ArtifactLock) acquire(ctx context.Context, paths []string, stepName string) error {
	// The highest lock the parent runs hold. Every lock this run waits for must sort after it.
	inheritedMax := ""
	for _, path := range l.held {
		inheritedMax = max(inheritedMax, path)
	}
	for _, path := range paths {
		if slices.Contains(l.held, path) {
			continue
		}
		release, err := acquireArtifactLock(ctx, path, stepName, path < inheritedMax)
		if err != nil {
			return err
		}
		l.releases = append(l.releases, release)
		l.held = append(l.held, path)
	}
	return nil
}

// acquireArtifactLock takes the lock at path, waiting until ctx ends when another run holds it.
// With outOfOrder set, the parent runs already hold a lock that sorts after path, so a contended
// lock fails with ErrFreshnessArtifactLockOrder instead of waiting.
func acquireArtifactLock(ctx context.Context, path, stepName string, outOfOrder bool) (func(), error) {
	fileLock := filelock.New(path)
	release, acquired, err := fileLock.TryExclusive()
	if err != nil {
		return nil, fmt.Errorf(errUtils.ErrWrapFormat, errUtils.ErrFreshnessArtifactLock, err)
	}
	if acquired {
		return release, nil
	}
	if outOfOrder {
		return nil, errUtils.Build(errUtils.ErrFreshnessArtifactLockOrder).
			WithExplanationf("Step '%s' runs inside another Atmos step that holds artifact locks, and another run holds one of the artifact paths this step declares. Waiting could leave both runs blocked on each other.", stepName).
			WithHint("Run the nested command after the outer step finishes, or declare its artifact paths on the outer step.").
			WithContext("step", stepName).
			Err()
	}
	log.Info("Waiting for another run that writes the same artifacts", "step", stepName)
	release, err = fileLock.Exclusive(ctx)
	if err != nil {
		return nil, fmt.Errorf(errUtils.ErrWrapFormat, errUtils.ErrFreshnessArtifactLock, err)
	}
	return release, nil
}

// Env returns the ArtifactLocksEnv entry (KEY=VALUE) to pass to the step's process, or "" when no
// lock is held.
func (l *ArtifactLock) Env() string {
	defer perf.Track(nil, "freshness.ArtifactLock.Env")()

	if l == nil || len(l.held) == 0 {
		return ""
	}
	return ArtifactLocksEnv + "=" + strings.Join(l.held, string(os.PathListSeparator))
}

// Release releases the locks this run took, in reverse order. It is safe to call more than once
// and on a nil lock.
func (l *ArtifactLock) Release() {
	defer perf.Track(nil, "freshness.ArtifactLock.Release")()

	if l == nil {
		return
	}
	for i := len(l.releases) - 1; i >= 0; i-- {
		l.releases[i]()
	}
	l.releases = nil
}

// inheritedArtifactLocks returns the lock files listed in ArtifactLocksEnv. The variable is a handoff
// from a parent Atmos process to the nested runs of its step, not configuration, so it is read
// directly rather than bound through Viper.
func inheritedArtifactLocks() []string {
	value, ok := os.LookupEnv(ArtifactLocksEnv)
	if !ok || value == "" {
		return nil
	}
	return filepath.SplitList(value)
}

// artifactLockPaths returns the sorted, unique lock file paths for patterns resolved under baseDir.
// Each pattern is keyed by its absolute form, so a relative and an absolute base directory that
// name the same place share one lock. The lock files are absolute too: a nested run compares them
// with the ones its parent exported in ArtifactLocksEnv, and a relative state directory (from a
// relative base path) would name the same file differently in a run with another base path.
func artifactLockPaths(stateDir, baseDir string, patterns []string) ([]string, error) {
	lockDir, err := filepath.Abs(filepath.Join(stateDir, artifactLockDir))
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(patterns))
	for _, pattern := range patterns {
		pattern = strings.TrimSpace(pattern)
		if pattern == "" {
			continue
		}
		target := pattern
		if !filepath.IsAbs(target) {
			target = filepath.Join(baseDir, target)
		}
		target, err = filepath.Abs(target)
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256([]byte(filepath.ToSlash(target)))
		paths = append(paths, filepath.Join(lockDir, hex.EncodeToString(sum[:])+".lock"))
	}
	slices.Sort(paths)
	return slices.Compact(paths), nil
}
