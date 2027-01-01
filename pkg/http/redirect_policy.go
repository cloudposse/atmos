package http

import (
	"net"
	"net/http"
	"net/url"
	"strings"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
)

// redirectCredentialHeaders are request headers that carry credentials and are
// dropped when a redirect leaves the original origin.
var redirectCredentialHeaders = []string{"Authorization", "Cookie", "Proxy-Authorization"}

// WithStrictRedirects installs a redirect policy that drops Authorization, Cookie, and
// Proxy-Authorization whenever a redirect changes the scheme, host, or port of the
// original request, and refuses any redirect from https to http. It replaces any
// redirect policy set earlier (including the one WithGitHubToken installs, which it
// covers), so its position among the options does not matter.
//
// Go's own redirect handling keeps these headers when only the port changes, and
// follows https to http redirects; this option closes both cases for clients that
// forward caller-supplied credentials.
func WithStrictRedirects() ClientOption {
	defer perf.Track(nil, "http.WithStrictRedirects")()

	return func(c *DefaultClient) {
		c.client.CheckRedirect = strictRedirectPolicy
	}
}

// strictRedirectPolicy is the CheckRedirect handler installed by WithStrictRedirects.
func strictRedirectPolicy(req *http.Request, via []*http.Request) error {
	if len(via) >= maxRedirectHops {
		return errUtils.ErrRedirectLimitExceeded
	}
	if len(via) == 0 {
		return nil
	}
	prev := via[len(via)-1]
	if strings.EqualFold(prev.URL.Scheme, "https") && !strings.EqualFold(req.URL.Scheme, "https") {
		return errUtils.ErrRedirectDowngrade
	}
	if redirectOrigin(req.URL) != redirectOrigin(via[0].URL) {
		for _, h := range redirectCredentialHeaders {
			req.Header.Del(h)
		}
	}
	return nil
}

// redirectOrigin renders a URL's origin as scheme://host:port with a lower-case host,
// no trailing dot, and the scheme's default port made explicit.
func redirectOrigin(u *url.URL) string {
	scheme := strings.ToLower(u.Scheme)
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	port := u.Port()
	if port == "" {
		switch scheme {
		case "https":
			port = "443"
		case "http":
			port = "80"
		}
	}
	return scheme + "://" + net.JoinHostPort(host, port)
}
