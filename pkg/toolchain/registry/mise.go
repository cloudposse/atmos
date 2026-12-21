package registry

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/Masterminds/semver/v3"
	"github.com/pelletier/go-toml/v2"

	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
)

//go:embed misedata/registry.tar.gz
var miseSnapshot []byte

const (
	defaultMisePriority = 50
	aquaPrefix          = "aqua:"
	misePrefix          = "mise:"
	miseType            = "mise"
	maxVersionKey       = "max_version"
	defaultMiseName     = "mise-public"
	defaultMiseSource   = "https://github.com/jdx/mise"
)

func defaultMiseConfig() schema.ToolchainRegistry {
	return schema.ToolchainRegistry{Name: defaultMiseName, Type: miseType, Priority: defaultMisePriority}
}

const manifestLimit = 256 * 1024

var readMiseSnapshot = sync.OnceValues(func() (*miseCatalog, error) { return readMiseArchive(bytes.NewReader(miseSnapshot)) })

// ErrCatalogUnavailableOffline indicates that registry priority cannot be established from local evidence.
var ErrCatalogUnavailableOffline = errors.New("registry catalog unavailable offline")

var errNoMiseBackend = errors.New("no supported mise backend")

const aquaIDPart = `[A-Za-z0-9_][A-Za-z0-9._-]*`

var (
	miseID        = regexp.MustCompile("^" + aquaIDPart + "/" + aquaIDPart + "$")
	aquaPackageID = regexp.MustCompile("^" + aquaIDPart + "/" + aquaIDPart + "(/" + aquaIDPart + ")?$")
)

// ValidAquaPackageID checks Aqua's owner/repo and owner/repo/package identities.
func ValidAquaPackageID(id string) bool {
	defer perf.Track(nil, "registry.ValidAquaPackageID")()
	return aquaPackageID.MatchString(id)
}

// ValidBackendID checks the owner/repo identifier used by native recipes.
func ValidBackendID(id string) bool {
	defer perf.Track(nil, "registry.ValidBackendID")()
	return miseID.MatchString(id)
}

type miseEntry struct {
	Aliases, OS []string
	Description string
	Backends    []any
}
type miseCatalog struct {
	entries  map[string]miseEntry
	aliases  map[string]string
	byTarget map[string][]string
}

func newMiseCatalog() *miseCatalog {
	return &miseCatalog{map[string]miseEntry{}, map[string]string{}, map[string][]string{}}
}

func (c *miseCatalog) add(name string, data []byte) error {
	var entry miseEntry
	if err := toml.Unmarshal(data, &entry); err != nil {
		return fmt.Errorf("mise entry %s: %w", name, err)
	}
	if len(entry.Backends) == 0 {
		return fmt.Errorf("%w: mise entry %s has no backends", ErrRegistryParse, name)
	}
	c.entries[name] = entry
	for _, a := range entry.Aliases {
		c.aliases[a] = name
	}
	for _, backend := range entry.Backends {
		full, _ := backendInfo(backend)
		if target, ok := strings.CutPrefix(full, aquaPrefix); ok && aquaPackageID.MatchString(target) {
			c.byTarget[target] = append(c.byTarget[target], name)
		}
	}
	return nil
}

type miseRegistry struct {
	config schema.ToolchainRegistry
	load   func() (*miseCatalog, error)
	aqua   func() ToolRegistry
}

func newMiseRegistry(config *schema.ToolchainRegistry) *miseRegistry {
	cfg := *config
	return &miseRegistry{cfg, sync.OnceValues(func() (*miseCatalog, error) { return loadMiseSource(&cfg) }), DefaultRegistry}
}

func backendInfo(raw any) (string, map[string]any) {
	if s, ok := raw.(string); ok {
		return s, nil
	}
	m, _ := raw.(map[string]any)
	s, _ := m["full"].(string)
	return s, m
}

