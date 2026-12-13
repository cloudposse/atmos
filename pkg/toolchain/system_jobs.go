package toolchain

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"
	"golang.org/x/sync/semaphore"

	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/toolchain/internal/systempackages"
	"github.com/cloudposse/atmos/pkg/ui"
	"github.com/cloudposse/atmos/pkg/ui/batch"
)

type packageOutcome struct{ label, result string }

type installRows struct {
	mu     sync.Mutex
	active map[int]string
	live   interface{ SetInstallRows([]string) }
}

func (r *installRows) update(id int, label string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if label == "" {
		delete(r.active, id)
	} else {
		r.active[id] = label
	}
	r.refresh()
}

func (r *installRows) refresh() {
	if r.live == nil {
		return
	}
	var rows []string
	for _, i := range slices.Sorted(maps.Keys(r.active)) {
		rows = append(rows, r.active[i])
	}
	r.live.SetInstallRows(rows)
}

func (r *installRows) attach(w io.Writer) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.live, _ = w.(interface{ SetInstallRows([]string) })
	r.refresh()
}

func (p *packagePlan) runJobs(ctx context.Context) error {
	cfg, o, groups := p.cfg, p.options, p.groups
	native := slices.Compact(slices.Sorted(slices.Values(p.native)))
	inst := NewInstallerForConfig(cfg)
	items, err := prepareNativeJobs(inst, native)
	if err != nil {
		return err
	}
	if err := authorizePackageJobs(ctx, groups); err != nil {
		return err
	}
	jobs := packageWorkers{
		cfg: cfg, options: o, groups: groups, items: items, native: native, inst: inst,
		rows: installRows{active: make(map[int]string)}, results: make([]packageOutcome, len(native)),
		capacity: semaphore.NewWeighted(int64(max(1, o.MaxConcurrency))),
	}
	work := func(report batch.Observer) error { return jobs.run(ctx, report) }
	if count := len(groups) + len(native); o.Display == nil && count > 0 {
		err = renderPackageJobs(count, work)
	} else {
		err = work(func(batch.Event) {})
	}
	p.completedNative = make(map[string]string, len(jobs.results))
	for i, outcome := range jobs.results {
		if outcome.result == resultInstalled || outcome.result == resultSkipped {
			p.completedNative[native[i]] = items[i].version
		}
	}
	printPackageResults(append(jobs.results, jobs.hostResults...), p.skipped, err)
	return err
}

type packageWorkers struct {
	cfg                  *schema.AtmosConfiguration
	options              PackageOptions
	groups               map[string][]SystemSelection
	items                []toolInfo
	native               []string
	inst                 *Installer
	rows                 installRows
	capacity             *semaphore.Weighted
	results, hostResults []packageOutcome
}

func nativeInstallVersion(name, spec, version string) (string, error) {
	if version == "" {
		lookup, err := resolveVersionFromToolVersions(name, spec)
		if err != nil {
			return "", err
		}
		version = lookup.version
	}
	return version, ValidateVersionSpec(version)
}

func prepareNativeJobs(inst *Installer, native []string) ([]toolInfo, error) {
	items := make([]toolInfo, len(native))
	for i, spec := range native {
		name, v, err := ParseToolVersionArg(spec)
		if err != nil {
			return nil, err
		}
		v, err = nativeInstallVersion(name, spec, v)
		if err != nil {
			return nil, err
		}
		scoped, owner, repo, err := inst.BindToolSpec(name, v)
		if err != nil {
			return nil, err
		}
		if err := scoped.CheckFrozenEntry(owner, repo, v); err != nil {
			return nil, err
		}
		items[i] = toolInfo{name: name, owner: owner, repo: repo, version: v}
	}
	return items, nil
}

func authorizePackageJobs(ctx context.Context, groups map[string][]SystemSelection) error {
	for manager := range groups {
		if needsElevation(manager) {
			return systempackages.Authorize(ctx)
		}
	}
	return nil
}

