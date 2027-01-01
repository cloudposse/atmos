package proxy

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/version"
)

// fallbackUserAgent is used only when the inbound request carries no User-Agent
// (Terraform always sends one). Normal operation forwards Terraform's User-Agent
// verbatim — and since Atmos injects TF_APPEND_USER_AGENT into Terraform's own
// User-Agent, the Atmos identity rides along inside it and is never lost.
var fallbackUserAgent = "Atmos/" + version.Version

// nonForwardedHeaders are inbound headers NOT copied to the upstream fetch:
// hop-by-hop headers (RFC 7230 §6.1), plus Host (set from the upstream URL),
// Accept-Encoding and Content-Length (managed by the Go transport so cached bytes
// stay canonical/identity-encoded). Every other inbound header is forwarded so
// private registries that rely on custom headers keep working. Keys are compared
// case-insensitively via http.Header canonicalization.
var nonForwardedHeaders = map[string]bool{
	"Connection":          true,
	"Keep-Alive":          true,
	"Proxy-Authenticate":  true,
	"Proxy-Authorization": true,
	"Te":                  true,
	"Trailer":             true,
	"Transfer-Encoding":   true,
	"Upgrade":             true,
	"Host":                true,
	"Accept-Encoding":     true,
	"Content-Length":      true,
}

// credentialHeaders are inbound headers that carry credentials. They are forwarded only
// to the route's own registry host over https (see sameCredentialOrigin).
// Proxy-Authorization is never forwarded (see nonForwardedHeaders).
var credentialHeaders = map[string]bool{
	"Authorization": true,
	"Cookie":        true,
}

// httpsDefaultPort is the implicit port of an https URL without an explicit port.
const httpsDefaultPort = "443"

// BuildUpstreamRequest builds a propagated upstream *http.Request from an inbound
// request. It is exported so Mirror adapters can make their own propagated
// pre-flight calls (e.g. resolving a provider download URL) using the same
// credential/header/User-Agent rules the proxy applies on the main fetch path.
func BuildUpstreamRequest(ctx context.Context, inbound *http.Request, up UpstreamRequest) (*http.Request, error) {
	defer perf.Track(nil, "proxy.BuildUpstreamRequest")()

	return buildUpstreamRequest(ctx, inbound, up)
}

// buildUpstreamRequest constructs the upstream *http.Request for a route, applying
// credential, header, and User-Agent propagation centrally:
//
//   - Mirror-supplied headers (up.Header) are applied first.
//   - All inbound headers are forwarded except hop-by-hop/connection-specific ones
//     (see nonForwardedHeaders), so private registries that rely on any custom
//     header keep working. Credential headers (Authorization, Cookie) are forwarded
//     only when the upstream URL is https on the route's own registry host
//     (up.CredentialHost), never to another host such as a provider download URL.
//   - When no Authorization is forwarded, a Terraform-style TF_TOKEN_<host> bearer
//     token is resolved for the upstream host (Terraform's native credential env),
//     over https only.
//   - The inbound (Terraform/OpenTofu) User-Agent is forwarded verbatim, so the
//     agent identity Terraform presents — including any TF_APPEND_USER_AGENT Atmos
//     injected — reaches upstream unchanged.
func buildUpstreamRequest(ctx context.Context, inbound *http.Request, up UpstreamRequest) (*http.Request, error) {
	method := up.Method
	if method == "" {
		method = http.MethodGet
	}

	req, err := http.NewRequestWithContext(ctx, method, up.URL, nil)
	if err != nil {
		return nil, err
	}

	// 1) Mirror-supplied headers.
	for k, vals := range up.Header {
		for _, v := range vals {
			req.Header.Add(k, v)
		}
	}

	// 2) Forward all sensible inbound headers (custom headers for private registries,
	// plus credentials for the route's own host). Mirror-supplied headers take precedence.
	forwardInboundHeaders(req, inbound, sameCredentialOrigin(req.URL, up.CredentialHost))

	// 3) Fall back to a Terraform-style host token when no Authorization is present.
	// The token is keyed on the upstream host itself, and is only sent over https.
	if req.Header.Get("Authorization") == "" && strings.EqualFold(req.URL.Scheme, "https") {
		if token := terraformHostToken(req.URL.Hostname()); token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
	}

	// 4) Forward Terraform's User-Agent verbatim (fallback only when absent).
	req.Header.Set("User-Agent", inboundUserAgent(inbound))

	return req, nil
}

// forwardInboundHeaders copies all non-hop-by-hop inbound headers onto req that
// are not already set (mirror-supplied headers take precedence). Credential headers
// are copied only when withCredentials is true.
func forwardInboundHeaders(req, inbound *http.Request, withCredentials bool) {
	if inbound == nil {
		return
	}
	for h, vals := range inbound.Header {
		canonical := http.CanonicalHeaderKey(h)
		if nonForwardedHeaders[canonical] || req.Header.Get(h) != "" {
			continue
		}
		if credentialHeaders[canonical] && !withCredentials {
			continue
		}
		for _, v := range vals {
			req.Header.Add(h, v)
		}
	}
}

// sameCredentialOrigin reports whether inbound credentials may be sent to u: u must be
// https and its host and port must equal credentialHost (port 443 when omitted).
func sameCredentialOrigin(u *url.URL, credentialHost string) bool {
	if u == nil || credentialHost == "" || !strings.EqualFold(u.Scheme, "https") {
		return false
	}
	return hostPortKey(u.Host) == hostPortKey(credentialHost)
}

// hostPortKey canonicalizes "host" or "host:port" for comparison: lower-case, no
// trailing dot, and an explicit https port.
func hostPortKey(hostport string) string {
	host, port, err := net.SplitHostPort(hostport)
	if err != nil {
		host, port = hostport, ""
	}
	if port == "" {
		port = httpsDefaultPort
	}
	host = strings.TrimSuffix(strings.ToLower(strings.Trim(host, "[]")), ".")
	return net.JoinHostPort(host, port)
}

// withCredentialHost returns up with CredentialHost defaulted to host when unset.
func withCredentialHost(up UpstreamRequest, host string) UpstreamRequest {
	if up.CredentialHost == "" {
		up.CredentialHost = host
	}
	return up
}

// inboundUserAgent returns the inbound request's User-Agent verbatim, or a
// fallback Atmos User-Agent when the inbound request carries none.
func inboundUserAgent(inbound *http.Request) string {
	if inbound != nil {
		if ua := inbound.Header.Get("User-Agent"); ua != "" {
			return ua
		}
	}
	return fallbackUserAgent
}

// terraformHostToken resolves a bearer token for host from the Terraform/OpenTofu
// host-token environment convention, where dots in the host are replaced with
// underscores (e.g. app.terraform.io → TF_TOKEN_app_terraform_io) and hyphens map
// to double underscores. Both TF_TOKEN_<host> (Terraform, also honored by OpenTofu
// for compatibility) and TOFU_TOKEN_<host> (OpenTofu) are checked, so the proxy
// authenticates to private registries for either tool.
func terraformHostToken(host string) string {
	if host == "" {
		return ""
	}
	suffix := strings.NewReplacer(".", "_", "-", "__").Replace(host)
	for _, prefix := range []string{"TF_TOKEN_", "TOFU_TOKEN_"} {
		//nolint:forbidigo // Terraform/OpenTofu-native credential env var lookup.
		if token := os.Getenv(prefix + suffix); token != "" {
			return token
		}
	}
	return ""
}