func backendTarget(e *miseEntry, version string) (string, error) {
	platform := runtime.GOOS
	if platform == "darwin" {
		platform = "macos"
	}
	if len(e.OS) > 0 && !slices.Contains(e.OS, platform) {
		var refs []string
		for _, raw := range e.Backends {
			full, _ := backendInfo(raw)
			refs = append(refs, full)
		}
		return "", fmt.Errorf("%w: unsupported mise platform %s (candidates %s)", errNoMiseBackend, platform, strings.Join(refs, ", "))
	}
	var candidates []string
	for _, raw := range e.Backends {
		full, opts := backendInfo(raw)
		candidates = append(candidates, full)
		target, aqua := strings.CutPrefix(full, aquaPrefix)
		if !aqua || !aquaPackageID.MatchString(target) {
			continue
		}
		if !backendPlatformEligible(opts, platform) {
			continue
		}
		if !miseBackendEligible(opts, version) {
			continue
		}
		return target, nil
	}
	return "", fmt.Errorf("%w for %q (candidates %s)", errNoMiseBackend, version, strings.Join(candidates, ", "))
}

func backendPlatformEligible(opts map[string]any, platform string) bool {
	raw, exists := opts["platforms"]
	if !exists {
		return true
	}
	selectors, ok := raw.([]any)
	return ok && misePlatformMatches(selectors, platform, runtime.GOARCH)
}

func misePlatformMatches(selectors []any, platform, arch string) bool {
	switch arch {
	case "amd64":
		arch = "x64"
	case "386":
		arch = "x86"
	case "loong64":
		arch = "loongarch64"
	}
	return len(selectors) == 0 || slices.ContainsFunc(selectors, func(raw any) bool {
		selector, ok := raw.(string)
		if !ok {
			return false
		}
		switch selector {
		case platform, arch, platform + "-" + arch:
			return true
		case "windows-x64", "x64":
			return platform == "windows" && arch == "arm64"
		default:
			return false
		}
	})
}

func miseBackendEligible(opts map[string]any, version string) bool {
	for key := range opts {
		switch key {
		case "full", "options", "platforms", "min_version", maxVersionKey:
		default:
			return false
		}
	}
	if raw, exists := opts["options"]; exists {
		options, ok := raw.(map[string]any)
		if !ok || len(options) > 0 {
			return false
		}
	}
	return miseVersionEligible(opts, version)
}

func miseVersionEligible(opts map[string]any, version string) bool {
	if version == "latest" {
		_, capped := opts[maxVersionKey]
		return !capped
	}
	if version == "" {
		return true
	}
	v, _ := semver.NewVersion(version)
	for _, key := range []string{"min_version", maxVersionKey} {
		if raw, exists := opts[key]; exists && !satisfiesMiseBound(v, key, raw) {
			return false
		}
	}
	return true
}

func satisfiesMiseBound(v *semver.Version, key string, raw any) bool {
	limit, ok := raw.(string)
	if !ok || v == nil {
		return false
	}
	bound, err := semver.NewVersion(limit)
	if err != nil {
		return false
	}
	if key == maxVersionKey {
		return v.LessThan(bound)
	}
	return !v.LessThan(bound)
}

func (r *miseRegistry) resolve(name, version string) (string, error) {
	c, err := r.load()
	if err != nil {
		return "", err
	}
	if _, ok := c.entries[name]; !ok {
		name = c.aliases[name]
	}
	entry, ok := c.entries[name]
	if !ok {
		return "", ErrToolNotFound
	}
	target, err := backendTarget(&entry, version)
	if err != nil {
		return "", fmt.Errorf("mise:%s: %w", name, err)
	}
	return target, nil
}

func (r *miseRegistry) GetTool(owner, repo string) (*Tool, error) {
	defer perf.Track(nil, "registry.miseRegistry.GetTool")()
	return r.GetToolWithVersion(owner, repo, "")
}

