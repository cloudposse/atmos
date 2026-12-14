// Package adapters wires pkg/taskgraph's generic dependency runner to specific integrations --
// mirroring pkg/scheduler/adapters' role for the scheduler. CobraCommand in this file is the
// custom-command-depends-on-command integration: it resolves and invokes an already-registered
// *cobra.Command in-process, in the same fashion internal/exec's workflow dependency adapter
// resolves and invokes workflows.
package adapters

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	errUtils "github.com/cloudposse/atmos/errors"
	e "github.com/cloudposse/atmos/internal/exec"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/taskgraph"
)

// IsCustomCommand reports whether cmd was constructed from Atmos command configuration.
// Injected rather than reaching into cmd package internals directly, so this package stays
// decoupled from cmd's own annotation implementation detail.
type IsCustomCommand func(cmd *cobra.Command) bool

type dependenciesResolvedKey struct{}

// WithDependenciesResolved marks ctx so a command invoked as someone else's dependency skips
// re-resolving its own dependencies.commands/dependencies.workflows -- without it, invoking a
// command via its full Run (which unconditionally resolves dependencies at the top of
// executeCustomCommand) would resolve and run that command's dependencies a second, redundant
// time on top of the graph that already ran them.
func WithDependenciesResolved(ctx context.Context) context.Context {
	defer perf.Track(nil, "adapters.WithDependenciesResolved")()

	return context.WithValue(ctx, dependenciesResolvedKey{}, true)
}

// DependenciesAlreadyResolved reports whether cmd was invoked as a dependency of another command
// whose taskgraph run already satisfied cmd's own dependencies.
func DependenciesAlreadyResolved(cmd *cobra.Command) bool {
	defer perf.Track(nil, "adapters.DependenciesAlreadyResolved")()

	ctx := cmd.Context()
	if ctx == nil {
		return false
	}
	resolved, _ := ctx.Value(dependenciesResolvedKey{}).(bool)
	return resolved
}

// dependencyErrorKey is the context key under which a dependency invocation's error sink is
// stored (see WithDependencyErrorSink/RecordDependencyError). It lets a failure deep inside
// executeCustomCommand be reported back to the taskgraph dispatch that invoked it in-process,
// instead of hard-exiting the whole process before taskgraph.Run's fail-mode handling
// (wait_all/fail_fast/best_effort) ever sees it -- exiting from inside a single dependency's own
// execution made that handling unreachable regardless of what fail: mode was declared.
type dependencyErrorKey struct{}

// errorSink collects at most one error from a dependency's in-process execution. A struct (not a
// bare *error) so a pointer to it can be stored in context.Value and mutated after the caller
// (CustomCommandRunner) retrieves it, once the dependency's Run() call returns.
type errorSink struct {
	mu  sync.Mutex
	err error
}

// WithDependencyErrorSink returns ctx carrying a fresh error sink a dependency invocation can
// report its failure into, plus the sink itself so the caller can read it back after Run()
// returns (Cobra's Run has no return value, so this is the channel back to the dispatcher).
func WithDependencyErrorSink(ctx context.Context) (context.Context, *errorSink) {
	defer perf.Track(nil, "adapters.WithDependencyErrorSink")()

	sink := &errorSink{}
	return context.WithValue(ctx, dependencyErrorKey{}, sink), sink
}

// RecordDependencyError reports err into cmd's error sink, if one is present in its context (i.e.
// cmd is running as someone else's already-resolved dependency -- see
// DependenciesAlreadyResolved). A no-op when no sink is present, so call sites outside a
// dependency invocation (a command's own top-level, non-dependency run) are unaffected.
func RecordDependencyError(cmd *cobra.Command, err error) {
	defer perf.Track(nil, "adapters.RecordDependencyError")()

	ctx := cmd.Context()
	if ctx == nil {
		return
	}
	sink, ok := ctx.Value(dependencyErrorKey{}).(*errorSink)
	if !ok || sink == nil {
		return
	}
	sink.mu.Lock()
	defer sink.mu.Unlock()
	sink.err = err
}

