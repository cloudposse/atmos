package registry

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/xdg"
)

const (
	// MiseCacheSubdir holds the downloaded source archives under the Atmos XDG cache root.
	MiseCacheSubdir      = "mise-registries"
	miseManifestExt      = ".toml"
	miseCachePermissions = 0o700
	miseDownloadLimit    = 96 << 20
	miseCacheTTL         = 24 * time.Hour
	miseDownloadTimeout  = 45 * time.Second
)

func readMiseArchive(r io.Reader) (*miseCatalog, error) {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	tr := tar.NewReader(io.LimitReader(gz, 512<<20))
	c := newMiseCatalog()
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		if err := c.addArchiveManifest(h, tr); err != nil {
			return nil, err
		}
	}
	if len(c.entries) == 0 {
		return nil, fmt.Errorf("%w: mise registry contains no TOML entries", ErrNoPackagesInRegistry)
	}
	return c, nil
}

func loadMiseSource(cfg *schema.ToolchainRegistry) (*miseCatalog, error) {
	return readMiseSource(cfg, false)
}

func readMiseSource(cfg *schema.ToolchainRegistry, offline bool) (*miseCatalog, error) {
	if cfg.Source == "" && cfg.Ref == "" {
		return readMiseSnapshot()
	}
	source := cfg.Source
	if source == "" {
		source = defaultMiseSource
	}
	if !strings.Contains(source, "://") || strings.HasPrefix(source, "file://") {
		return readLocalMiseSource(source, cfg.Ref)
	}
	source, err := miseArchiveURL(source, cfg.Ref)
	if err != nil {
		return nil, err
	}
	return readRemoteMiseSource(source, offline)
}

func readLocalMiseSource(source, ref string) (*miseCatalog, error) {
	if ref != "" {
		return nil, fmt.Errorf("%w: local mise registry cannot specify ref", ErrRegistryConfiguration)
	}
	dir := strings.TrimPrefix(source, "file://")
	if st, err := os.Stat(filepath.Join(dir, "registry")); err == nil && st.IsDir() {
		dir = filepath.Join(dir, "registry")
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	c := newMiseCatalog()
	for _, f := range files {
		if f.IsDir() || filepath.Ext(f.Name()) != miseManifestExt {
			continue
		}
		if err := c.addLocalManifest(dir, f); err != nil {
			return nil, err
		}
	}
	return c, nil
}

func (c *miseCatalog) addLocalManifest(dir string, f os.DirEntry) error {
	info, err := f.Info()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > manifestLimit {
		return fmt.Errorf("%w: invalid mise manifest %s", ErrRegistryParse, f.Name())
	}
	b, err := os.ReadFile(filepath.Join(dir, f.Name()))
	if err != nil {
		return err
	}
	return c.add(strings.TrimSuffix(f.Name(), miseManifestExt), b)
}

func miseArchiveURL(source, ref string) (string, error) {
	u, err := url.Parse(source)
	if err != nil {
		return "", err
	}
	if u.Host == "github.com" && miseID.MatchString(strings.Trim(u.Path, "/")) {
		if ref == "" {
			ref = "main"
		}
		source = "https://codeload.github.com/" + strings.Trim(u.Path, "/") + "/tar.gz/" + url.PathEscape(ref)
	} else if ref != "" {
		return "", fmt.Errorf("%w: mise ref requires a GitHub repository source", ErrRegistryConfiguration)
	}
	return source, nil
}

func readRemoteMiseSource(source string, offline bool) (*miseCatalog, error) {
	dir, err := xdg.GetXDGCacheDir(MiseCacheSubdir, miseCachePermissions)
	if err != nil {
		return nil, err
	}
	cache := filepath.Join(dir, fmt.Sprintf("%x.tar.gz", sha256.Sum256([]byte(source))))

	if offline {
		c, err := readCachedMiseArchive(cache)
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrCatalogUnavailableOffline
		}
		return c, err
	}
	if st, err := os.Stat(cache); err == nil && time.Since(st.ModTime()) < miseCacheTTL {
		return readCachedMiseArchive(cache)
	}
	return fetchMiseArchive(source, cache)
}

func readCachedMiseArchive(cache string) (*miseCatalog, error) {
	f, err := os.Open(cache)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return readMiseArchive(f)
}

func fetchMiseArchive(source, cache string) (*miseCatalog, error) {
	client := http.Client{Timeout: miseDownloadTimeout}
	resp, err := client.Get(source)
	if err != nil {
		if c, cacheErr := readCachedMiseArchive(cache); cacheErr == nil {
			return c, nil
		}
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= http.StatusInternalServerError {
		if c, cacheErr := readCachedMiseArchive(cache); cacheErr == nil {
			return c, nil
		}
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: mise registry %s: HTTP %d", ErrHTTPRequest, source, resp.StatusCode)
	}
	return cacheMiseArchive(resp.Body, cache)
}

func cacheMiseArchive(body io.Reader, cache string) (*miseCatalog, error) {
	f, err := os.CreateTemp(filepath.Dir(cache), "download-")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	n, err := io.Copy(f, io.LimitReader(body, miseDownloadLimit+1))
	if err != nil {
		return nil, fmt.Errorf("invalid mise registry download (%d bytes): %w", n, err)
	}
	if n > miseDownloadLimit {
		return nil, fmt.Errorf("%w: invalid mise registry download (%d bytes)", ErrRegistryParse, n)
	}
	if _, err = f.Seek(0, 0); err != nil {
		return nil, err
	}
	c, err := readMiseArchive(f)
	if err != nil {
		return nil, err
	}
	if err = f.Close(); err != nil {
		return nil, err
	}
	return c, os.Rename(f.Name(), cache)
}

func (c *miseCatalog) addArchiveManifest(h *tar.Header, tr io.Reader) error {
	if path.Base(path.Dir(h.Name)) != "registry" || path.Ext(h.Name) != miseManifestExt || h.Typeflag != tar.TypeReg {
		return nil
	}
	if h.Size > manifestLimit {
		return fmt.Errorf("%w: oversize mise manifest %s", ErrRegistryParse, h.Name)
	}
	b, err := io.ReadAll(tr)
	if err != nil {
		return err
	}
	return c.add(strings.TrimSuffix(path.Base(h.Name), miseManifestExt), b)
}
