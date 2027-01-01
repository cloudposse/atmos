// Package cache is the lifecycle facade for the Terraform registry cache. It
// resolves the cache root, builds the storage backend, starts the caching proxy
// with the provider and module registry mirrors, contributes the
// network_mirror/host directives to the generated Terraform CLI config, and
// prints a per-run savings report on shutdown.
//
// Import as tfcache to avoid colliding with pkg/cache.
package cache

import (
	"context"
	"crypto/sha256"
	"fmt"
	"time"

	"github.com/cloudposse/atmos/pkg/downloader"
	"github.com/cloudposse/atmos/pkg/duration"
	httppkg "github.com/cloudposse/atmos/pkg/http"
	"github.com/cloudposse/atmos/pkg/http/proxy"
	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/schema"
	"github.com/cloudposse/atmos/pkg/terraform/registry"
	"github.com/cloudposse/atmos/pkg/ui"
)

const (
	defaultMetadataTTL          = 24 * time.Hour
	defaultStaleWhileRevalidate = 168 * time.Hour
	// The moduleSourceFetchTimeout bounds a single module source resolution (git clone /
	// archive download). Generous because a cold mono-repo clone can be large; the
	// resolution is cached, so it is paid at most once per source.
	moduleSourceFetchTimeout = 10 * time.Minute
)

// goGetterResolver adapts pkg/downloader's go-getter client to the module mirror's
// registry.SourceResolver, so module sources resolve through the same getter — and the
// same insteadOf/credential-broker plumbing — that Terraform itself uses.
type goGetterResolver struct {
	downloader downloader.FileDownloader
}

// Resolve fetches source into destDir. The downloader manages its own timeout, so the
// context is accepted for interface compatibility but not threaded into go-getter.
func (r goGetterResolver) Resolve(_ context.Context, source, destDir string) error {
	defer perf.Track(nil, "tfcache.goGetterResolver.Resolve")()

	return r.downloader.Fetch(source, destDir, downloader.ClientModeAny, moduleSourceFetchTimeout)
}

// publicModuleHosts are the registry hosts whose modules.v1 service the cache
// overrides so module registry traffic routes through the proxy. Provider caching
// needs no host list — the network mirror covers every provider host via the
// protocol path. Private module registries can be added in a follow-up.
var publicModuleHosts = []string{"registry.terraform.io", "registry.opentofu.org"}

// Setup is a started registry cache. Close shuts it down and reports savings.
type Setup struct {
	server   *proxy.Server
	proxyURL string
	certPath string
	identity string
}

// StartForExecution starts and verifies a registry cache for one complete
// Terraform execution. The returned cleanup is non-nil, intended to be deferred
// once, and uses a fresh context so cancellation of the execution cannot prevent
// a graceful proxy shutdown (and its final savings report).
//
// Callers that fan one execution out to multiple Terraform subprocesses should
// share the returned Setup and invoke cleanup once after every subprocess exits.
func StartForExecution(ctx context.Context, atmosConfig *schema.AtmosConfiguration) (*Setup, func(), error) {
	defer perf.Track(atmosConfig, "tfcache.StartForExecution")()

	if ctx == nil {
		ctx = context.Background()
	}

	setup, err := Start(ctx, atmosConfig)
	if err != nil {
		return nil, func() {}, err
	}
	if setup == nil {
		return nil, func() {}, nil
	}

	cleanup := func() {
		if closeErr := setup.Close(context.Background()); closeErr != nil {
			log.Debug("Failed to shut down Terraform registry cache", "error", closeErr)
		}
	}
	if trustErr := setup.VerifyTrust(ctx); trustErr != nil {
		cleanup()
		return nil, func() {}, trustErr
	}
	return setup, cleanup, nil
}

// CertPath returns the on-disk path of the proxy's TLS certificate (PEM). Callers
// use it to wire trust into the terraform/tofu subprocess. Empty on a nil Setup.
func (s *Setup) CertPath() string {
	defer perf.Track(nil, "cache.Setup.CertPath")()

	if s == nil {
		return ""
	}
	return s.certPath
}

// TrustEnv returns environment variables that make the terraform/tofu subprocess
// trust the proxy's certificate (SSL_CERT_FILE bundle). Honored on Linux/BSD; on
// macOS/Windows trust requires installing the cert in the OS trust store. Returns
// nil on a nil Setup.
func (s *Setup) TrustEnv() ([]string, error) {
	defer perf.Track(nil, "cache.Setup.TrustEnv")()

	if s == nil || s.certPath == "" {
		return nil, nil
	}
	return buildTrustBundle(s.certPath)
}

