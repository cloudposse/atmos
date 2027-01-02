package freshness

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"time"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/condition"
	"github.com/cloudposse/atmos/pkg/hashfile"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

// StateDir returns the project-relative directory where freshness state (recorded sources
// hashes for checksum.changed) persists, rooted under the project's own base path rather than
// an XDG user-cache directory specifically so it composes with the existing CI-cache feature:
// a user can add this same directory to ci.cache.includes: and freshness state survives across
// CI runs the same way `.terraform/` would.
func StateDir(basePath string) string {
	defer perf.Track(nil, "freshness.StateDir")()

	return filepath.Join(basePath, ".atmos", "cache", "freshness")
}

// Facts carries the freshness facts computed for one step evaluation, merged into the caller's
// schema.ConditionContext before evaluating `when:` (see pkg/condition's ChecksumChanged/
// TimestampChanged/PreconditionsSuccess/Sources/Artifacts fields).
type Facts struct {
	ChecksumChanged      bool
	TimestampChanged     bool
	PreconditionsSuccess bool
	// Sources/Artifacts are structured per-file records, populated only when a step's `when:`
	// actually references the bare `sources`/`artifacts` identifiers (see Compute) -- building
	// per-file mtime/checksum data is wasted work for the common case where only the
	// checksum.changed/timestamp.changed convenience facts are used.
	Sources   []condition.FileFact
	Artifacts []condition.FileFact
}

// LookupTool resolves one preconditions.tools entry, mirroring exec.LookPath's signature.
// Abstracted for testability; the default is exec.LookPath directly -- no shell involved, so
// there's no which-vs-where cross-platform mismatch to work around.
type LookupTool func(name string) (string, error)

// Checker computes freshness Facts for a step's schema.Inputs/Artifacts/Preconditions and
// persists checksum state across runs. Constructed via NewChecker with Options (>2-3 logical
// dependencies), defaulting to real production implementations.
type Checker struct {
	globber Globber
	hasher  func([]string) (string, error)
	store   StateStore
	lookup  LookupTool
	// imageProber answers artifacts.images existence checks (see images.go).
	imageProber ImageProber
}

// Option configures a Checker.
type Option func(*Checker)

// WithGlobber overrides the Globber (default: NewGlobber(), wrapping pkg/filesystem).
func WithGlobber(g Globber) Option {
	defer perf.Track(nil, "freshness.WithGlobber")()

	return func(c *Checker) { c.globber = g }
}

// WithHasher overrides the content hasher (default: pkg/hashfile.HashFiles).
func WithHasher(h func([]string) (string, error)) Option {
	defer perf.Track(nil, "freshness.WithHasher")()

	return func(c *Checker) { c.hasher = h }
}

// WithStateStore overrides the StateStore (default: NewStateStore(), one JSON file per key).
func WithStateStore(s StateStore) Option {
	defer perf.Track(nil, "freshness.WithStateStore")()

	return func(c *Checker) { c.store = s }
}

// WithLookupTool overrides the LookupTool (default: exec.LookPath).
func WithLookupTool(l LookupTool) Option {
	defer perf.Track(nil, "freshness.WithLookupTool")()

	return func(c *Checker) { c.lookup = l }
}

