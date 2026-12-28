package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/cloudposse/atmos/pkg/http/proxy"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
)

// providerCoord identifies a provider by registry host, namespace, and type.
type providerCoord struct {
	host      string
	namespace string
	typ       string
}

// ErrInvalidProviderPath indicates a provider mirror request path that does not
// match the network-mirror protocol shape.
var ErrInvalidProviderPath = errors.New("invalid provider mirror request path")

const (
	contentTypeJSON = "application/json"
	contentTypeZip  = "application/zip"
)

// ProviderMirror implements proxy.Mirror for the Provider Network Mirror Protocol,
// translating it into the upstream Provider Registry Protocol.
type ProviderMirror struct {
	client proxy.Doer
	disc   *discovery
}

// NewProviderMirror constructs a provider mirror that uses client for upstream
// pre-flight calls (discovery, download resolution).
func NewProviderMirror(client proxy.Doer) *ProviderMirror {
	defer perf.Track(nil, "registry.NewProviderMirror")()

	return &ProviderMirror{client: client, disc: newDiscovery()}
}

// Handles reports whether the request is a provider network-mirror request.
func (m *ProviderMirror) Handles(r *http.Request) bool {
	defer perf.Track(nil, "registry.ProviderMirror.Handles")()

	return strings.HasPrefix(r.URL.Path, providerPrefix)
}

// registry protocol response shapes.
type registryVersions struct {
	Versions []struct {
		Version   string `json:"version"`
		Platforms []struct {
			OS   string `json:"os"`
			Arch string `json:"arch"`
		} `json:"platforms"`
	} `json:"versions"`
}

type registryDownload struct {
	Filename    string `json:"filename"`
	DownloadURL string `json:"download_url"`
	Shasum      string `json:"shasum"`
}

// network-mirror response shapes.
type mirrorIndex struct {
	Versions map[string]struct{} `json:"versions"`
}

type mirrorArchive struct {
	URL    string   `json:"url"`
	Hashes []string `json:"hashes,omitempty"`
}

type mirrorVersion struct {
	Archives map[string]mirrorArchive `json:"archives"`
}

// Route maps a provider network-mirror request to a Route.
func (m *ProviderMirror) Route(r *http.Request) (proxy.Route, error) {
	defer perf.Track(nil, "registry.ProviderMirror.Route")()

	coord, leaf, err := splitProviderPath(r.URL.Path)
	if err != nil {
		return proxy.Route{}, err
	}

	fetch := httpFetcher(m.client, r, coord.host)

	switch {
	case leaf == "index.json":
		return m.routeIndex(coord), nil
	case strings.HasSuffix(leaf, ".zip"):
		return m.routeArchive(r.Context(), fetch, coord, leaf)
	case strings.HasSuffix(leaf, ".json"):
		version := strings.TrimSuffix(leaf, ".json")
		return m.routeVersion(coord, version), nil
	default:
		return proxy.Route{}, fmt.Errorf("%w: %s", ErrInvalidProviderPath, r.URL.Path)
	}
}

// routeIndex fetches the registry versions list and rewrites it into the
// network-mirror index.json shape.
func (m *ProviderMirror) routeIndex(c providerCoord) proxy.Route {
	return proxy.Route{
		Key:            providerIndexKey(c.host, c.namespace, c.typ),
		Kind:           proxy.KindMetadata,
		ContentType:    contentTypeJSON,
		CredentialHost: c.host,
		Produce: func(ctx context.Context, fetch proxy.Fetcher, _ string) ([]byte, string, error) {
			svc := m.disc.resolve(ctx, fetch, c.host)
			versions, err := fetchJSON[registryVersions](ctx, fetch, svc.providersV1+c.namespace+"/"+c.typ+"/versions")
			if err != nil {
				return nil, "", err
			}
			idx := mirrorIndex{Versions: make(map[string]struct{}, len(versions.Versions))}
			for _, v := range versions.Versions {
				idx.Versions[v.Version] = struct{}{}
			}
			b, err := json.Marshal(idx)
			return b, contentTypeJSON, err
		},
	}
}

