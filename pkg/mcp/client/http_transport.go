package client

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"sync"

	errUtils "github.com/cloudposse/atmos/errors"
)

// closeRequestTimeout bounds the DELETE request that closing an HTTP session sends. The SDK
// sends it without a deadline and cancels the session's other requests only after it returns,
// so a server that never answers would keep the close, and every goroutine waiting on it,
// blocked for good: the session of a failed start is closed in the background and never
// stored, so Stop cannot reach it either.
const closeRequestTimeout = stopGrace

// mcpSessionIDHeader names the session in the requests to an HTTP server.
const mcpSessionIDHeader = "Mcp-Session-Id"

// headerRoundTripper sends the requests to an HTTP server: it adds the configured headers to every
// request, and it bounds and checks the DELETE request that closes the session. It sets no other
// timeout, which would cut the long-lived event stream.
type headerRoundTripper struct {
	headers map[string]string
	base    http.RoundTripper

	mu          sync.Mutex
	unconfirmed *http.Request // The last DELETE request, when the server did not confirm it.
}

// newHeaderRoundTripper returns the round tripper for a server with the configured headers.
func newHeaderRoundTripper(headers map[string]string) *headerRoundTripper {
	return &headerRoundTripper{headers: headers, base: http.DefaultTransport}
}

// RoundTrip sends a request with the configured headers.
func (h *headerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method == http.MethodDelete {
		return h.deleteSession(req)
	}
	return h.base.RoundTrip(h.withHeaders(req.Context(), req))
}

// withHeaders returns a copy of req with ctx and the configured headers.
func (h *headerRoundTripper) withHeaders(ctx context.Context, req *http.Request) *http.Request {
	cloned := req.Clone(ctx)
	for k, v := range h.headers {
		cloned.Header.Set(k, v)
	}
	return cloned
}

// deleteSession sends the DELETE request that closes the session. The SDK reports only transport
// errors, so a rejected request is turned into an error here. An unconfirmed request is kept for
// retryDelete. The HTTP client sends a redirected request through here again, so a redirected request
// is unconfirmed until its new location answers.
func (h *headerRoundTripper) deleteSession(req *http.Request) (*http.Response, error) {
	if req.Header.Get(mcpSessionIDHeader) == "" {
		// The server did not create a session, so there is nothing to delete. The SDK asks anyway.
		return &http.Response{StatusCode: http.StatusNoContent, Header: http.Header{}, Body: http.NoBody, Request: req}, nil
	}

	ctx, cancel := context.WithTimeout(req.Context(), closeRequestTimeout)
	resp, err := h.base.RoundTrip(h.withHeaders(ctx, req))
	confirmed := err == nil && confirmsDelete(resp.StatusCode)
	if err != nil {
		err = fmt.Errorf("%w: %w", errUtils.ErrMCPServerStopUnconfirmed, err)
	} else if !confirmed && !redirectsDelete(resp) {
		_ = resp.Body.Close()
		err = fmt.Errorf("%w: it answered the closing request with HTTP status %d", errUtils.ErrMCPServerStopUnconfirmed, resp.StatusCode)
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	h.unconfirmed = req
	if confirmed {
		h.unconfirmed = nil
	}
	if err != nil {
		cancel()
		return nil, err
	}
	resp.Body = cancelOnClose{ReadCloser: resp.Body, cancel: cancel}
	return resp, nil
}

// confirmsDelete reports whether status means that the server does not keep the session because of a
// failure: it deleted the session, does not know it, or does not let clients delete sessions (405).
func confirmsDelete(status int) bool {
	return (status >= http.StatusOK && status < http.StatusMultipleChoices) ||
		status == http.StatusNotFound || status == http.StatusMethodNotAllowed
}

// redirectsDelete reports whether the HTTP client answers resp with a DELETE request to another location.
// It answers the other redirects with a GET request, which does not close the session.
func redirectsDelete(resp *http.Response) bool {
	return (resp.StatusCode == http.StatusTemporaryRedirect || resp.StatusCode == http.StatusPermanentRedirect) &&
		resp.Header.Get("Location") != ""
}

// isUnconfirmed reports whether the server did not confirm the last DELETE request.
func (h *headerRoundTripper) isUnconfirmed() bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()

	return h.unconfirmed != nil
}

// retryDelete sends an unconfirmed DELETE request again. It reports whether there was one. The SDK
// sends the request only once and returns the same error from every later close. One timeout covers the
// whole retry, redirects included, and an earlier deadline of ctx applies too.
func (h *headerRoundTripper) retryDelete(ctx context.Context) (bool, error) {
	if h == nil {
		return false, nil
	}
	h.mu.Lock()
	req := h.unconfirmed
	h.mu.Unlock()
	if req == nil {
		return false, nil
	}

	// The SDK canceled the context of the request.
	ctx, cancel := context.WithTimeout(ctx, closeRequestTimeout)
	defer cancel()
	resp, err := (&http.Client{Transport: h}).Do(req.Clone(ctx))
	if err != nil {
		return true, err
	}
	return true, resp.Body.Close()
}

// cancelOnClose releases a request's timeout once its response body is closed. A body that is
// never closed is released when the timeout expires.
type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c cancelOnClose) Close() error {
	defer c.cancel()
	return c.ReadCloser.Close()
}
