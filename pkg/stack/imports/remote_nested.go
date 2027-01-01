package imports

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/hashicorp/go-getter"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/auth/broker"
	"github.com/cloudposse/atmos/pkg/downloader"
	"github.com/cloudposse/atmos/pkg/duration"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/policy/guard"
	"github.com/cloudposse/atmos/pkg/schema"
)

const sourceReadyFilePerm = 0o600

// sourceReadyFileName marks a cached source clone as complete. Its JSON contents
// (sourceMetadata) record when the clone was last refreshed, enabling TTL-based reuse
// across runs. Its presence (and freshness) is the existence check for a cached clone.
const sourceReadyFileName = ".atmos-source-ready"

// sourceMetadata is persisted at the root of a cached source clone. It intentionally
// mirrors the UpdatedAt/SourceURI shape used by source provisioning's workdir metadata,
// but is kept local to avoid coupling the imports package to the provisioner. The TTL
// expiry decision itself is shared via duration.IsExpired.
type sourceMetadata struct {
	SourceURI string    `json:"source_uri"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ResolveNested fetches a remote import and returns all local stack files it resolves to,
// preserving remote source context when nested imports should resolve remotely.
//
// The cached source clone is refreshed on every invocation (no cross-run reuse); use
// ResolveRemoteImportNested with a TTL when cross-run cache reuse is desired.
func (r *RemoteImporter) ResolveNested(uri, nestedImports string) ([]RemoteImportMatch, error) {
	defer perf.Track(nil, "imports.RemoteImporter.ResolveNested")()

	return r.resolveNested(uri, nestedImports, "")
}

// resolveNested is the ttl-aware implementation behind ResolveNested. The ttl controls
// cross-run reuse of the cloned source repo (see ensureSourceDir).
func (r *RemoteImporter) resolveNested(uri, nestedImports, ttl string) (result []RemoteImportMatch, resultErr error) {
	if err := guard.Source(context.Background(), "import", uri, ""); err != nil {
		return nil, err
	}
	defer func() {
		if resultErr == nil {
			for _, match := range result {
				guard.RegisterRemote(match.Path, uri)
				if match.BasePath != "" {
					guard.RegisterRemote(match.BasePath, uri)
				}
			}
		}
	}()
	return r.resolveNestedUnguarded(uri, nestedImports, ttl)
}

// resolveNestedUnguarded resolves a remote import honoring its nested_imports mode without the
// source-policy guard. In "remote" mode the import must be a Git or oci:// source with a "//" path that
// contains the stack base path, so nested imports can resolve from the remote source.
func (r *RemoteImporter) resolveNestedUnguarded(uri, nestedImports, ttl string) (result []RemoteImportMatch, resultErr error) {
	defer perf.Track(nil, "imports.RemoteImporter.resolveNested")()

	if nestedImports == "" || nestedImports == schema.StackImportNestedImportsLocal {
		return r.resolve(uri, ttl)
	}
	if nestedImports != schema.StackImportNestedImportsRemote {
		return nil, errUtils.Build(errUtils.ErrInvalidImport).
			WithExplanation("nested_imports must be either 'local' or 'remote'").
			WithContext("nested_imports", nestedImports).
			Err()
	}
	if !IsRemote(uri) {
		return nil, errUtils.Build(errUtils.ErrInvalidRemoteImport).
			WithExplanation("URI is not a remote URL").
			WithContext("uri", uri).
			Err()
	}
	if !IsOCIURI(uri) && !IsGitURI(uri) {
		return nil, errUtils.Build(errUtils.ErrInvalidRemoteImport).
			WithExplanation("nested_imports: remote requires a git/go-getter or oci:// source with a subdirectory path").
			WithContext("uri", uri).
			Err()
	}

	sourceURI, subdir := getter.SourceDirSubdir(uri)
	if subdir == "" {
		return nil, errUtils.Build(errUtils.ErrInvalidRemoteImport).
			WithExplanation("nested_imports: remote requires a git/go-getter or oci:// source with a subdirectory path").
			WithContext("uri", uri).
			Err()
	}

	cacheKey := uri + "|nested_imports=remote"
	if matches, ok := r.cachedMatches(cacheKey); ok {
		return matches, nil
	}

	matches, err := r.resolveSourceSubdirWithRemoteBase(uri, sourceURI, subdir, ttl)
	if err != nil {
		return nil, err
	}
	r.storeMatches(cacheKey, matches)
	return matches, nil
}

// resolveSourceSubdirWithRemoteBase resolves a Git or oci:// subdirectory import in place from the shared
// source directory, returning each file with the remote stack base path inferred from the import path.
func (r *RemoteImporter) resolveSourceSubdirWithRemoteBase(originalURI, sourceURI, subdir, ttl string) ([]RemoteImportMatch, error) {
	sourceRoot, err := r.ensureSourceDir(sourceURI, ttl)
	if err != nil {
		return nil, err
	}

	remoteBasePath, err := inferRemoteStackBasePath(sourceRoot, subdir, r.remoteStacksBasePath())
	if err != nil {
		return nil, err
	}

	files, err := resolveStackFiles(sourceRoot, subdir)
	if err != nil {
		return nil, err
	}

	matches := make([]RemoteImportMatch, 0, len(files))
	for _, file := range files {
		rel, err := filepath.Rel(sourceRoot, file)
		if err != nil {
			return nil, err
		}
		key := originalURI + "#" + filepath.ToSlash(rel)
		matches = append(matches, RemoteImportMatch{Path: file, Key: key, BasePath: remoteBasePath})
	}

	return matches, nil
}

// ensureSourceDir clones a remote source repo once and returns the local path to the
// cached clone, shared by every subdir import of that repo.
//
// Reuse policy:
//   - Within a run: a source already resolved in this process is reused unconditionally
//     (regardless of ttl). This is the always-on dedup that collapses N subdir imports
//     of one repo into a single clone; the global importer means it spans both
//     describe-affected passes in one process.
//   - Across runs: the current cached version is reused only when ttl is set and the
//     version is still fresh per its recorded UpdatedAt. With no ttl, the clone is
//     re-fetched once per run (mutable refs like `main` stay fresh) while still deduped
//     within the run.
//
// A run keeps the version it resolved for the rest of the run. A refresh in another
// process publishes a new version and leaves the resolved one in place (see
// sourceVersions), so the returned files stay readable.
//
// The clone is fetched from the detected URL, which may carry an injected token, but the cache
// directory name, the in-process dedup key, the ready marker and the clone's remote URL all use
// the same URL without credentials, so no token is stored in the cache.
func (r *RemoteImporter) ensureSourceDir(sourceURI, ttl string) (string, error) {
	// OCI sources authenticate through go-containerregistry (docker keychain, ghcr.io token), never
	// through the git/GitHub credential brokers or the git detector, so they skip that setup.
	if !IsOCIURI(sourceURI) {
		sourceURI = r.prepareGitSource(sourceURI)
	}
	src := cachedSource{fetchURI: sourceURI, cacheURI: downloader.StripURLCredentials(sourceURI)}
	return r.reuseOrFetchSourceDir(src, ttl)
}

// cachedSource is a remote source repo cached by ensureSourceDir.
type cachedSource struct {
	// fetchURI is the URL the clone is fetched from. It may carry credentials.
	fetchURI string
	// cacheURI is fetchURI without credentials. It names the cache directory and is the only form
	// written to disk.
	cacheURI string
}

// prepareGitSource provisions credentials for a git source and returns the detected source URI.
func (r *RemoteImporter) prepareGitSource(sourceURI string) string {
	// Provision ambient credential brokers (e.g. Atmos Pro github/sts) before the eager detect below.
	// detectGitSource runs CustomGitDetector.Detect directly — not through the downloader — so unlike
	// downloader.Fetch it does not itself trigger the broker. Without provisioning here, the detector
	// runs before the broker has exported its GIT_CONFIG_* insteadOf rewrite into the process env,
	// misses the rewrite, and injects the ambient GITHUB_TOKEN — shadowing the minted least-privilege
	// token and 404ing a cross-repo import. EnsureCredentials is process-once and gated (CI + config).
	if r.atmosConfig != nil {
		broker.EnsureCredentials(context.Background(), r.atmosConfig)
	}

	return r.detectGitSource(sourceURI)
}

// reuseOrFetchSourceDir returns the version of the source pinned by this run, or the current cached
// version while its ttl is fresh, and fetches a new version otherwise. The returned version is pinned for
// the rest of the run and leased by it, so no other process removes it while the run lasts.
func (r *RemoteImporter) reuseOrFetchSourceDir(src cachedSource, ttl string) (string, error) {
	r.sourceMu.Lock()
	defer r.sourceMu.Unlock()

	// Within-run dedup: already resolved this process -> reuse, ignoring TTL.
	if dir, ok := r.sourceDirs[src.cacheURI]; ok {
		if _, err := os.Stat(dir); err == nil {
			return dir, nil
		}
	}

	// Cross-run reuse: only when a TTL is configured and the current version is fresh.
	versions := newSourceVersions(r.cache.BaseDir(), src.cacheURI)
	dir, lease, err := versions.acquireCurrent(ttl)
	if err != nil {
		return "", err
	}
	if dir == "" {
		if dir, lease, err = r.fetchSourceVersion(src, versions); err != nil {
			return "", err
		}
	}
	r.sourceDirs[src.cacheURI] = dir
	r.sourceLeases = append(r.sourceLeases, lease)
	return dir, nil
}

// releaseSourceLeases removes the leases this importer holds, so other processes may remove the versions
// it used. The caller holds sourceMu.
func (r *RemoteImporter) releaseSourceLeases() {
	for _, lease := range r.sourceLeases {
		releaseSourceLease(lease)
	}
	r.sourceLeases = nil
}

// sourceCacheFresh reports whether a cached version at destDir may be reused across
// runs. With no ttl, cross-run reuse is disabled (always refresh). With a ttl, the
// recorded UpdatedAt is checked against it via the shared duration.IsExpired helper.
func sourceCacheFresh(destDir, ttl string) bool {
	if ttl == "" {
		return false
	}
	meta, err := readSourceMetadata(destDir)
	if err != nil {
		return false
	}
	expired, err := duration.IsExpired(meta.UpdatedAt, ttl)
	if err != nil || expired {
		return false
	}
	return true
}

// writeSourceMetadata records the source URI, without credentials, and the current time in the
// ready marker.
func writeSourceMetadata(dir, sourceURI string) error {
	meta := sourceMetadata{SourceURI: downloader.StripURLCredentials(sourceURI), UpdatedAt: time.Now()}
	data, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, sourceReadyFileName), data, sourceReadyFilePerm)
}

// readSourceMetadata reads the ready marker. A missing marker, or a legacy plain-text
// marker (pre-TTL) that fails to parse or carries no timestamp, returns an error so
// the caller treats the clone as not reusable across runs.
func readSourceMetadata(dir string) (*sourceMetadata, error) {
	data, err := os.ReadFile(filepath.Join(dir, sourceReadyFileName))
	if err != nil {
		return nil, err
	}
	var meta sourceMetadata
	if err := json.Unmarshal(data, &meta); err != nil {
		return nil, err
	}
	if meta.UpdatedAt.IsZero() {
		return nil, errUtils.Build(errUtils.ErrInvalidRemoteImport).
			WithExplanation("cached source metadata is missing a timestamp").
			Err()
	}
	return &meta, nil
}

func (r *RemoteImporter) remoteStacksBasePath() string {
	if r.atmosConfig == nil || r.atmosConfig.Stacks.BasePath == "" {
		return "stacks"
	}
	return r.atmosConfig.Stacks.BasePath
}

func inferRemoteStackBasePath(sourceRoot, subdir, stacksBasePath string) (string, error) {
	cleanSubdir, err := cleanRemoteSubdir(subdir)
	if err != nil {
		return "", err
	}
	cleanBase := filepath.ToSlash(filepath.Clean(filepath.FromSlash(strings.TrimPrefix(stacksBasePath, "./"))))
	if cleanBase == "." || cleanBase == "" {
		return sourceRoot, nil
	}

	subdirParts := strings.Split(cleanSubdir, "/")
	baseParts := strings.Split(cleanBase, "/")
	for i := 0; i+len(baseParts) <= len(subdirParts); i++ {
		if samePathParts(subdirParts[i:i+len(baseParts)], baseParts) {
			return filepath.Join(sourceRoot, filepath.FromSlash(strings.Join(subdirParts[:i+len(baseParts)], "/"))), nil
		}
	}

	return "", errUtils.Build(errUtils.ErrInvalidRemoteImport).
		WithExplanation("remote import uses nested_imports: remote, but Atmos could not infer the remote stack base path from the import path").
		WithContext("subdir", cleanSubdir).
		WithContext("stacks_base_path", cleanBase).
		Err()
}

func samePathParts(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

// ResolveRemoteImportNested is a convenience function that uses the global importer.
// The ttl controls cross-run reuse of the cloned source repo for git subdir imports
// (see ensureSourceDir); an empty ttl refreshes the clone once per invocation.
func ResolveRemoteImportNested(atmosConfig *schema.AtmosConfiguration, uri, nestedImports, ttl string) ([]RemoteImportMatch, error) {
	defer perf.Track(atmosConfig, "imports.ResolveRemoteImportNested")()

	importer, err := getGlobalImporter(atmosConfig)
	if err != nil {
		return nil, err
	}
	return importer.resolveNested(uri, nestedImports, ttl)
}
