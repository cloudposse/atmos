package source

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/filelock"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/provisioner"
	"github.com/cloudposse/atmos/pkg/provisioner/workdir"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/ui"
)

const sourceFilesManifest = ".atmos/source-files.json"

// sourceRefreshLockWarnAfter is how long a refresh waits for another process's publication before
// it tells the user why it is blocked. The wait itself is bounded only by the caller's context.
var sourceRefreshLockWarnAfter = 2 * time.Second

// warnSourceRefreshLockWait reports a refresh blocked by another publisher. It is a seam for tests.
var warnSourceRefreshLockWait = func(ctx context.Context, target string) {
	if workdir.OutputSuppressed(ctx) {
		log.Debug("Waiting for another Atmos process to finish refreshing the component source", "target", target)
		return
	}
	ui.Warningf("Waiting for another Atmos process to finish refreshing the component source in %s", target)
}

// warnShippedBackendReplaced reports a module backend file that Atmos's generated backend replaces.
// It is a seam for tests.
var warnShippedBackendReplaced = func(ctx context.Context, path string) {
	if workdir.OutputSuppressed(ctx) {
		log.Debug("The component source ships a backend file; the backend Atmos generates replaces it", "file", path)
		return
	}
	ui.Warningf("The component source ships `%s`; Atmos replaces it with the backend it generates because `components.terraform.auto_generate_backend_file` is enabled", path)
}

// sourceFiles records only downloaded files, never files created by Terraform or hooks.
// An absent manifest is a legacy checkout: unrecognized files remain caller-owned.
type sourceFiles struct {
	Files []string `json:"files"`
}

func vendorSourcePreserving(ctx context.Context, config *schema.AtmosConfiguration, spec *schema.VendorComponentSource, target string, opts vendorSourceOptions) error {
	if err := validateVendorTargetDir(target); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), TargetDirPermissions); err != nil {
		return err
	}
	lock, err := sourceRefreshLock(target)
	if err != nil {
		return err
	}
	// The timer callback runs on its own goroutine, so it uses the hook captured here rather than
	// reading the package variable when it fires (tests replace that variable).
	warn := warnSourceRefreshLockWait
	warningDone := make(chan struct{})
	warning := time.AfterFunc(sourceRefreshLockWarnAfter, func() {
		defer close(warningDone)
		warn(ctx, target)
	})
	stopWarning := sync.OnceFunc(func() {
		if !warning.Stop() {
			<-warningDone
		}
	})
	defer stopWarning()
	err = lock.WithExclusive(ctx, func() error {
		stopWarning()
		return stageSourceRefresh(ctx, config, spec, target, opts)
	})
	if errors.Is(err, filelock.ErrAcquire) {
		return errors.Join(errUtils.ErrCacheLocked, err)
	}
	return err
}

func sourceRefreshLock(target string) (*filelock.Lock, error) {
	// The lock lives outside the mutable source and coordinates publishers for this exact checkout.
	absolute, err := filepath.Abs(target)
	if err != nil {
		return nil, err
	}
	canonical, err := resolveExistingSymlinks(absolute)
	if err != nil {
		return nil, err
	}
	// Publication protects caller state and ownership, so it requires a real lock
	// on every platform; the best-effort cache lock is intentionally a no-op on Windows.
	// Concurrent publishers of one checkout run one after another: a waiter later finds the target
	// up to date or republishes the same files. The wait is bounded by the caller's context.
	return filelock.New(provisioner.LockCoordPath(canonical+".source-refresh") + ".lock"), nil
}

func stageSourceRefresh(ctx context.Context, config *schema.AtmosConfiguration, spec *schema.VendorComponentSource, target string, opts vendorSourceOptions) error {
	if info, err := os.Lstat(target); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: source target is a symlink: %s", errUtils.ErrSourceCopyFailed, target)
	}
	if !opts.replaceTarget {
		if _, err := os.Stat(target); err == nil {
			return fmt.Errorf("%w: target directory already exists", errUtils.ErrSourceCopyFailed)
		}
	}
	stage, err := os.MkdirTemp(filepath.Dir(target), ".atmos-source-stage-")
	if err != nil {
		return fmt.Errorf("%w: create source stage: %w", errUtils.ErrSourceCopyFailed, err)
	}
	defer os.RemoveAll(stage)
	if opts.beforeCopy != nil {
		opts.beforeCopy()
	}
	stagedOpts := opts
	stagedOpts.policy, stagedOpts.replaceTarget, stagedOpts.metadata = directCopy, true, nil
	if err := vendorSource(ctx, config, spec, stage, stagedOpts); err != nil {
		return err
	}
	if opts.policy == terraformRuntime {
		if err := yieldGeneratedBackend(ctx, config, stage, target, opts.componentConfig); err != nil {
			return err
		}
	}
	return publishStagedSource(ctx, stage, target, spec, &opts)
}

