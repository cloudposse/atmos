package registry

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/cloudposse/atmos/pkg/filesystem"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/xdg"
)

const (
	identityDirMode  = 0o700
	identityFileMode = 0o600
)

// Index only the names and identities needed for offline lookup. Empty values
// represent ambiguous names, exactly as they do for lookup in the live index.
func (ur *URLRegistry) identities() map[string]string {
	names := make(map[string]string)
	for id, tool := range ur.indexCache {
		for _, name := range []string{tool.Name, tool.RepoName} {
			if prior, exists := names[name]; exists && prior != id {
				names[name] = ""
			} else {
				names[name] = id
			}
		}
	}
	return names
}

func (ur *URLRegistry) resolveIndexedName(names map[string]string, name string) (string, string, error) {
	id, ok := names[name]
	if !ok {
		return "", "", ErrToolNotFound
	}
	if id == "" {
		return "", "", fmt.Errorf("%w: ambiguous Aqua short name %q in %s", ErrInvalidToolSpec, name, ur.baseURL)
	}
	owner, repo, _ := strings.Cut(id, "/")
	return owner, repo, nil
}

func (ur *URLRegistry) identityPath() string {
	dir := xdg.LookupXDGCacheDir("toolchain/aqua-identities")
	return filepath.Join(dir, fmt.Sprintf("%x.json", sha256.Sum256([]byte(ur.baseURL))))
}

func (ur *URLRegistry) saveIdentities() error {
	path := ur.identityPath()
	if err := os.MkdirAll(filepath.Dir(path), identityDirMode); err != nil {
		return err
	}
	data, err := json.Marshal(ur.identities())
	if err != nil {
		return err
	}
	return filesystem.NewOSFileSystem().WriteFileAtomic(path, data, identityFileMode)
}

// ResolveCachedShortName consults only the last successful index for this URL and revision.
func (ur *URLRegistry) ResolveCachedShortName(name string) (string, string, error) {
	defer perf.Track(nil, "registry.URLRegistry.ResolveCachedShortName")()
	if !strings.HasSuffix(ur.baseURL, ".yaml") && !strings.HasSuffix(ur.baseURL, ".yml") {
		// Directory sources serve fully qualified IDs and do not publish a shorthand index.
		return "", "", ErrToolNotFound
	}
	path := ur.identityPath()
	data, err := os.ReadFile(path)
	if err != nil {
		return "", "", fmt.Errorf("%w: %w", ErrCatalogUnavailableOffline, err)
	}
	var names map[string]string
	if err := json.Unmarshal(data, &names); err != nil || names == nil {
		return "", "", fmt.Errorf("%w: invalid cached Aqua identities in %s", ErrCatalogUnavailableOffline, path)
	}
	id := names[name]
	if id != "" && !ValidAquaPackageID(id) {
		return "", "", fmt.Errorf("%w: invalid cached Aqua identity %q", ErrCatalogUnavailableOffline, id)
	}
	return ur.resolveIndexedName(names, name)
}