// routeVersion builds the network-mirror <version>.json by resolving every
// platform's download metadata (filename + zh: hash).
func (m *ProviderMirror) routeVersion(c providerCoord, version string) proxy.Route {
	return proxy.Route{
		Key:            providerVersionKey(c.host, c.namespace, c.typ, version),
		Kind:           proxy.KindMetadata,
		ContentType:    contentTypeJSON,
		CredentialHost: c.host,
		Produce: func(ctx context.Context, fetch proxy.Fetcher, _ string) ([]byte, string, error) {
			svc := m.disc.resolve(ctx, fetch, c.host)
			versions, err := fetchJSON[registryVersions](ctx, fetch, svc.providersV1+c.namespace+"/"+c.typ+"/versions")
			if err != nil {
				return nil, "", err
			}
			platforms := platformsForVersion(versions, version)
			archives, lookupErr := fetchPlatformArchives(ctx, fetch, &platformArchiveRequest{svc: svc, coord: c, version: version}, platforms)
			b, err := json.Marshal(mirrorVersion{Archives: archives})
			if err == nil && lookupErr != nil {
				// A platform whose lookup failed may be available on the next request, so the
				// list without it is served but not stored.
				err = fmt.Errorf("%w: %w", proxy.ErrDoNotStore, lookupErr)
			}
			return b, contentTypeJSON, err
		},
	}
}

// platformArchiveRequest bundles the fields fetchPlatformArchives needs to
// build each platform's download URL, keeping its own argument count within
// this repo's function-argument-limit lint rule.
type platformArchiveRequest struct {
	svc     services
	coord   providerCoord
	version string
}

// platformArchiveResult pairs a resolved platform's mirror key with its
// archive entry, or carries the error of a platform that failed to resolve
// and should be skipped.
type platformArchiveResult struct {
	key   string
	entry mirrorArchive
	err   error
}

// maxConcurrentPlatformFetches bounds how many platform archive lookups run
// at once. The platform list comes from upstream registry metadata; without
// a cap, a malformed or malicious registry response advertising an excessive
// platform list could spawn unbounded goroutines and outbound requests.
const maxConcurrentPlatformFetches = 8

// fetchPlatformArchives resolves every platform's download metadata through a
// fixed-size worker pool. A provider version can advertise a dozen or more
// platforms; resolving them one upstream round-trip at a time on a cold cache
// (every CI run starts cold) can add up to tens of seconds of cumulative
// latency, risking the client's own mirror-request deadline even though the
// client only ever needs a single platform's entry. Fetching them
// concurrently, but through a bounded pool, keeps wall time close to one
// round-trip without letting an oversized platform list create unbounded
// concurrent work.
//
// Platforms that fail to resolve are left out. The error is non-nil, next to the
// resolved platforms, when a lookup failed for another reason than that the registry
// does not have the platform, so the result may be incomplete.
func fetchPlatformArchives(ctx context.Context, fetch proxy.Fetcher, req *platformArchiveRequest, platforms []registryPlatform) (map[string]mirrorArchive, error) {
	jobs := make(chan registryPlatform)
	workers := maxConcurrentPlatformFetches
	if workers > len(platforms) {
		workers = len(platforms)
	}
	results := make(chan platformArchiveResult, workers)

	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for p := range jobs {
				results <- fetchPlatformArchive(ctx, fetch, req, p)
			}
		}()
	}

	go func() {
		defer close(jobs)
		for _, p := range platforms {
			select {
			case jobs <- p:
			case <-ctx.Done():
				return
			}
		}
	}()

	go func() {
		wg.Wait()
		close(results)
	}()

	return collectPlatformArchives(ctx, results)
}

// collectPlatformArchives gathers the platform results until the channel is closed. See
// fetchPlatformArchives for the returned error.
func collectPlatformArchives(ctx context.Context, results <-chan platformArchiveResult) (map[string]mirrorArchive, error) {
	archives := make(map[string]mirrorArchive)
	var lookupErr error
	for r := range results {
		switch {
		case r.err == nil:
			archives[r.key] = r.entry
		case !errors.Is(r.err, ErrUpstreamNotFound):
			lookupErr = r.err
		}
	}
	if lookupErr == nil {
		// Platforms are not looked up at all once ctx is done.
		lookupErr = ctx.Err()
	}
	return archives, lookupErr
}