func publishStagedSource(ctx context.Context, stage, target string, spec *schema.VendorComponentSource, opts *vendorSourceOptions) error {
	migrate := false
	var forced *Target
	if opts.policy == verifiedCheckout {
		if opts.force && !opts.checkout.IsWorkdir {
			forced = opts.checkout
		}
		if err := rejectCheckoutReceipts(stage); err != nil {
			return err
		}
		var err error
		migrate, err = checkCheckoutWorkdir(opts.checkout, opts.stack, spec, opts.force)
		if err != nil {
			return err
		}
	}
	if opts.metadata != nil {
		if err := opts.metadata(stage); err != nil {
			return err
		}
	}
	publication := sourcePublication{stage: stage, target: target, policy: opts.policy, rename: os.Rename, repairGeneratedReceipt: opts.repairGeneratedReceipt}
	if migrate {
		return publication.replaceLegacyWorkdir(ctx)
	}
	return publication.refresh(ctx, opts.componentConfig, forced)
}

// generatedBackendFile is the backend configuration Atmos writes into the module root.
const generatedBackendFile = "backend.tf.json"

// yieldGeneratedBackend drops the backend file a source ships in a module root when Atmos generates
// that file, so the stack's backend wins as it always has. The staged copy is removed before the
// ownership inventory is taken: the path is never recorded as source-owned, a refresh neither
// replaces nor removes the generated backend, and a copy recorded by an earlier refresh is removed as
// obsolete. Every other source file keeps its ownership checks. A directory at that path cannot be
// replaced by the generated file, so it still fails before publication.
func yieldGeneratedBackend(ctx context.Context, config *schema.AtmosConfiguration, stage, target string, componentConfig map[string]any) error {
	if config == nil || !schema.GenerateBackendFileForSection(config, componentConfig) {
		return nil
	}
	seen := map[string]bool{}
	for _, root := range moduleRoots(target, componentConfig) {
		rel, err := filepath.Rel(target, root)
		if err != nil || seen[rel] {
			continue
		}
		seen[rel] = true
		shipped := filepath.Join(stage, rel, generatedBackendFile)
		// Only a path that exists in the staged source is shipped. A module root that is absent, or
		// is a file in this source (ENOTDIR), ships nothing there.
		info, err := os.Lstat(shipped)
		if err != nil {
			continue
		}
		name := filepath.ToSlash(filepath.Join(rel, generatedBackendFile))
		if info.IsDir() {
			return fmt.Errorf("%w: source ships a directory at %s, where Atmos generates the backend file because components.terraform.auto_generate_backend_file is enabled; exclude it with source.excluded_paths or disable backend generation",
				errUtils.ErrSourceCopyFailed, name)
		}
		if err := os.Remove(shipped); err != nil {
			return fmt.Errorf("%w: drop shipped %s: %w", errUtils.ErrSourceCopyFailed, name, err)
		}
		warnShippedBackendReplaced(ctx, name)
	}
	return nil
}

type sourceRename func(string, string) error

// publishSource updates source files in place. The component directory and runtime files
// never move. Every touched source file is journaled until publication succeeds.
func publishSource(ctx context.Context, stage, target string, config map[string]any, rename sourceRename) error {
	publication := sourcePublication{stage: stage, target: target, rename: rename, policy: terraformRuntime}
	return publication.refresh(ctx, config, nil)
}

func (p *sourcePublication) refresh(ctx context.Context, config map[string]any, forced *Target) error {
	stage, target := p.stage, p.target
	next, err := sourceInventory(stage)
	if err != nil {
		return err
	}
	previous, err := p.previousFiles(forced, next)
	if err != nil {
		return err
	}
	protected, err := p.runtimeProtection(config, next)
	if err != nil {
		return err
	}
	changes, incoming, err := sourceChanges(stage, target, next, previous, protected)
	if err != nil {
		return err
	}
	changes, err = prepareSourceReceipts(stage, target, next, changes, incoming)
	if err != nil {
		return err
	}
	return p.commit(ctx, changes, incoming)
}