// NewChecker constructs a Checker with real production defaults, overridable via Option.
func NewChecker(opts ...Option) *Checker {
	defer perf.Track(nil, "freshness.NewChecker")()

	c := &Checker{
		globber:     NewGlobber(),
		hasher:      hashfile.HashFiles,
		store:       NewStateStore(),
		lookup:      exec.LookPath,
		imageProber: defaultImageProber,
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// Implicit `when:` defaults synthesized when a step declares Inputs/Artifacts/Preconditions but no
// explicit `when:`. Checksum.changed already means "needs to run" (positive polarity), but
// preconditions.success means the opposite: the preconditions already hold, i.e. skip -- so the
// run-signal is its negation. See schema.Preconditions's doc comment for why.
var (
	implicitChecksumChanged                     = schema.MustCondition("!cel checksum.changed")
	implicitPreconditionsUnmet                  = schema.MustCondition("!cel !preconditions.success")
	implicitChecksumChangedOrPreconditionsUnmet = schema.MustCondition("!cel checksum.changed || !preconditions.success")
)

// StepDeclarations groups a step's three freshness-related declarations (Inputs/Artifacts/
// Preconditions are deliberate siblings, not one nested inside another -- see their own doc
// comments in pkg/schema/task.go for why). Grouped into one struct so EffectiveWhen/Compute stay
// within the project's per-function argument limit, and so callers build the group once and pass
// it to both.
type StepDeclarations struct {
	Inputs        *schema.Inputs
	Artifacts     *schema.Artifacts
	Preconditions *schema.Preconditions
}

// StepIdentity groups the location/identity parameters needed to compute and persist freshness
// state for one step.
type StepIdentity struct {
	BaseDir  string
	StateDir string
	Scope    string
	StepName string
	// Env is the step's resolved environment. It locates the registry credentials
	// (DOCKER_CONFIG) used to check artifacts.images, so the check authenticates the same way
	// the step's own build or push would. Nil means the process environment.
	Env map[string]string
}

// EffectiveWhen returns when, or an implicit condition synthesized from which of
// declared.Inputs/Artifacts/Preconditions are present, if when is unset (zero) -- so declaring
// `inputs:`/`artifacts:`/`preconditions:` alone (no explicit `when:`) is enough to skip a step
// whose work is already done, matching go-task's zero-boilerplate default.
func EffectiveWhen(when schema.Condition, declared StepDeclarations) schema.Condition {
	defer perf.Track(nil, "freshness.EffectiveWhen")()

	if !when.IsZero() {
		return when
	}
	hasFreshness := declared.Inputs != nil || declared.Artifacts != nil
	hasPreconditions := declared.Preconditions != nil
	switch {
	case hasFreshness && hasPreconditions:
		return implicitChecksumChangedOrPreconditionsUnmet
	case hasFreshness:
		return implicitChecksumChanged
	case hasPreconditions:
		return implicitPreconditionsUnmet
	default:
		return when
	}
}

// freshnessFactIdentifiers lists every CEL identifier a freshness Checker can populate (see
// pkg/condition's Context.ChecksumChanged/TimestampChanged/PreconditionsSuccess/Sources/Artifacts
// fields and pkg/condition/cel.go's matching declarations).
var freshnessFactIdentifiers = []string{"checksum", "timestamp", "preconditions", "sources", "artifacts"}

// MentionsAnyFreshnessFact reports whether when references any freshness-derived CEL identifier.
// Callers that need a cheap "might this step run" answer without a freshness.Checker on hand yet
// (facts would all read as their Go zero value, i.e. always "unchanged" -- wrong even for a
// step's very first-ever run) should treat a true result as "assume runnable" and defer the real
// decision to wherever Compute's actual facts get evaluated, rather than evaluating when here
// against an empty Context.
func MentionsAnyFreshnessFact(when schema.Condition) bool {
	defer perf.Track(nil, "freshness.MentionsAnyFreshnessFact")()

	for _, ident := range freshnessFactIdentifiers {
		if when.MentionsCELIdentifier(ident) {
			return true
		}
	}
	return false
}

// MayRunBeforeFacts reports whether when can be true in ctx before the step's freshness facts are
// computed. The facts are treated as unknown, so the answer is false only when when is false
// whatever they turn out to be, such as `status == "failure" && checksum.changed` on the success
// path.
func MayRunBeforeFacts(when schema.Condition, ctx *schema.ConditionContext) (bool, error) {
	defer perf.Track(nil, "freshness.MayRunBeforeFacts")()

	return when.MayHoldWithUnknownsE(*ctx, freshnessFactIdentifiers...)
}

// RenderTiming says when a step's freshness declarations render relative to its `when:` check.
type RenderTiming int

const (
	// RenderNever means the step declares no inputs, artifacts, or preconditions.
	RenderNever RenderTiming = iota
	// RenderBeforeWhen means the condition reads freshness facts, so the declarations render and the
	// facts are computed before the condition is evaluated.
	RenderBeforeWhen
	// RenderAfterWhen means the condition decides without freshness facts. It is evaluated first,
	// so a step it skips never renders its environment or patterns; a step that runs renders its
	// declarations afterwards, so its rendered inputs record the sources checksum once it succeeds.
	RenderAfterWhen
)

// PlanRender returns when a step's freshness declarations render, given the step's effective
// condition (see EffectiveWhen). Workflow steps and custom command steps share this decision.
func PlanRender(effectiveWhen schema.Condition, declared StepDeclarations) RenderTiming {
	defer perf.Track(nil, "freshness.PlanRender")()

	switch {
	case declared.Inputs == nil && declared.Artifacts == nil && declared.Preconditions == nil:
		return RenderNever
	case MentionsAnyFreshnessFact(effectiveWhen):
		return RenderBeforeWhen
	default:
		return RenderAfterWhen
	}
}

// freshnessNeeds records which facts a step's effective `when:` actually references, so Compute
// only does the expensive work (hashing, statting, building per-file records) for what's needed.
type freshnessNeeds struct {
	checksum        bool
	timestamp       bool
	sourceRecords   bool
	artifactRecords bool
}

func computeNeeds(effectiveWhen schema.Condition) freshnessNeeds {
	return freshnessNeeds{
		checksum:        effectiveWhen.MentionsCELIdentifier("checksum"),
		timestamp:       effectiveWhen.MentionsCELIdentifier("timestamp"),
		sourceRecords:   effectiveWhen.MentionsCELIdentifier("sources"),
		artifactRecords: effectiveWhen.MentionsCELIdentifier("artifacts"),
	}
}

// NeedsArtifactFacts reports whether effectiveWhen references a fact that the artifacts check
// feeds: `checksum`, `timestamp` or `artifacts`. Only then does Compute look at `artifacts.paths`
// or probe `artifacts.images`, so callers can skip preparing that check (rendering image
// references, authenticating to a registry) for a condition that replaces it, such as `never`.
func NeedsArtifactFacts(effectiveWhen schema.Condition) bool {
	defer perf.Track(nil, "freshness.NeedsArtifactFacts")()

	return computeNeeds(effectiveWhen).artifactGlob()
}

func (n freshnessNeeds) sourceGlob() bool   { return n.checksum || n.timestamp || n.sourceRecords }
func (n freshnessNeeds) artifactGlob() bool { return n.checksum || n.timestamp || n.artifactRecords }

func sourceAndArtifactPatterns(inputs *schema.Inputs, artifacts *schema.Artifacts) ([]string, []string) {
	var sourcePatterns []string
	if inputs != nil {
		sourcePatterns = inputs.Sources
	}
	var artifactPatterns []string
	if artifacts != nil {
		artifactPatterns = artifacts.Paths
	}
	return sourcePatterns, artifactPatterns
}

// globResult carries the resolved sources/artifacts matches for one Compute call, grouped into
// a struct (rather than 4 separate return values) to stay within the project's per-function
// return-count limit.
type globResult struct {
	sourceMatches   []string
	artifactMatches []string
	// artifactsAllExist reports whether every artifacts.paths pattern matched at least one file
	// (and every artifacts.images entry exists in its registry) -- a missing artifact always
	// forces a rerun regardless of what checksumChanged/timestampChanged say.
	artifactsAllExist bool
	// existenceOnly is set when a step declares artifacts.images but no inputs: checksum.changed
	// then reflects artifact existence alone, with no persisted state record involved.
	existenceOnly bool
}

// globSourcesAndArtifacts resolves the sources/artifacts glob patterns needed by needs.
func (c *Checker) globSourcesAndArtifacts(baseDir string, sourcePatterns, artifactPatterns []string, needs freshnessNeeds) (globResult, error) {
	result := globResult{artifactsAllExist: true}
	if needs.sourceGlob() && len(sourcePatterns) > 0 {
		matches, err := globAll(c.globber, baseDir, sourcePatterns)
		if err != nil {
			return globResult{}, err
		}
		result.sourceMatches = matches
	}
	if needs.artifactGlob() && len(artifactPatterns) > 0 {
		matches, allExist, err := c.globArtifacts(baseDir, artifactPatterns)
		if err != nil {
			return globResult{}, err
		}
		result.artifactMatches, result.artifactsAllExist = matches, allExist
	}
	return result, nil
}

// globArtifacts resolves the artifacts patterns against baseDir. The allExist result is false when any
// pattern matches nothing.
func (c *Checker) globArtifacts(baseDir string, patterns []string) (matches []string, allExist bool, err error) {
	allExist = true
	for _, pattern := range patterns {
		found, globErr := c.globber.Glob(baseDir, pattern)
		if globErr != nil {
			return nil, false, globErr
		}
		if len(found) == 0 {
			allExist = false
		}
		matches = append(matches, found...)
	}
	return matches, allExist, nil
}

// artifactsHash hashes the regular artifact files among matches. A directory match contributes
// the regular files under it (see directoryFiles), so `artifacts.paths: [dist]` tracks the content
// of dist the way `dist/**` does, while the directory itself still counts as an existing artifact.
// FIFOs, sockets, and devices are left out, since opening one to read it can block. A match that
// no longer exists (for example a link whose
// target was removed), or that the hasher can no longer open, fails with
// ErrFreshnessArtifactMissing, and a match that cannot be inspected
// fails with ErrFreshnessArtifactInspect: hashing the remaining files would describe a different
// set of artifacts than the one the step produced.
func (c *Checker) artifactsHash(matches []string) (string, error) {
	files := make([]string, 0, len(matches))
	seen := make(map[string]struct{}, len(matches))
	for _, m := range matches {
		if _, ok := seen[m]; ok {
			continue
		}
		seen[m] = struct{}{}
		info, err := os.Stat(m)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return "", fmt.Errorf("%w: %s", errUtils.ErrFreshnessArtifactMissing, m)
		case err != nil:
			return "", fmt.Errorf("%w: %s: %w", errUtils.ErrFreshnessArtifactInspect, m, err)
		case info.Mode().IsRegular():
			files = append(files, m)
		case info.IsDir():
			inner, walkErr := directoryFiles(m, seen)
			if walkErr != nil {
				return "", fmt.Errorf("%w: %s: %w", errUtils.ErrFreshnessArtifactInspect, m, walkErr)
			}
			files = append(files, inner...)
		}
	}
	hash, err := c.hasher(files)
	if errors.Is(err, fs.ErrNotExist) {
		// A file removed between the stat above and the hasher's open is missing too.
		return "", errors.Join(errUtils.ErrFreshnessArtifactMissing, err)
	}
	return hash, err
}

// buildStructuredRecords builds the per-file {path, mtime, checksum} records exposed as the bare
// `sources`/`artifacts` CEL facts, only for whichever side needs.sourceRecords/artifactRecords
// actually asks for.
func (c *Checker) buildStructuredRecords(needs freshnessNeeds, result globResult) (sources, artifacts []condition.FileFact, err error) {
	if needs.sourceRecords {
		if sources, err = c.buildFileFacts(result.sourceMatches); err != nil {
			return nil, nil, err
		}
	}
	if needs.artifactRecords {
		if artifacts, err = c.buildFileFacts(result.artifactMatches); err != nil {
			return nil, nil, err
		}
	}
	return sources, artifacts, nil
}

// computeChangedFacts computes the checksum.changed/timestamp.changed convenience facts, only
// for whichever needs.checksum/needs.timestamp actually asks for.
func (c *Checker) computeChangedFacts(needs freshnessNeeds, result globResult, id StepIdentity, sourcePatterns []string) (timestampChangedVal, checksumChangedVal bool, err error) {
	if needs.timestamp {
		timestampChangedVal = timestampChanged(result.sourceMatches, result.artifactMatches, result.artifactsAllExist)
	}
	if needs.checksum && result.existenceOnly {
		// Images are remote state and a fresh CI runner has no local record, so existence alone
		// decides for them; see probeImages. Local artifact paths declared next to the images
		// still have to be the files a recorded run produced.
		key := c.stateKey(id.Scope, id.StepName, id.BaseDir, sourcePatterns)
		if checksumChangedVal, err = c.existenceOnlyChanged(&result, id.StateDir, key); err != nil {
			return false, false, err
		}
	} else if needs.checksum {
		key := c.stateKey(id.Scope, id.StepName, id.BaseDir, sourcePatterns)
		if checksumChangedVal, err = c.checksumChanged(&result, id.StateDir, key); err != nil {
			return false, false, err
		}
	}
	return timestampChangedVal, checksumChangedVal, nil
}

// Compute lazily computes only the facts effectiveWhen actually references (see
// schema.Condition.MentionsCELIdentifier), so a step whose `when:` only mentions `timestamp`
// never pays the cost of hashing file content, and a step that never references the bare
// `sources`/`artifacts` identifiers never pays the cost of building per-file records. Id.BaseDir
// is the step's own working directory; id.StateDir is where checksum state persists;
// id.Scope+id.StepName form the stable per-step identity used to key that state (see stateKey).
func (c *Checker) Compute(effectiveWhen schema.Condition, declared StepDeclarations, id StepIdentity) (Facts, error) {
	defer perf.Track(nil, "freshness.Checker.Compute")()

	return c.ComputeWithContext(context.Background(), effectiveWhen, declared, id)
}

// ComputeWithContext is Compute for a caller that runs the step under a deadline or can cancel
// it: ctx bounds how long this call waits for the `artifacts.images` registry probes, credential
// lookup included, so a step `timeout:` shorter than the registry cap also ends the wait. The
// wait is never longer than the registry cap. A credential helper that does not answer in time
// is not stopped; the call returns the deadline error without it.
func (c *Checker) ComputeWithContext(ctx context.Context, effectiveWhen schema.Condition, declared StepDeclarations, id StepIdentity) (Facts, error) {
	defer perf.Track(nil, "freshness.Checker.ComputeWithContext")()

	var facts Facts

	if declared.Preconditions != nil {
		facts.PreconditionsSuccess = c.resolvePreconditions(declared.Preconditions)
	}
	if declared.Inputs == nil && declared.Artifacts == nil {
		return facts, nil
	}

	needs := computeNeeds(effectiveWhen)
	sourcePatterns, artifactPatterns := sourceAndArtifactPatterns(declared.Inputs, declared.Artifacts)

	result, err := c.globSourcesAndArtifacts(id.BaseDir, sourcePatterns, artifactPatterns, needs)
	if err != nil {
		return Facts{}, err
	}

	if err = c.probeImages(ctx, declared, needs, id, &result); err != nil {
		return Facts{}, err
	}

	if facts.Sources, facts.Artifacts, err = c.buildStructuredRecords(needs, result); err != nil {
		return Facts{}, err
	}

	if facts.TimestampChanged, facts.ChecksumChanged, err = c.computeChangedFacts(needs, result, id, sourcePatterns); err != nil {
		return Facts{}, err
	}

	if sourcesMatchNothing(needs, sourcePatterns, result) {
		// A sources checksum over zero files never changes, so trusting it would skip the step
		// forever, even after the file the author meant to track is edited. Run the step instead.
		log.Warn("Step inputs.sources match no files, so the step runs instead of being skipped",
			"step", id.StepName, "sources", sourcePatterns)
		facts.ChecksumChanged = true
		facts.TimestampChanged = true
	}

	return facts, nil
}

// sourcesMatchNothing reports whether the step declares inputs.sources patterns that together
// match zero files while its `when:` reads checksum.changed or timestamp.changed. A step without
// inputs.sources (artifacts-only) is never reported.
func sourcesMatchNothing(needs freshnessNeeds, sourcePatterns []string, result globResult) bool {
	return (needs.checksum || needs.timestamp) && len(sourcePatterns) > 0 && len(result.sourceMatches) == 0
}

// RecordSuccess persists the current sources checksum for the next run's comparison. Call ONLY
// after the step's own Execute() returns success -- a failed step must never mark itself falsely
// up to date. Preconditions has no persisted state (exec.LookPath is always evaluated live), so
// it has nothing to record here -- callers gate this call on inputs/artifacts being declared at
// all, not on inputs.Sources being non-empty: an artifacts-only step (inputs == nil) still needs
// a record of the (empty) sources hash, or checksumChanged's `!found` branch reports "changed"
// forever and the step never stabilizes to "skip" even once its artifacts exist and are unchanged.
func (c *Checker) RecordSuccess(inputs *schema.Inputs, baseDir, stateDir, scope, stepName string) error {
	defer perf.Track(nil, "freshness.Checker.RecordSuccess")()

	return c.RecordStepSuccess(StepDeclarations{Inputs: inputs}, StepIdentity{BaseDir: baseDir, StateDir: stateDir, Scope: scope, StepName: stepName})
}

// RecordStepSuccess records a step's success like RecordSuccess, and also the hash of the files
// declared.Artifacts matches, so a later check skips the step only while its artifacts are still
// the ones this run produced. Pass the same rendered declarations and identity the check uses.
// When an artifact match cannot be hashed (it disappeared, or it cannot be inspected), no record is
// saved and the error is returned, so a later check never compares against a partial digest.
func (c *Checker) RecordStepSuccess(declared StepDeclarations, id StepIdentity) error {
	defer perf.Track(nil, "freshness.Checker.RecordStepSuccess")()

	var sourcePatterns []string
	if declared.Inputs != nil {
		sourcePatterns = declared.Inputs.Sources
	}
	sources, err := globAll(c.globber, id.BaseDir, sourcePatterns)
	if err != nil {
		return err
	}
	hash, err := c.hasher(sources)
	if err != nil {
		return err
	}
	record := Record{SourcesHash: hash}
	if declared.Artifacts != nil && len(declared.Artifacts.Paths) > 0 {
		matches, _, err := c.globArtifacts(id.BaseDir, declared.Artifacts.Paths)
		if err != nil {
			return err
		}
		if record.ArtifactsHash, err = c.artifactsHash(matches); err != nil {
			return err
		}
	}
	key := c.stateKey(id.Scope, id.StepName, id.BaseDir, sourcePatterns)
	return c.store.Save(id.StateDir, key, record)
}

// resolvePreconditions reports whether every declared tool resolves on PATH. An empty Tools list
// is vacuously true (there is nothing left unsatisfied), though callers are expected to validate
// that a Preconditions block declares at least one tool.
func (c *Checker) resolvePreconditions(preconditions *schema.Preconditions) bool {
	for _, tool := range preconditions.Tools {
		if _, err := c.lookup(tool); err != nil {
			return false
		}
	}
	return true
}

// buildFileFacts stats each resolved path for its content-modification time and hashes its
// individual content, producing the structured per-file records exposed to `when:` as the bare
// `sources`/`artifacts` CEL lists (e.g. `sources.exists(s, artifacts.all(a, s.mtime > a.mtime))`).
// A path that can no longer be stat'd (removed between glob and stat) is skipped rather than
// erroring -- the same "missing is a signal, not a failure" stance the rest of this package takes.
// A directory (an artifacts.paths match for a directory still counts as an existing artifact) is
// skipped too: there is no file content to hash, and hashing it would fail with "is a directory".
func (c *Checker) buildFileFacts(paths []string) ([]condition.FileFact, error) {
	facts := make([]condition.FileFact, 0, len(paths))
	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil || info.IsDir() {
			continue
		}
		hash, err := c.hasher([]string{p})
		if err != nil {
			return nil, err
		}
		facts = append(facts, condition.FileFact{Path: p, Mtime: info.ModTime().Unix(), Checksum: hash})
	}
	return facts, nil
}