func (j *packageWorkers) run(ctx context.Context, report batch.Observer) error {
	g := new(errgroup.Group)
	g.SetLimit(max(1, j.options.MaxConcurrency))
	var host sync.WaitGroup
	errs := make([]error, len(j.native)+1)
	if len(j.groups) > 0 {
		host.Go(func() { errs[len(j.native)] = j.runHost(ctx, report) })
	}
	for i := range j.items {
		g.Go(func() error { errs[i] = j.runNative(ctx, i, report); return nil })
	}
	_ = g.Wait()
	host.Wait()
	return errors.Join(errs...)
}

func (j *packageWorkers) runHost(ctx context.Context, report batch.Observer) error {
	var combined error
	for i, manager := range slices.Sorted(maps.Keys(j.groups)) {
		id := len(j.native) + i
		progress := func(label string) {
			report(batch.Event{ID: id, Label: label})
			if !isTTY() || strings.HasPrefix(label, "Waiting for ") && j.options.Display != nil {
				ui.Infof("%s", label)
			}
		}
		out, err := applySystemGroup(ctx, j.cfg, manager, j.groups[manager], groupExecution{j.hostDisplay(), j.capacity, progress})
		j.hostResults = append(j.hostResults, out...)
		combined = errors.Join(combined, err)
		report(batch.Event{ID: id, Done: true, Label: manager})
	}
	return combined
}

func (j *packageWorkers) hostDisplay() InstallDisplay {
	if j.options.Display == nil {
		return nil
	}
	return func(label string, run func(io.Writer) error) error {
		return j.options.Display(label, func(w io.Writer) error {
			j.rows.attach(w)
			defer j.rows.attach(nil)
			return run(w)
		})
	}
}

func (j *packageWorkers) runNative(ctx context.Context, i int, report batch.Observer) error {
	spec := j.native[i]
	if err := j.capacity.Acquire(ctx, 1); err != nil {
		j.results[i] = packageOutcome{spec, resultFailed}
		return err
	}
	defer j.capacity.Release(1)
	label := "Installing " + spec
	j.rows.update(i, label)
	defer j.rows.update(i, "")
	report(batch.Event{ID: i, Label: label})
	state := resultFailed
	err := ctx.Err()
	if err == nil {
		state, err = installOrSkipToolWithProgress(ctx, j.inst, j.items[i], BatchInstallOptions{Reinstall: j.options.Reinstall, SkipToolVersionsUpdate: true}, false)
	}
	j.results[i] = packageOutcome{spec, state}
	report(batch.Event{ID: i, Done: true, Label: spec})
	if err != nil {
		return fmt.Errorf("%s: %w", spec, err)
	}
	return nil
}

func printPackageResults(outcomes []packageOutcome, skipped int, err error) {
	installed, failed := 0, 0
	for _, out := range outcomes {
		switch out.result {
		case resultInstalled:
			installed++
			ui.Successf("Installed %s", out.label)
		case resultSkipped:
			skipped++
			ui.Infof("Skipped %s (already installed)", out.label)
		default:
			failed++
			ui.Errorf("Failed %s", out.label)
		}
	}
	if failed > 0 || err != nil {
		printFailureSummary(installed, failed, skipped)
	} else {
		printSuccessSummary(installed, skipped, false)
	}
}

// The renderer alone writes active rows. Verified package outcomes are printed
// after the transaction completes, including packages from failed transactions.
func renderPackageJobs(total int, work func(batch.Observer) error) error {
	display := batch.New(total, isTTY(), batch.WithToolchainStyle())
	defer display.Clear()
	events := make(chan batch.Event, total)
	finished := make(chan error, 1)
	go func() { finished <- work(func(event batch.Event) { events <- event }); close(events) }()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case event, ok := <-events:
			if !ok {
				return <-finished
			}
			if event.Done {
				display.Complete(event.ID, func() {})
			} else {
				display.Update(&event)
			}
		case <-tick.C:
			display.Tick()
		}
	}
}
