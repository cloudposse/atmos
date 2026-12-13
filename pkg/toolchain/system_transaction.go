package toolchain

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sync/semaphore"

	"github.com/cloudposse/atmos/pkg/filelock"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/toolchain/internal/systempackages"
)

func needsElevation(m string) bool { return (m == "apt" || m == "apk") && os.Geteuid() != 0 }
func systemBatch(cfg *schema.AtmosConfiguration, manager string, items []SystemSelection) (*systempackages.Transaction, error) {
	selections := make([]systempackages.Selection, 0, len(items))
	for i := range items {
		item := &items[i]
		pin := item.Pin
		if item.Request == packagePresent {
			pin = ""
		}
		selections = append(selections, systempackages.Selection{Name: item.Package, Requested: item.Request, Pin: pin, Satisfied: item.Ready})
	}
	return systempackages.PlanFor(manager, nixProfile(cfg), selections)
}

type groupExecution struct {
	display  InstallDisplay
	capacity *semaphore.Weighted
	progress func(string)
}

func applySystemGroup(ctx context.Context, cfg *schema.AtmosConfiguration, manager string, items []SystemSelection, execution groupExecution) ([]packageOutcome, error) {
	results := make([]packageOutcome, len(items))
	for i := range items {
		item := &items[i]
		label := item.Package
		if item.Request != packagePresent {
			label += "@" + item.Request
		}
		results[i] = packageOutcome{label: label, result: resultFailed}
	}
	key := manager
	if manager == "brew" {
		prefix, err := systempackages.BrewPrefix(ctx)
		if err != nil {
			return results, err
		}
		key += ":" + prefix
	}
	path, err := systemLockPath(cfg, key)
	if err != nil {
		return results, err
	}
	// After mutation, verify only the target that actually ran. A failed
	// transaction must never start discovery of another provider.
	local := schema.AtmosConfiguration{}
	if cfg != nil {
		local = *cfg
	}
	local.Toolchain.Prefer = []string{manager}
	group := hostPackageGroup{cfg: cfg, local: &local, manager: manager, items: items, results: results, groupExecution: execution}
	err = withPackageLock(ctx, path, manager, execution.progress, func() error { return group.run(ctx) })
	return results, err
}

type hostPackageGroup struct {
	cfg, local *schema.AtmosConfiguration
	manager    string
	items      []SystemSelection
	results    []packageOutcome
	groupExecution
}

func (g *hostPackageGroup) run(ctx context.Context) error {
	deadline := time.Now().Add(2 * time.Minute)
	for {
		err := g.apply(ctx)
		if !errors.Is(err, systempackages.ErrDatabaseLocked) {
			return err
		}
		if !time.Now().Before(deadline) {
			return fmt.Errorf("waiting for %s database lock: %w", g.manager, err)
		}
		g.progress("Waiting for " + g.manager + " database lock")
		select {
		case <-ctx.Done():
			return errors.Join(ctx.Err(), err)
		case <-time.After(time.Second):
		}
	}
}

func (g *hostPackageGroup) apply(ctx context.Context) error {
	// Take capacity only after acquiring the package lock, releasing it between retries.
	if err := g.capacity.Acquire(ctx, 1); err != nil {
		return err
	}
	defer g.capacity.Release(1)
	pending, indexes, err := g.recheck(ctx)
	if err != nil || len(pending) == 0 {
		return err
	}
	tx, err := systemBatch(g.cfg, g.manager, pending)
	if err != nil {
		return err
	}
	if g.manager == "nix" {
		if err := os.MkdirAll(filepath.Dir(nixProfile(g.cfg)), privateSystemDirMode); err != nil {
			return err
		}
	}
	g.progress(tx.ProgressLine())
	run := func(w io.Writer) error { return tx.RunWithOutput(ctx, w, needsElevation(g.manager)) }
	if g.display == nil {
		err = run(nil)
	} else {
		err = g.display(tx.ProgressLine(), run)
	}
	if errors.Is(err, systempackages.ErrDatabaseLocked) {
		return err
	}
	return g.verify(ctx, pending, indexes, err)
}

func (g *hostPackageGroup) recheck(ctx context.Context) ([]SystemSelection, []int, error) {
	var pending []SystemSelection
	var indexes []int
	for i := range g.items {
		item := &g.items[i]
		current, err := ResolveSystem(ctx, g.cfg, item.Name, item.Request, true)
		if err != nil {
			return nil, nil, err
		}
		if current.Ready {
			g.results[i].result = resultSkipped
			continue
		}
		if current.Manager != g.manager {
			return nil, nil, fmt.Errorf("%w: provider for %s changed while queued; retry installation", errSystemUnavailable, item.Name)
		}
		pending = append(pending, *current)
		indexes = append(indexes, i)
	}
	return pending, indexes, nil
}

func (g *hostPackageGroup) verify(ctx context.Context, pending []SystemSelection, indexes []int, runErr error) error {
	issues := []error{runErr}
	for i := range pending {
		item := &pending[i]
		got, err := ResolveSystem(ctx, g.local, item.Name, item.Request, true)
		switch {
		case err != nil:
			issues = append(issues, err)
		case !got.Ready:
			issues = append(issues, fmt.Errorf("%w: %s did not satisfy %s@%s", errSystemUnavailable, g.manager, item.Package, item.Request))
		default:
			g.results[indexes[i]].result = resultInstalled
		}
	}
	return errors.Join(issues...)
}

func withPackageLock(ctx context.Context, path, manager string, progress func(string), run func() error) error {
	lock := filelock.New(path)
	quick, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	acquired := false
	err := lock.WithExclusive(quick, func() error { acquired = true; return run() })
	cancel()
	if !acquired && errors.Is(err, filelock.ErrAcquire) && errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		progress("Waiting for " + manager + " package lock")
		wait, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		err = lock.WithExclusive(wait, run)
	}
	return err
}