// Start resolves the cache root, builds the backend and mirrors, and starts the
// proxy. It returns (nil, nil) when caching is disabled so callers can no-op.
func Start(ctx context.Context, atmosConfig *schema.AtmosConfiguration) (*Setup, error) {
	defer perf.Track(atmosConfig, "tfcache.Start")()

	cfg := atmosConfig.Components.Terraform.Cache
	if cfg == nil || !cfg.Enabled {
		return nil, nil
	}

	root, err := resolveRoot(cfg)
	if err != nil {
		return nil, err
	}
	if err := ensureLayout(root); err != nil {
		return nil, err
	}

	// Terraform/OpenTofu require provider network mirrors to be https, so the proxy
	// serves TLS with a cached self-signed loopback certificate.
	cert, err := ensureProxyCert(root)
	if err != nil {
		return nil, err
	}
	trustRequired, _ := TrustInstructions()
	announceProxyCert(cert, trustRequired)

	client := newUpstreamClient()
	store := proxy.NewFileStore(root)
	resolver := goGetterResolver{downloader: downloader.NewGoGetterDownloader(atmosConfig)}
	mirrors := []proxy.Mirror{
		registry.NewProviderMirror(client),
		registry.NewModuleMirror(resolver),
	}

	server := proxy.NewServer(proxy.Options{
		Mirrors:              mirrors,
		Store:                store,
		Client:               client,
		MetadataTTL:          parseDuration(cfg.MetadataTTL, defaultMetadataTTL),
		StaleWhileRevalidate: parseDuration(cfg.StaleWhileRevalidate, defaultStaleWhileRevalidate),
		TLSCertificate:       &cert.Certificate,
	})

	proxyURL, err := server.Start(ctx)
	if err != nil {
		return nil, err
	}

	log.Debug("Terraform registry cache started", "proxy", proxyURL, "root", root)
	ui.Success(fmt.Sprintf("Registry cache proxy listening on %s", proxyURL))
	identity := fmt.Sprintf("root=%s\ncertificate=%x\nmetadata_ttl=%s\nstale_while_revalidate=%s",
		root, sha256.Sum256(cert.Certificate.Certificate[0]),
		parseDuration(cfg.MetadataTTL, defaultMetadataTTL),
		parseDuration(cfg.StaleWhileRevalidate, defaultStaleWhileRevalidate))
	return &Setup{server: server, proxyURL: proxyURL, certPath: cert.CertPEMPath, identity: identity}, nil
}

// announceProxyCert tells the user when this run created the proxy certificate.
func announceProxyCert(cert *proxyCert, trustRequired bool) {
	if msg := proxyCertRenewalWarning(cert, trustRequired); msg != "" {
		ui.Warning(msg)
		return
	}
	if cert.Generated {
		ui.Success(fmt.Sprintf("Generated Terraform registry cache certificate (%s)", cert.CertPEMPath))
	}
}

// proxyCertRenewalWarning returns the warning shown when an existing proxy certificate
// was replaced on a platform where it is trusted through the OS trust store (macOS,
// Windows). A trusted copy of the previous certificate does not cover the new one, so
// the user must run `atmos terraform cache trust` again, which also removes the
// previous certificate's trust entry. It returns "" when nothing
// was replaced or when trust is handled automatically (Linux/BSD via SSL_CERT_FILE).
func proxyCertRenewalWarning(cert *proxyCert, trustRequired bool) string {
	if cert == nil || !cert.Replaced || !trustRequired {
		return ""
	}
	return fmt.Sprintf("Renewed the Terraform registry cache certificate (%s). "+
		"If you trusted the previous certificate, run `atmos terraform cache trust` again; "+
		"it also removes the previous certificate from the trust store.", cert.CertPEMPath)
}

// Contribute returns the Terraform CLI-config directives the cache injects into the
// generated RC: a provider_installation network_mirror (covering all provider
// hosts) plus a direct{} fallback, and a host override for each public registry that
// routes modules.v1 through the proxy while preserving the upstream providers.v1.
//
// A host block REPLACES the host's whole service-discovery document, so it must also
// declare providers.v1 — otherwise a direct provider lookup (e.g. a mirror miss)
// reports "host does not offer a provider registry".
func (s *Setup) Contribute() map[string]any {
	defer perf.Track(nil, "tfcache.Setup.Contribute")()

	if s == nil {
		return nil
	}
	return registryContribution(s.proxyURL)
}

// FingerprintContribution describes the same installation rules with a stable, symbolic endpoint.
// Only this Atmos-owned contribution is normalized; user RC URLs are never rewritten.
func (s *Setup) FingerprintContribution() (map[string]any, string) {
	defer perf.Track(nil, "tfcache.Setup.FingerprintContribution")()

	if s == nil {
		return nil, ""
	}
	return registryContribution("https://atmos-managed-registry.invalid/"), s.identity
}

func registryContribution(proxyURL string) map[string]any {
	hosts := map[string]any{}
	for _, host := range publicModuleHosts {
		hosts[host] = map[string]any{
			"services": map[string]any{
				"modules.v1":   proxyURL + "modules/" + host + "/",
				"providers.v1": "https://" + host + "/v1/providers/",
			},
		}
	}

	return map[string]any{
		"provider_installation": []any{
			map[string]any{"network_mirror": map[string]any{"url": proxyURL + "providers/"}},
			map[string]any{"direct": map[string]any{}},
		},
		"host": hosts,
	}
}

// Close shuts the proxy down and prints the savings report when bytes were served
// from cache. Safe to call on a nil Setup.
func (s *Setup) Close(ctx context.Context) error {
	defer perf.Track(nil, "tfcache.Setup.Close")()

	if s == nil {
		return nil
	}

	printSavingsReport(s.server.Stats())
	return s.server.Shutdown(ctx)
}

// newUpstreamClient builds the client the proxy uses for registry and download
// fetches. Redirects are strict: the proxy forwards Terraform's registry credentials
// upstream, so a redirect to another origin drops them and an https to http redirect
// is refused.
func newUpstreamClient() *httppkg.DefaultClient {
	return httppkg.NewDefaultClient(
		httppkg.WithGitHubToken(httppkg.GetGitHubTokenFromEnv()),
		httppkg.WithStrictRedirects(),
	)
}

// parseDuration parses a Go duration string, falling back to def on empty/invalid.
func parseDuration(s string, def time.Duration) time.Duration {
	if s == "" {
		return def
	}
	d, err := duration.ParseNonNegative(s)
	if err != nil {
		log.Debug("Invalid Terraform cache duration; using default", "value", s, "default", def)
		return def
	}
	return d
}