func (r *miseRegistry) GetToolWithVersion(owner, repo, v string) (*Tool, error) {
	defer perf.Track(nil, "registry.miseRegistry.GetToolWithVersion")()
	c, err := r.load()
	if err != nil {
		return nil, err
	}
	id := owner + "/" + repo
	eligible := false
	for _, name := range c.byTarget[id] {
		target, err := r.resolve(name, v)
		if err == nil && target == id {
			eligible = true
			break
		}
	}
	if !eligible {
		return nil, ErrToolNotFound
	}
	backend := r.aqua()
	if backend == nil {
		return nil, ErrRegistryNotRegistered
	}
	t, err := backend.GetToolWithVersion(owner, repo, v)
	if err != nil {
		return nil, err
	}
	clone := *t
	clone.Registry = r.config.Name
	clone.BindAquaPackage(id)
	return &clone, nil
}

func (r *miseRegistry) GetLatestVersion(owner, repo string) (string, error) {
	defer perf.Track(nil, "registry.miseRegistry.GetLatestVersion")()
	a := r.aqua()
	if a == nil {
		return "", ErrRegistryNotRegistered
	}
	return a.GetLatestVersion(owner, repo)
}

func (r *miseRegistry) LoadLocalConfig(string) error {
	defer perf.Track(nil, "registry.miseRegistry.LoadLocalConfig")()
	return nil
}

func (r *miseRegistry) Search(ctx context.Context, q string, opts ...SearchOption) ([]*Tool, error) {
	defer perf.Track(nil, "registry.miseRegistry.Search")()
	cfg := SearchConfig{}
	for _, o := range opts {
		o(&cfg)
	}
	return r.rows(ctx, q, cfg.Offset, cfg.Limit)
}

func (r *miseRegistry) ListAll(ctx context.Context, opts ...ListOption) ([]*Tool, error) {
	defer perf.Track(nil, "registry.miseRegistry.ListAll")()
	cfg := ListConfig{}
	for _, o := range opts {
		o(&cfg)
	}
	return r.rows(ctx, "", cfg.Offset, cfg.Limit)
}

func (r *miseRegistry) rows(ctx context.Context, q string, offset, limit int) ([]*Tool, error) {
	c, err := r.load()
	if err != nil {
		return nil, err
	}
	var rows []*Tool
	for _, name := range slices.Sorted(maps.Keys(c.entries)) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		e := c.entries[name]
		locator := miseLocator(r.config.Name, name)
		if !e.matches(name, q) && !strings.EqualFold(locator, q) {
			continue
		}
		id, unavailable := backendTarget(&e, "")
		owner, repo, _ := strings.Cut(id, "/")
		if repo == "" {
			owner, repo = miseType, name
		}
		t := &Tool{Name: name, Locator: locator, searchAliases: e.Aliases, RepoOwner: owner, RepoName: repo, Type: miseType, Registry: r.config.Name}
		if id != "" {
			t.Backend = aquaPrefix + id
		} else if unavailable != nil {
			t.Unavailable = unavailable.Error()
		}
		rows = append(rows, t)
	}
	return (SearchConfig{Offset: offset, Limit: limit}).RankAndPage(rows, q), nil
}

func (r *miseRegistry) GetMetadata(context.Context) (*RegistryMetadata, error) {
	defer perf.Track(nil, "registry.miseRegistry.GetMetadata")()
	c, err := r.load()
	if err != nil {
		return nil, err
	}
	source := r.config.Source
	if source == "" {
		source = defaultMiseSource
	}
	return &RegistryMetadata{Name: r.config.Name, Type: miseType, Priority: r.config.Priority, Source: source, ToolCount: len(c.entries)}, nil
}

func (e *miseEntry) matches(name, q string) bool {
	if q == "" {
		return true
	}
	keywords := []string{name, e.Description, strings.Join(e.Aliases, " ")}
	for _, raw := range e.Backends {
		full, _ := backendInfo(raw)
		keywords = append(keywords, full)
	}
	return strings.Contains(strings.ToLower(strings.Join(keywords, " ")), strings.ToLower(q))
}