// InDependencyRun reports whether cmd runs as part of another command's dependency dispatch: its
// context carries a dependency error sink. Such a run never prompts and reports failures into the
// sink instead of exiting. It is separate from DependenciesAlreadyResolved: a parent's default
// subcommand runs inside the parent's dispatch but still resolves its own dependencies.
func InDependencyRun(cmd *cobra.Command) bool {
	defer perf.Track(nil, "adapters.InDependencyRun")()

	ctx := cmd.Context()
	if ctx == nil {
		return false
	}
	sink, ok := ctx.Value(dependencyErrorKey{}).(*errorSink)
	return ok && sink != nil
}

// WithOwnDependencies returns ctx with the dependencies-resolved marker cleared and any error
// sink kept. A command dispatched by its parent, rather than by the dependency graph, uses it:
// the graph expanded only the parent's dependencies, so the subcommand must resolve its own.
func WithOwnDependencies(ctx context.Context) context.Context {
	defer perf.Track(nil, "adapters.WithOwnDependencies")()

	return context.WithValue(ctx, dependenciesResolvedKey{}, false)
}

// defaultDispatchKey is the context key under which a dispatch chain records the default
// subcommands it has already dispatched to (see WithDefaultDispatch).
type defaultDispatchKey struct{}

// WithDefaultDispatch returns ctx recording that this dispatch chain ran sub as its parent's
// default subcommand.
func WithDefaultDispatch(ctx context.Context, sub *cobra.Command) context.Context {
	defer perf.Track(nil, "adapters.WithDefaultDispatch")()

	if ctx == nil {
		ctx = context.Background()
	}
	seen, _ := ctx.Value(defaultDispatchKey{}).(map[*cobra.Command]bool)
	next := make(map[*cobra.Command]bool, len(seen)+1)
	for c := range seen {
		next[c] = true
	}
	next[sub] = true
	return context.WithValue(ctx, defaultDispatchKey{}, next)
}

// InDefaultDispatch reports whether this dispatch chain already ran sub as a default
// subcommand. Reaching it again means the chain loops: sub depends, directly or through other
// commands, on the parent that dispatches to it by default, so every round would repeat.
func InDefaultDispatch(ctx context.Context, sub *cobra.Command) bool {
	defer perf.Track(nil, "adapters.InDefaultDispatch")()

	if ctx == nil {
		return false
	}
	seen, _ := ctx.Value(defaultDispatchKey{}).(map[*cobra.Command]bool)
	return seen[sub]
}

// DependencyError returns the error cmd's dependency invocation has recorded so far, or nil when
// none was recorded or cmd is not running as a dependency. A caller that drives a command's
// PreRun and Run itself uses it to stop before Run once PreRun has failed.
func DependencyError(cmd *cobra.Command) error {
	defer perf.Track(nil, "adapters.DependencyError")()

	ctx := cmd.Context()
	if ctx == nil {
		return nil
	}
	sink, ok := ctx.Value(dependencyErrorKey{}).(*errorSink)
	if !ok || sink == nil {
		return nil
	}
	sink.mu.Lock()
	defer sink.mu.Unlock()
	return sink.err
}

// FindRegisteredCommand searches root's custom subcommands (and their own nested custom
// subcommands, recursively) for a *cobra.Command whose own Name() matches name, mirroring
// schema.FindCommandByName's by-name-regardless-of-nesting semantics for the already-registered
// cobra tree. Deliberately restricted to isCustom(cmd) matches -- without this guard, a
// depth-first walk of the FULL command tree (including built-ins) can shadow the intended custom
// command with an unrelated built-in subcommand that happens to share a leaf name deep in the
// tree (e.g. `atmos mcp client test <name>` matching a dependencies.commands: [test] entry meant
// for a top-level custom command named "test").
func FindRegisteredCommand(root *cobra.Command, name string, isCustom IsCustomCommand) (*cobra.Command, bool) {
	defer perf.Track(nil, "adapters.FindRegisteredCommand")()

	for _, sub := range root.Commands() {
		if !isCustom(sub) {
			continue
		}
		if sub.Name() == name {
			return sub, true
		}
		if found, ok := FindRegisteredCommand(sub, name, isCustom); ok {
			return found, true
		}
	}
	return nil, false
}

