package terraform

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/cloudposse/atmos/cmd/migrate"
	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/filesystem"
	migration "github.com/cloudposse/atmos/pkg/migration/terraform"
)

func (w *wizard) review(p *migration.Plan, fetch migration.Fetch) error {
	if w.session.StateOnly {
		w.note("Review the workspace state destinations.")
	} else {
		w.note("Review files and destinations. Only Terraform source and provider lock files are copied. Use a self-contained root without embedded secrets.")
		for _, o := range w.session.Originals {
			w.note("`%s` → `components/terraform/%s`", filesystem.DisplayPath(o.Path), o.Directory)
		}
	}
	w.preview(p)
	if err := w.checkpoint(p); err != nil {
		return err
	}
	if err := p.CheckSnapshotIdentity(); err != nil {
		return guidedSourceIdentityError(p, err)
	}
	if w.session.Phase == phaseVerified || w.session.Phase == phasePublished {
		prompt := "Run a fresh readback and isolated engine plan only?"
		if w.session.StateOnly {
			prompt = "Verify the exported state?"
		}
		if err := w.confirm(prompt); err != nil {
			return err
		}
		return w.destinationError(w.verify(p, fetch))
	}
	if w.session.StateOnly {
		return w.adopt(p, &migration.Run{Base: w.base, Fetch: fetch, Approve: p.Digest})
	}
	return w.rehearse(p, fetch)
}

func guidedSourceIdentityError(p *migration.Plan, err error) error {
	if p.Source.Package == "cloudposse/hcp" && p.Endpoint == "https://app.terraform.io" && !p.Destination.History {
		return errUtils.Build(err).
			WithExplanation("HCP did not provide enough identity metadata, and the read-only Terraform check could not confirm the snapshot.").
			WithHint("Use the original Terraform directory already initialized for this HCP workspace. Keep Terraform available in your Atmos dev shell so Atmos can read the source.").
			Err()
	}
	return err
}

func (w *wizard) checkpoint(p *migration.Plan) error {
	if w.session.Observed != "" && w.session.Observed != p.Digest {
		migrate.GuidedNotice(w.cmd, migrate.GuidedWarning, "The source, destination, import inputs or configuration changed. Prior review is invalid.")
		if err := w.restartChangedReview(); err != nil {
			return err
		}
	}

	w.session.Observed = p.Digest
	if w.session.Phase == "" {
		w.session.Phase = "review"
	}
	if w.previousEvaluation != nil {
		// Keep the currently verified copy resumable until adoption is approved.
		return nil
	}
	return w.session.Save(w.base)
}

func (w *wizard) restartChangedReview() error {
	switch w.session.Phase {
	case phaseVerified, phasePublished, phaseReplacing:
		return migration.ErrChanged
	case "copying":
		if !w.session.CanRestartLocalCopy(w.base) {
			return migration.ErrChanged
		}
		if err := w.confirm("The prior local copy left no destination files. Start a fresh review?"); err != nil {
			return err
		}
		if !w.session.CanRestartLocalCopy(w.base) {
			return migration.ErrChanged
		}
		w.session.Phase = "review"
	}
	return nil
}

func (w *wizard) rehearse(p *migration.Plan, fetch migration.Fetch) error {
	var err error
	if err = w.confirm("Run reviewed configuration and providers in isolated rehearsal?"); err != nil {
		return err
	}
	run := &migration.Run{Base: w.base, Fetch: fetch, Approve: p.Digest}
	if err = runGuidedProgress(w.cmd, run, "Rehearsing migration", p.Rehearse, nil); err != nil {
		return err
	}
	migrate.GuidedNotice(w.cmd, migrate.GuidedSuccess, "Rehearsal passed.")
	return w.adopt(p, run)
}

func (w *wizard) adopt(p *migration.Plan, run *migration.Run) error {
	if err := p.CheckSnapshotIdentity(); err != nil {
		return err
	}

	if err := w.approveDestinationWrite(p, run); err != nil {
		return err
	}
	if err := w.saveCopyCheckpoint(p); err != nil {
		return err
	}
	if err := p.Destination.CheckExisting(w.base); err != nil {
		return err
	}
	store, err := p.Destination.OpenStore(w.cmd.Context(), w.base, w.cfg)
	if err != nil {
		return err
	}
	run.Store = store
	if err = runGuidedProgress(w.cmd, run, "Writing state", p.Execute, p); err != nil {
		return err
	}
	if p.IsReplacingLocalEvaluation() {
		if err = p.BindVerifiedReplacement(w.base); err != nil {
			return err
		}
		w.session.Observed = p.Digest
		w.session.Previous = nil
		w.session.Phase = phasePublished
		if err = w.session.Save(w.base); err != nil {
			return err
		}
	}
	return w.verify(p, run.Fetch)
}