// fetchPlatformArchive resolves a single platform's download metadata, or
// returns the error when the upstream lookup fails. A platform that
// fails to resolve is skipped; the one Terraform actually needs surfaces on
// its own request.
func fetchPlatformArchive(ctx context.Context, fetch proxy.Fetcher, req *platformArchiveRequest, p registryPlatform) platformArchiveResult {
	dlURL := fmt.Sprintf("%s%s/%s/%s/download/%s/%s", req.svc.providersV1, req.coord.namespace, req.coord.typ, req.version, p.OS, p.Arch)
	dl, err := fetchJSON[registryDownload](ctx, fetch, dlURL)
	if err != nil {
		log.Debug("Provider mirror: skipping platform", "provider", req.coord.typ, "version", req.version, "os", p.OS, "arch", p.Arch, "error", err)
		return platformArchiveResult{err: err}
	}
	if dl.Filename == "" {
		return platformArchiveResult{err: fmt.Errorf("%w: no filename in %s", ErrInvalidProviderPath, dlURL)}
	}
	entry := mirrorArchive{URL: dl.Filename}
	if dl.Shasum != "" {
		entry.Hashes = []string{"zh:" + dl.Shasum}
	}
	return platformArchiveResult{key: p.OS + "_" + p.Arch, entry: entry}
}

// registryPlatform is a single os/arch a provider version supports.
type registryPlatform struct {
	OS   string
	Arch string
}

// platformsForVersion returns the platforms a specific version advertises.
func platformsForVersion(versions registryVersions, version string) []registryPlatform {
	for _, v := range versions.Versions {
		if v.Version != version {
			continue
		}
		out := make([]registryPlatform, 0, len(v.Platforms))
		for _, p := range v.Platforms {
			out = append(out, registryPlatform{OS: p.OS, Arch: p.Arch})
		}
		return out
	}
	return nil
}

// routeArchive resolves the real provider download URL (and shasum) and streams the
// zip through the cache, verifying its zh: hash.
func (m *ProviderMirror) routeArchive(ctx context.Context, fetch proxy.Fetcher, c providerCoord, filename string) (proxy.Route, error) {
	ref, ok := parseProviderArchive(filename)
	if !ok {
		return proxy.Route{}, fmt.Errorf("%w: unparseable provider archive %q", ErrInvalidProviderPath, filename)
	}

	svc := m.disc.resolve(ctx, fetch, c.host)
	dlURL := fmt.Sprintf("%s%s/%s/%s/download/%s/%s", svc.providersV1, c.namespace, c.typ, ref.version, ref.os, ref.arch)
	dl, err := fetchJSON[registryDownload](ctx, fetch, dlURL)
	if err != nil {
		return proxy.Route{}, err
	}
	if dl.DownloadURL == "" {
		return proxy.Route{}, fmt.Errorf("%w: no download_url for %s/%s %s %s_%s", ErrInvalidProviderPath, c.namespace, c.typ, ref.version, ref.os, ref.arch)
	}

	// The download URL is often on another host (release storage or a CDN); inbound
	// credentials reach it only when it is on the registry host itself.
	return proxy.Route{
		Key:            providerArchiveKey(c.host, c.namespace, c.typ, filename),
		Kind:           proxy.KindArtifact,
		Upstream:       proxy.UpstreamRequest{URL: dl.DownloadURL},
		ContentType:    contentTypeZip,
		Verify:         zhVerify(dl.Shasum),
		CredentialHost: c.host,
	}, nil
}

// zhVerify returns a verifier that checks the downloaded zip's SHA-256 against the
// registry-provided shasum (the zh: hash). When shasum is empty, verification is
// skipped.
func zhVerify(shasum string) func(sha256Hex string) error {
	if shasum == "" {
		return nil
	}
	return func(sha256Hex string) error {
		if !strings.EqualFold(sha256Hex, shasum) {
			return fmt.Errorf("%w: provider zip sha256 %s does not match registry shasum %s", ErrUpstreamStatus, sha256Hex, shasum)
		}
		return nil
	}
}

// splitProviderPath parses /providers/<host>/<namespace>/<type>/<leaf>.
func splitProviderPath(p string) (providerCoord, string, error) {
	rest := strings.TrimPrefix(p, providerPrefix)
	parts := strings.Split(rest, "/")
	if len(parts) != providerPathParts || parts[0] == "" || parts[1] == "" || parts[2] == "" || parts[3] == "" {
		return providerCoord{}, "", fmt.Errorf("%w: %s", ErrInvalidProviderPath, p)
	}
	return providerCoord{host: parts[0], namespace: parts[1], typ: parts[2]}, parts[3], nil
}

// providerPathParts is the number of slash-separated segments in a provider
// network-mirror path: <host>/<namespace>/<type>/<leaf>.
const providerPathParts = 4