func (c *Checker) checksumChanged(result *globResult, stateDir, key string) (bool, error) {
	if !result.artifactsAllExist {
		return true, nil
	}
	hash, err := c.hasher(result.sourceMatches)
	if err != nil {
		return false, err
	}
	record, found, err := c.store.Load(stateDir, key)
	if err != nil {
		return false, err
	}
	if !found || record.SourcesHash != hash {
		return true, nil
	}
	if record.ArtifactsHash == "" {
		// Migration rule: a record without an artifacts hash comes from RecordSuccess or from an
		// Atmos release that did not record one, and keeps the sources-only comparison. Running
		// every such step once after an upgrade would rebuild work whose sources did not change.
		// The step's next successful run, after a sources change or a missing artifact, saves a
		// record with the hash. Every such record has a hash, even for zero artifact files.
		return false, nil
	}
	// The artifacts must still be the ones this record's run produced. Another run (for example
	// the same step for another target) may have rewritten them since.
	artifacts, err := c.artifactsHash(result.artifactMatches)
	if errors.Is(err, errUtils.ErrFreshnessArtifactMissing) {
		// An artifact that disappeared after the glob is missing, as one the glob never matched is.
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return record.ArtifactsHash != artifacts, nil
}

// timestampChanged compares the newest source mtime against the oldest artifact mtime,
// stateless (no persisted record) -- the tradeoff for being the cheap option: unreliable right
// after a fresh checkout, since git resets every file's mtime to checkout time.
func timestampChanged(sources, artifacts []string, artifactsAllExist bool) bool {
	if !artifactsAllExist {
		return true
	}
	if len(artifacts) == 0 {
		// Nothing to compare against; a bare `timestamp.changed` reference with no
		// artifacts: can't determine staleness statelessly, so default to always-rerun
		// rather than silently never-rerun.
		return len(sources) > 0
	}

	var maxSource time.Time
	for _, p := range sources {
		info, err := os.Stat(p)
		if err != nil {
			continue
		}
		if info.ModTime().After(maxSource) {
			maxSource = info.ModTime()
		}
	}

	var minArtifact time.Time
	for i, p := range artifacts {
		info, err := os.Stat(p)
		if err != nil {
			return true
		}
		if i == 0 || info.ModTime().Before(minArtifact) {
			minArtifact = info.ModTime()
		}
	}

	return maxSource.After(minArtifact)
}

// stateKey builds the stable per-step identity used to key persisted checksum state: scope
// (e.g. the declaring command/workflow's identity) + stepName + baseDir (absolute, so the same
// step in different checkouts/worktrees doesn't cross-contaminate) + sorted sources patterns
// (so editing the sources: list invalidates prior state).
func (c *Checker) stateKey(scope, stepName, baseDir string, sourcesPatterns []string) string {
	sorted := make([]string, len(sourcesPatterns))
	copy(sorted, sourcesPatterns)
	sort.Strings(sorted)

	h := sha256.New()
	for _, part := range append([]string{scope, stepName, baseDir}, sorted...) {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// existenceOnlyChanged decides checksum.changed for a step whose `artifacts.images` make existence
// the deciding signal (see probeImages). A missing image or local artifact reports a change. When
// local artifact paths are declared too and a record of an earlier successful run holds their
// digest, the files must still match it; without such a record (a fresh CI runner, for example)
// existence alone decides, as it does for an image-only step.
func (c *Checker) existenceOnlyChanged(result *globResult, stateDir, key string) (bool, error) {
	if !result.artifactsAllExist {
		return true, nil
	}
	if len(result.artifactMatches) == 0 {
		return false, nil
	}
	record, found, err := c.store.Load(stateDir, key)
	if err != nil {
		return false, err
	}
	if !found || record.ArtifactsHash == "" {
		return false, nil
	}
	artifacts, err := c.artifactsHash(result.artifactMatches)
	if errors.Is(err, errUtils.ErrFreshnessArtifactMissing) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return record.ArtifactsHash != artifacts, nil
}

// directoryFiles returns the regular files under dir in lexical order, following no symbolic link
// to a directory. A file already in seen is skipped, and every returned file is added to seen, so
// a file matched both directly and through its directory is hashed once.
func directoryFiles(dir string, seen map[string]struct{}) ([]string, error) {
	var files []string
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		// A dangling link or a FIFO, socket, or device is not file content the step produced. Any
		// other failure to inspect the entry, such as a link into an unreadable directory, fails the
		// walk, so the digest never leaves out a file it could not read.
		info, statErr := os.Stat(path)
		if errors.Is(statErr, fs.ErrNotExist) {
			return nil
		}
		if statErr != nil {
			return statErr
		}
		if info.Mode().IsRegular() {
			if _, ok := seen[path]; !ok {
				seen[path] = struct{}{}
				files = append(files, path)
			}
		}
		return nil
	})
	return files, err
}