// Only Terraform protects runtime paths and probes for live state locks.
func (p *sourcePublication) runtimeProtection(config map[string]any, next sourceFiles) (map[string]bool, error) {
	if p.policy != terraformRuntime {
		return nil, nil
	}
	if err := rejectActiveStateLock(p.target); err != nil {
		return nil, err
	}
	protected := runtimePaths(p.target, config)
	return protected, rejectLegacyResources(p.target, next, protected, hostGeneratedFiles(p.target, moduleRoots(p.target, config)))
}

func (p *sourcePublication) commit(ctx context.Context, changes []string, incoming map[string]bool) error {
	backup, err := os.MkdirTemp(filepath.Dir(p.target), ".atmos-source-rollback-")
	if err != nil {
		return fmt.Errorf("%w: create private backup before refresh: %w", errUtils.ErrSourceCopyFailed, err)
	}
	p.backup = backup
	return p.publish(ctx, changes, incoming)
}

// Without a receipt, neither metadata nor a source stamp proves ownership of a
// removed file. Refuse to bless stale configuration; let the caller reconcile it.
// Every Terraform configuration file absent from the incoming source counts, except
// runtime files and the files Atmos itself writes into the workdir on every run.
func rejectLegacyResources(target string, next sourceFiles, protected, generated map[string]bool) error {
	if _, err := os.Lstat(filepath.Join(target, sourceFilesManifest)); !os.IsNotExist(err) {
		return err
	}
	incoming := make(map[string]bool, len(next.Files))
	for _, name := range next.Files {
		incoming[name] = true
	}
	err := filepath.WalkDir(target, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(target, path)
		if err != nil {
			return err
		}
		relative = filepath.ToSlash(relative)
		if protectedRuntimePath(path, relative, protected) {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !staleLegacyFile(entry, relative, incoming, generated) {
			return nil
		}
		return fmt.Errorf("%w: legacy workdir %s has no source ownership receipt and contains %s absent from the incoming source; inspect this file and move it outside the workdir or remove it if obsolete, then retry", errUtils.ErrSourceCopyFailed, target, relative)
	})
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// hostWorkdirFiles are Terraform files Atmos generates in a component workdir on every run.
var hostWorkdirFiles = map[string]bool{"backend.tf.json": true, "providers_override.tf.json": true}

// generatedFilesManifest lists, per module root, the files a configuration provider generated.
const generatedFilesManifest = ".atmos/generated-files.json"

// staleLegacyFile reports a Terraform configuration file that the incoming source no longer has
// and that Atmos did not write into the workdir itself.
func staleLegacyFile(entry fs.DirEntry, relative string, incoming, generated map[string]bool) bool {
	if entry.IsDir() || !terraformConfigurationFile(entry.Name()) {
		return false
	}
	return !incoming[relative] && !generated[relative] && !hostWorkdirFiles[entry.Name()]
}

func terraformConfigurationFile(name string) bool {
	return strings.HasSuffix(name, ".tf") || strings.HasSuffix(name, ".tf.json")
}

// matchesRecordedDigest reports whether path is a regular file whose bytes hash to the digest the
// generated-files manifest recorded.
func matchesRecordedDigest(path, digest string) bool {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]) == digest
}

// hostGeneratedFiles returns the target-relative paths of files recorded as generated in each
// module root and still holding the recorded bytes. An unreadable manifest records nothing, so its
// files are inspected like any other.
func hostGeneratedFiles(target string, roots []string) map[string]bool {
	generated := map[string]bool{}
	for _, root := range roots {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(generatedFilesManifest)))
		if err != nil {
			continue
		}
		var recorded struct {
			Files map[string]string `json:"files"`
		}
		if json.Unmarshal(data, &recorded) != nil {
			continue
		}
		for name, digest := range recorded.Files {
			path := filepath.Join(root, filepath.FromSlash(name))
			// A file that no longer holds the recorded bytes was changed after the host wrote it, so
			// the exemption does not apply and the legacy guard inspects it like any other file.
			if !matchesRecordedDigest(path, digest) {
				continue
			}
			relative, err := filepath.Rel(target, path)
			if err == nil && filepath.IsLocal(relative) {
				generated[filepath.ToSlash(relative)] = true
			}
		}
	}
	return generated
}

