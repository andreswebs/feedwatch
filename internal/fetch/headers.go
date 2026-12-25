package fetch

import (
	"net/http"

	"github.com/andreswebs/feedwatch/core"
)

// WithHeaders sends the given header set, resolved against the host of each
// request and of each redirect hop.
func WithHeaders(hs core.HeaderSet) Option {
	return func(f *Client) { f.headers = hs }
}

// headerTransport applies a header set below the redirect logic. The configured
// headers never appear on the caller's request, so net/http has nothing to copy
// onto a redirected one, and a hop gets only what is scoped to its own host.
//
// The set is held in an unexported field, where fmt cannot reach the redacting
// methods of core.Secret: never format a headerTransport.
type headerTransport struct {
	base http.RoundTripper
	set  core.HeaderSet
}

// RoundTrip implements http.RoundTripper. It works on a clone because the
// contract forbids modifying the request it is given.
func (t *headerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	out := req.Clone(req.Context())
	for name, values := range t.set.For(req.URL.Host) {
		out.Header[name] = values
	}
	return t.base.RoundTrip(out)
}