// commandLocks lazily creates and shares one *sync.Mutex per already-registered *cobra.Command,
// letting CustomCommandRunner serialize dispatches that resolve to the SAME command (see its own
// doc comment for why) without blocking dispatches of different commands.
type commandLocks struct {
	mu    sync.Mutex
	locks map[*cobra.Command]*sync.Mutex
}

// lockFor returns the shared mutex for target, creating it on first use. Unexported: internal
// bookkeeping for CustomCommandRunner, not part of this package's public API.
func (c *commandLocks) lockFor(target *cobra.Command) *sync.Mutex {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.locks == nil {
		c.locks = make(map[*cobra.Command]*sync.Mutex)
	}
	l, ok := c.locks[target]
	if !ok {
		l = &sync.Mutex{}
		c.locks[target] = l
	}
	return l
}

// dispatchLocks is shared by every entry point that drives a registered command's lifecycle
// directly: dependency dispatch and a parent's dispatch to its default subcommand. A command
// reached both ways at once (a dependency on the parent and one on its default subcommand)
// therefore runs one invocation at a time, so neither restores the other's context or reports
// into the other's error sink.
var dispatchLocks commandLocks

// heldLocksKey is the context key under which a dispatch chain records the commands whose
// lifecycle it already holds (see LockCommandContext).
type heldLocksKey struct{}

// heldLocks maps each command a dispatch chain holds to the lock its nested dispatches of that
// command share. It is never mutated after creation; LockCommandContext copies it to add an entry.
type heldLocks map[*cobra.Command]*sync.Mutex

// LockCommand locks cmd's lifecycle against other direct dispatches of the same command and
// returns the unlock function. Hold it for the whole flag/context setup, PreRun, Run, and restore.
func LockCommand(cmd *cobra.Command) func() {
	defer perf.Track(nil, "adapters.LockCommand")()

	_, unlock := LockCommandContext(context.Background(), cmd)
	return unlock
}

// LockCommandContext locks cmd's lifecycle like LockCommand and returns ctx marked as holding
// it, plus the function that releases it. Run the dispatch on the returned context.
//
// When ctx already holds cmd, the dispatch is nested inside the holder's own run (a parent's
// default subcommand depending on the parent, for example), and the holder waits for it to
// finish. Taking the shared lock again would deadlock. The nested dispatch instead takes a lock
// that only its siblings in the same chain share, so they still run one at a time, and it saves
// cmd's flags and context, which the returned function restores for the holder.
func LockCommandContext(ctx context.Context, cmd *cobra.Command) (context.Context, func()) {
	defer perf.Track(nil, "adapters.LockCommandContext")()

	if ctx == nil {
		ctx = context.Background()
	}
	held, _ := ctx.Value(heldLocksKey{}).(heldLocks)
	nested := held[cmd]

	lock := nested
	if lock == nil {
		lock = dispatchLocks.lockFor(cmd)
	}
	lock.Lock()

	restore := func() {}
	if nested != nil {
		restore = saveCommandState(cmd)
	}

	next := make(heldLocks, len(held)+1)
	for c, l := range held {
		next[c] = l
	}
	next[cmd] = &sync.Mutex{}

	return context.WithValue(ctx, heldLocksKey{}, next), func() {
		restore()
		lock.Unlock()
	}
}

// saveCommandState records cmd's persistent flag values and context, and returns a function
// that puts them back, so a nested dispatch leaves the enclosing run of cmd as it found it.
func saveCommandState(cmd *cobra.Command) func() {
	type savedFlag struct {
		value   string
		slice   []string
		changed bool
	}
	saved := make(map[string]savedFlag)
	cmd.PersistentFlags().VisitAll(func(f *pflag.Flag) {
		s := savedFlag{value: f.Value.String(), changed: f.Changed}
		if sv, ok := f.Value.(pflag.SliceValue); ok {
			s.slice = sv.GetSlice()
		}
		saved[f.Name] = s
	})
	ctx := cmd.Context()

	return func() {
		cmd.PersistentFlags().VisitAll(func(f *pflag.Flag) {
			s, ok := saved[f.Name]
			if !ok {
				return
			}
			// A slice flag's Set appends once it has changed, so replace its contents instead.
			if sv, isSlice := f.Value.(pflag.SliceValue); isSlice {
				_ = sv.Replace(s.slice)
			} else {
				_ = f.Value.Set(s.value)
			}
			f.Changed = s.changed
		})
		cmd.SetContext(ctx)
	}
}