func readSourceInventory(target string) (sourceFiles, error) {
	previous := sourceFiles{}
	data, err := os.ReadFile(filepath.Join(target, sourceFilesManifest))
	if os.IsNotExist(err) {
		return previous, nil
	}
	if err != nil {
		return previous, fmt.Errorf("%w: read source ownership: %w", errUtils.ErrSourceCopyFailed, err)
	}
	if err := json.Unmarshal(data, &previous); err != nil {
		return previous, fmt.Errorf("%w: read source ownership: %w", errUtils.ErrSourceCopyFailed, err)
	}
	for _, name := range previous.Files {
		if !safeSourceRelative(name) {
			return previous, fmt.Errorf("%w: invalid source ownership path %q", errUtils.ErrSourceCopyFailed, name)
		}
	}
	return previous, nil
}

func sourceChanges(stage, target string, next, previous sourceFiles, protected map[string]bool) ([]string, map[string]bool, error) {
	owned := make(map[string]bool, len(previous.Files))
	incoming := make(map[string]bool, len(previous.Files)+len(next.Files))
	for _, name := range previous.Files {
		owned[name], incoming[name] = true, false
	}
	for _, name := range next.Files {
		incoming[name] = true
	}
	var changes []string
	for name, install := range incoming {
		change, err := sourceChange(stage, target, name, sourceChangeFlags{install: install, owned: owned[name]}, protected)
		if err != nil {
			return nil, nil, err
		}
		if change {
			changes = append(changes, name)
		}
	}
	sort.Slice(changes, func(i, j int) bool {
		if incoming[changes[i]] != incoming[changes[j]] {
			return !incoming[changes[i]]
		}
		return changes[i] < changes[j]
	})
	return changes, incoming, nil
}

// Legacy directories lack ownership receipts. Terraform configuration is source;
// other existing files must match the incoming bytes before adopting them.
func validateUnownedIncoming(stage, target, name string, terraform bool) error {
	path := filepath.Join(target, name)
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%w: source path conflicts with existing non-file %s", errUtils.ErrSourceCopyFailed, name)
	}
	if terraform && (strings.HasSuffix(name, ".tf") || strings.HasSuffix(name, ".tf.json")) {
		return nil
	}
	old, oldErr := os.ReadFile(path)
	fresh, freshErr := os.ReadFile(filepath.Join(stage, name))
	if oldErr != nil || freshErr != nil || string(old) != string(fresh) {
		return fmt.Errorf("%w: cannot establish ownership of existing file %s", errUtils.ErrSourceCopyFailed, name)
	}
	return nil
}

func prepareSourceReceipts(stage, target string, next sourceFiles, changes []string, incoming map[string]bool) ([]string, error) {
	encoded, err := json.Marshal(next)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(stage, ".atmos"), TargetDirPermissions); err != nil {
		return nil, err
	}
	// #nosec G306 -- ownership receipt contains source-relative filenames, not credentials.
	if err := os.WriteFile(filepath.Join(stage, sourceFilesManifest), encoded, provenanceFilePermissions); err != nil {
		return nil, err
	}
	// Include receipts in the source journal, never metadata-lock sidecars.
	for _, name := range []string{sourceFilesManifest, ".atmos/metadata.json", ".atmos/source.json"} {
		if _, err := os.Stat(filepath.Join(stage, name)); os.IsNotExist(err) {
			continue
		} else if err != nil {
			return nil, err
		}
		if err := rejectSourceSymlinkAncestors(target, name); err != nil {
			return nil, err
		}
		incoming[name] = true
		changes = append(changes, name)
	}
	return changes, nil
}

func sourceInventory(root string) (sourceFiles, error) {
	inventory := sourceFiles{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == ".atmos/metadata.json" || rel == ".atmos/metadata.json.lock" || rel == ".atmos/source.json" {
			return nil
		}
		if rel == sourceFilesManifest {
			return fmt.Errorf("%w: source contains reserved ownership manifest %s", errUtils.ErrSourceCopyFailed, rel)
		}
		inventory.Files = append(inventory.Files, rel)
		return nil
	})
	return inventory, err
}

// The safeSourceRelative check accepts only canonical, slash-separated paths that stay inside the target.
// Requiring filepath.IsLocal also rejects volume-qualified names such as "C:state" and reserved device names
// on Windows, where joining them to the target would address an alternate data stream or device.
func safeSourceRelative(name string) bool {
	return name != "" && name != "." && !filepath.IsAbs(name) && filepath.IsLocal(name) && filepath.ToSlash(filepath.Clean(name)) == name && name != ".." && !strings.HasPrefix(name, "../")
}