func (w *wizard) approveDestinationWrite(p *migration.Plan, run *migration.Run) error {
	if p.Destination.Final {
		migrate.GuidedNotice(w.cmd, migrate.GuidedWarning, "Freeze all writers now. Acquired source locks remain after success or failure. Compare the protected owner and reason before manual recovery.")
		if err := w.confirm("Acquire and retain source locks for this final copy?"); err != nil {
			return err
		}
		run.LockSource = true
	}
	prompt := "Write state and configuration?"
	if p.Destination.Backend != "local" {
		prompt = "Write state and configuration, and create storage if needed?"
	}
	if w.session.StateOnly {
		prompt = "Write state to the reviewed destination?"
		if p.Destination.Backend != "local" {
			prompt = "Write state to the reviewed destination and create storage if needed?"
		}
	}
	return w.confirm(prompt)
}

func (w *wizard) verify(p *migration.Plan, fetch migration.Fetch) error {
	if err := p.Destination.CheckExisting(w.base); err != nil {
		return err
	}
	store, err := p.Destination.OpenStore(w.cmd.Context(), w.base, w.cfg)
	if err != nil {
		return err
	}
	run := &migration.Run{Base: w.base, Fetch: fetch, Approve: p.Digest, VerifyOnly: true, Store: store}
	if err = runGuidedProgress(w.cmd, run, "Verifying migrated state", p.Execute, nil); err != nil {
		return err
	}

	w.session.Phase = phaseVerified
	if err = w.session.Save(w.base); err != nil {
		return err
	}
	w.verificationSummary(p)
	return nil
}

func (w *wizard) verificationSummary(p *migration.Plan) {
	if w.session.StateOnly {
		migrate.GuidedNotice(w.cmd, migrate.GuidedSuccess, "Verified %s.", migrationCount(len(p.Targets), "state export", "state exports"))
	} else {
		migrate.GuidedNotice(w.cmd, migrate.GuidedSuccess, "Verified %s and %s.", migrationCount(len(p.Targets), "state copy", "state copies"), migrationCount(p.ConfiguredCount(), "zero-change plan", "zero-change plans"))
	}
	for i := range p.Targets {
		target := &p.Targets[i]
		location := stateLocation(&p.Destination, target.Key)
		if target.Directory == "" {
			w.note("State for `%s` → `%s`", target.Selection.Name, location)
			continue
		}
		stack := cmp.Or(target.Stack, target.Directory)
		w.note("`%s` in stack `%s` → `%s`", target.Directory, stack, location)
		w.note("From the destination project, run `atmos terraform plan %s -s %s`.", target.Directory, stack)
	}
	if p.Destination.Final {
		migrate.GuidedNotice(w.cmd, migrate.GuidedWarning, "Source locks retained. Compare owner and reason in .atmos/migrations/guided with the source before manual recovery.")
	}
}

func (w *wizard) preview(p *migration.Plan) {
	d := p.Destination
	w.note("Source `%s` on `%s`.", p.Organization, strings.TrimPrefix(p.Endpoint, "https://"))
	w.note("Destination `%s`. Verify with `%s`.", d.Backend, d.Engine)
	if p.AccountChanges != "" {
		w.note("Storage account `%s`. %s", d.Account, p.AccountChanges)
	}
	if d.Backend == "s3" {
		w.note("Bucket `%s` in `%s`, account `%s`, profile `%s`, final copy %t.", d.Bucket, d.Region, d.ExpectedAccount, d.Profile, d.Final)
	}
	for j := range p.Targets {
		w.previewTarget(&p.Targets[j])
	}
	if len(p.Files) > 0 {
		w.note("Files to generate")
	}
	for _, name := range slices.Sorted(maps.Keys(p.Files)) {
		migrate.GuidedFile(w.cmd, name, p.Files[name])
	}
}

func (w *wizard) previewTarget(t *migration.Target) {
	w.note("`%s` → `%s`", t.Selection.Name, t.Key)
	migrate.GuidedFileTree(w.cmd, t.CopyFiles)
	for _, edit := range t.Adjustments {
		w.previewAdjustment(edit)
	}
	for _, addr := range t.Addresses {
		w.note("Planned import: `%s`", addr)
	}
}

func (w *wizard) previewAdjustment(edit string) {
	// Keep the line reference in the structured plan. The interactive preview
	// describes the block and the file being copied.
	location, action, ok := strings.Cut(edit, ": remove ")
	line := strings.LastIndex(location, " line ")
	block, fromCopy := strings.CutSuffix(action, " from copy")
	if ok && line >= 0 && fromCopy {
		w.note("Omit the `%s` block from the copy of `%s`.", block, location[:line])
		return
	}
	w.note("Planned edit: %s", edit)
}

func migrationCount(n int, singular, plural string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, singular)
	}
	return fmt.Sprintf("%d %s", n, plural)
}

func (w *wizard) saveCopyCheckpoint(p *migration.Plan) error {
	if w.previousEvaluation != nil {
		if err := w.previousEvaluation.ArchiveEvaluation(w.base); err != nil {
			return err
		}
	}
	w.session.Phase = "copying"
	if p.IsReplacingLocalEvaluation() {
		w.session.Previous = w.previousEvaluation
		w.session.Phase = phaseReplacing
	}
	return w.session.Save(w.base)
}