// resetFlagsToDeclaredDefaults resets every flag in fs NOT present in overrides back to its
// declared default. Without this, a dispatch with no override for a given flag (e.g. the bare
// `compile` in dependencies.commands: [compile, {name: compile, flags: {target: test}}]) would
// silently inherit whatever value a PRIOR dispatch sharing the same *cobra.Command last Set() --
// deterministically wrong (not just under a race), since a shared FlagSet's mutated state
// persists across sequential dispatches too, not only concurrent ones.
func resetFlagsToDeclaredDefaults(fs *pflag.FlagSet, overrides map[string]string) {
	fs.VisitAll(func(f *pflag.Flag) {
		if _, ok := overrides[f.Name]; ok {
			return
		}
		_ = f.Value.Set(f.DefValue)
		f.Changed = false
	})
}

// flagState is one flag's value and Changed bit, saved before a dependency dispatch.
type flagState struct {
	flag    *pflag.Flag
	value   string
	slice   []string
	changed bool
}

// snapshotFlagState saves every flag's value and Changed bit so restoreFlagState can put them
// back after a dependency dispatch. Without it, the dispatch's overrides stay on the shared
// *cobra.Command: a later invocation in the same process (a parent's default-subcommand dispatch,
// for example) then sees Changed=true, treats the dependency's value as its own command-line
// override, and skips the flag's `env` variable. Flags the active invocation set before the
// dispatch come back unchanged, so genuine overrides survive.
func snapshotFlagState(fs *pflag.FlagSet) []flagState {
	var states []flagState
	fs.VisitAll(func(f *pflag.Flag) {
		state := flagState{flag: f, value: f.Value.String(), changed: f.Changed}
		if sv, ok := f.Value.(pflag.SliceValue); ok {
			state.slice = append([]string(nil), sv.GetSlice()...)
		}
		states = append(states, state)
	})
	return states
}

// restoreFlagState puts back the values and Changed bits snapshotFlagState saved. Slice flags
// are restored with Replace, because Set appends to a slice flag that was already changed.
func restoreFlagState(states []flagState) {
	for _, state := range states {
		if sv, ok := state.flag.Value.(pflag.SliceValue); ok {
			_ = sv.Replace(state.slice)
		} else {
			_ = state.flag.Value.Set(state.value)
		}
		state.flag.Changed = state.changed
	}
}

// CustomCommandRunner executes a taskgraph.Ref{Kind: KindCommand} dependency in-process by
// locating its already-registered *cobra.Command under root and invoking it directly with the
// given flag/arg overrides. In-process, not a subprocess, since command-depends-on-command is
// entirely resolvable within the cobra tree -- unlike workflow-depends-on-command (see
// internal/exec's WorkflowRunner-via-subprocess), which cannot reach this cobra tree without an
// import cycle.
//
// Two Refs sharing a Name -- e.g. the same command depended on twice with different flags:
// dependencies.commands: [{name: build, flags: {env: dev}}, {name: build, flags: {env: prod}}]
// -- resolve to the SAME already-registered *cobra.Command (FindRegisteredCommand is keyed by
// name, not by Ref), and taskgraph runs independent graph nodes concurrently by default. Without
// commandLocks, concurrent dispatches would race on that one shared, mutable Cobra object's
// PersistentFlags/context/annotations. Same-name dependencies serialize; differently-named ones
// still run fully concurrently.
func CustomCommandRunner(root *cobra.Command, isCustom IsCustomCommand) taskgraph.Runner {
	defer perf.Track(nil, "adapters.CustomCommandRunner")()

	return func(ctx context.Context, ref taskgraph.Ref) error {
		target, ok := FindRegisteredCommand(root, ref.Name, isCustom)
		if !ok || target == nil {
			return fmt.Errorf("%w: %q", errUtils.ErrCustomCommandDependencyNotRegistered, ref.Name)
		}

		lockedCtx, unlock := LockCommandContext(ctx, target)
		defer unlock()

		return dispatchCustomCommand(lockedCtx, target, &ref)
	}
}