func rejectSourceSymlinkAncestors(target, relative string) error {
	for path := filepath.Join(target, filepath.Dir(relative)); ; path = filepath.Dir(path) {
		if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: source destination traverses symlink %s", errUtils.ErrSourceCopyFailed, path)
		}
		if path == filepath.Clean(target) {
			return nil
		}
		if filepath.Dir(path) == path {
			return fmt.Errorf("%w: source destination escaped target", errUtils.ErrSourceCopyFailed)
		}
	}
}

func rejectActiveStateLock(target string) error {
	err := filepath.WalkDir(target, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.HasSuffix(entry.Name(), ".lock.info") {
			return fmt.Errorf("%w: active Terraform state lock %s", errUtils.ErrSourceCopyFailed, path)
		}
		return nil
	})
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// runtimePaths accounts for nested module roots and custom local backend locations.
func runtimePaths(target string, config map[string]any) map[string]bool {
	protected := map[string]bool{}
	for _, root := range moduleRoots(target, config) {
		for _, name := range []string{".terraform", "terraform.tfstate", "terraform.tfstate.backup", "terraform.tfstate.d"} {
			protected[filepath.Join(root, name)] = true
		}
		protectLocalBackendPaths(protected, root, config)
	}
	return protected
}

// moduleRoots lists every directory Terraform may run in under target: the target itself, the
// component name and the metadata.component subpath joined onto it, and an already-resolved
// workdir path. The subpath candidates are included before they exist, because refresh runs
// before the module root is resolved against the downloaded tree.
func moduleRoots(target string, config map[string]any) []string {
	roots := []string{target}
	candidates := []string{extractComponentName(config)}
	if metadata, ok := config["metadata"].(map[string]any); ok {
		subpath, _ := metadata["component"].(string)
		candidates = append(candidates, subpath)
		moduleSubdir, _ := metadata["source_subdir"].(string)
		candidates = append(candidates, moduleSubdir)
	}
	for _, candidate := range candidates {
		if candidate != "" && filepath.IsLocal(candidate) {
			roots = append(roots, filepath.Join(target, candidate))
		}
	}
	if resolved, ok := config[workdir.WorkdirPathKey].(string); ok && resolved != "" && isWithinBase(resolved, target) {
		roots = append(roots, filepath.Clean(resolved))
	}
	return roots
}

// protectLocalBackendPaths marks custom local backend locations as runtime-owned. The state reader
// accepts both the flat form (backend.path) and the nested form (backend.local.path), so both are
// protected here.
func protectLocalBackendPaths(protected map[string]bool, root string, config map[string]any) {
	backend, _ := config["backend"].(map[string]any)
	local, _ := backend["local"].(map[string]any)
	for _, section := range []map[string]any{backend, local} {
		for _, key := range []string{"path", "workspace_dir"} {
			value, ok := section[key].(string)
			if !ok || value == "" {
				continue
			}
			path := value
			if !filepath.IsAbs(path) {
				path = filepath.Join(root, path)
			}
			protected[filepath.Clean(path)] = true
			if key == "path" {
				protected[filepath.Clean(path)+".backup"] = true
			}
		}
	}
}

func runtimeOwned(path, relative string, protected map[string]bool) (bool, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		// An absent destination under a protected runtime root (local state, .terraform, a configured
		// backend path) is still runtime-owned: installing a source file there would plant initial state.
		// An absent provider lock file is not under such a root, so it still reaches installation.
		return underProtectedRoot(path, protected), nil
	} else if err != nil {
		return false, err
	}
	if protectedRuntimePath(path, relative, protected) {
		return true, nil
	}
	state, err := isTerraformState(path)
	if info.Mode()&os.ModeSymlink != 0 && os.IsNotExist(err) {
		return false, nil
	}
	if err != nil || state {
		return state, err
	}
	return isTerraformPlan(path), nil
}

func protectedRuntimePath(path, relative string, protected map[string]bool) bool {
	if underProtectedRoot(path, protected) {
		return true
	}
	return strings.HasSuffix(strings.ToLower(filepath.Base(path)), ".terraform.lock.hcl") ||
		strings.EqualFold(relative, ".atmos/metadata.json") || strings.EqualFold(relative, ".atmos/source.json")
}

// underProtectedRoot reports whether path is a protected runtime root or lies beneath one.
func underProtectedRoot(path string, protected map[string]bool) bool {
	path = strings.ToLower(path)
	for root := range protected {
		root = strings.ToLower(root)
		if path == root || strings.HasPrefix(path, root+string(filepath.Separator)) {
			return true
		}
	}
	return false
}