// dispatchCustomCommand applies ref's flag overrides to target (resetting every other flag to its
// declared default first), replicates Cobra's own PreRun -> Run lifecycle (custom commands set no
// PostRun; invoking target directly here bypasses Command.Execute()'s normal lifecycle), and
// returns whatever error the invocation recorded via its dependency error sink -- Cobra's Run has
// no return value, so the sink is the channel back to the caller. Ref is passed by pointer only to
// avoid copying its (currently 96-byte) value; it is never mutated here.
//
// Target's context is restored to whatever it was before this dispatch (deferred, so it runs even
// if PreRun/Run panics) -- without this, target permanently kept the dependencies-resolved marker
// and this dispatch's now-stale error sink after returning. A later normal (non-dependency)
// invocation of the same *cobra.Command -- e.g. the same process running it again, as tests that
// reuse RootCmd across cases do, or a long-lived process like `atmos mcp server` -- would then
// silently skip its own dependency resolution (DependenciesAlreadyResolved reading the leftover
// marker) and could report an error into the stale, already-drained sink from this dispatch.
func dispatchCustomCommand(ctx context.Context, target *cobra.Command, ref *taskgraph.Ref) error {
	// Deferred, so the flags come back even if PreRun/Run panics; see snapshotFlagState.
	defer restoreFlagState(snapshotFlagState(target.PersistentFlags()))
	resetFlagsToDeclaredDefaults(target.PersistentFlags(), ref.Flags)
	// Custom-command flags are always registered via PersistentFlags -- Command.Flags() returns
	// only the local flag set and does not merge persistent flags in until Cobra's own Execute()
	// path runs, which this in-process invocation bypasses.
	for name, value := range ref.Flags {
		if err := target.PersistentFlags().Set(name, value); err != nil {
			return fmt.Errorf("failed to set flag %q for dependency %q: %w", name, ref.Name, err)
		}
	}

	originalCtx := target.Context()
	depCtx, sink := WithDependencyErrorSink(WithDependenciesResolved(ctx))
	target.SetContext(depCtx)
	defer target.SetContext(originalCtx)
	if target.PreRun != nil {
		target.PreRun(target, ref.Args)
	}
	// PreRun records failures (an unparsable env value, a cancelled prompt) into the sink and
	// returns, as Cobra's PreRun cannot return an error. Stop before Run so the dependency's
	// steps never run with partly populated flags.
	sink.mu.Lock()
	preRunErr := sink.err
	sink.mu.Unlock()
	if preRunErr != nil {
		return preRunErr
	}
	// A command registered with RunE (for example, the stub that stands in for a custom command
	// with an invalid configuration) has no Run; calling the nil Run would panic instead of
	// reporting its error.
	var runErr error
	if target.RunE != nil {
		runErr = target.RunE(target, ref.Args)
	} else if target.Run != nil {
		target.Run(target, ref.Args)
	}

	sink.mu.Lock()
	defer sink.mu.Unlock()
	if runErr != nil {
		return errors.Join(runErr, sink.err)
	}
	return sink.err
}

// CustomCommandDependencyOptions returns the taskgraph.Options wiring shared by every custom
// command's dependencies.commands/dependencies.workflows resolution: commands run in-process
// against root's registered cobra tree; workflows require an explicit `file:` (a custom command
// has no "current workflow file" to default same-name lookups against).
func CustomCommandDependencyOptions(atmosConfig *schema.AtmosConfiguration, root *cobra.Command, isCustom IsCustomCommand) []taskgraph.Option {
	defer perf.Track(atmosConfig, "adapters.CustomCommandDependencyOptions")()

	return []taskgraph.Option{
		taskgraph.WithCommandRunner(CustomCommandRunner(root, isCustom)),
		taskgraph.WithCommandLookup(e.CommandLookup(atmosConfig)),
		taskgraph.WithWorkflowRunner(e.WorkflowRunner(atmosConfig, "", false, "")),
		taskgraph.WithWorkflowLookup(e.WorkflowLookup(atmosConfig, "")),
	}
}
