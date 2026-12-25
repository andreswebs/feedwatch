---
id: fee-nkfh
status: closed
deps: [fee-3mmh]
links: []
created: 2026-12-24T21:43:15Z
type: task
priority: 2
assignee: Andre Silva
parent: fee-0jfd
tags: [fetch, improvements, implementation]
---
# fetch: header transport, Accept header, and Config.Headers

Apply the configured header set to every outgoing request through an http.RoundTripper wrapper so each redirect hop gets only the headers scoped to its own host, send an Accept header listing the feed media types, and carry the set on the library Config.

## Design

Part of epic `fee-0jfd`. Depends on `fee-3mmh` for `core.HeaderSet` and
`core.Secret`.

Spec: [docs/specs/004-improvements/technical-design.md](docs/specs/004-improvements/technical-design.md),
components "Header transport" and "Fetch client", and "Security
Considerations". Requirements 6.3, 8.7, 8.8, 8.11, 8.13, 8.15 in
[docs/specs/004-improvements/requirements.md](docs/specs/004-improvements/requirements.md).

Headers are applied in an `http.RoundTripper` wrapper that resolves the set
from each outgoing request's own host. The rejected alternative was to set
them on the initial request and strip them in the redirect hook, which relies
on remembering to strip.

## Evidence (verified 2026-12-24)

- `internal/fetch/http.go` `New` builds one `*http.Transport` and one
  `http.Client{Transport: transport, CheckRedirect: f.checkRedirect}`. Every
  fetching command (`add`, `poll`, `check`, `discover`, `import`) reaches the
  network through the single client `app.go` `resolveFetcher` builds, so one
  wrapper covers them all (8.7).
- `attempt` sets `User-Agent`, `If-None-Match`, and `If-Modified-Since` and no
  `Accept` header.
- `config.go` `Config` has no header field.
- Neither `internal/fetch` nor `internal/poll` logs anything today (no `slog`
  call in either package).

## 1. New file `internal/fetch/headers.go`

```go
func WithHeaders(hs core.HeaderSet) Option

type headerTransport struct {
	base http.RoundTripper
	set  core.HeaderSet
}

func (t *headerTransport) RoundTrip(req *http.Request) (*http.Response, error)
```

`RoundTrip` clones the request (`req.Clone(req.Context())`), sets every header
of `t.set.For(req.URL.Host)` on the clone with `Header.Set`, and calls the
base. Because the configured headers are never placed on the caller's request,
`net/http` has nothing to copy forward on a redirect, and each hop gets only
the global headers plus those scoped to its own host (8.8). Setting after the
client's own `User-Agent` means a `User-Agent` entry wins at its scope (8.11).

`New` wraps the transport only when the set is non-empty, so the default path
is unchanged.

## 2. `Accept` header

In `attempt`, send:

```text
Accept: application/atom+xml, application/rss+xml, application/feed+json, application/json;q=0.9, application/xml;q=0.9, text/xml;q=0.9, */*;q=0.8
```

The trailing wildcard keeps `discover` working: it requests HTML pages through
the same client (6.3).

## 3. `config.go` and `app.go`

- `Config` gains `Headers core.HeaderSet`.
- `Config.Validate` calls `c.Headers.Validate()` and returns its error as is.
  That error wraps `core.ErrUsage` (exit 64), unlike the other checks in
  `Validate`, which wrap `core.ErrConfig` (exit 78). This asymmetry is
  required by 8.9 and 8.10.
- `resolveFetcher` passes `fetch.WithHeaders(a.cfg.Headers)`.

## What this ticket does NOT do

- No flag and no environment variable (`fee-qrsb`).
- Nothing is persisted: no store method takes a header (8.13). Do not add one.

## TDD plan

1. **(tracer)** Two `httptest` servers A and B; A redirects one path to B. With
   a set holding a global `X-Probe: g` and `Authorization: Bearer t0ken` scoped
   to A's authority, A sees both and B sees only `X-Probe`.
2. A header scoped to B is sent to B on the redirected hop and never to A.
3. A host-scoped `User-Agent` replaces the configured one for that host only; a
   global `User-Agent` entry replaces it everywhere.
4. A host-scoped value replaces a global value of the same name for that host.
5. Every request carries the `Accept` header above.
6. `Config{...}.Validate()` with a global `Cookie` fails with an error that
   `errors.Is(err, core.ErrUsage)` and whose text lacks the value.
7. A library `App` built with `Config.Headers` set sends them (8.15); use
   `feedwatch.New` and a real `httptest` server, not a fake fetcher.
8. With an empty set, the request headers are byte-identical to before except
   for `Accept`.

## Gotchas

- `httptest` servers all listen on `127.0.0.1` with different ports. The
  host-scoped match uses the URL authority as written, port included, so scope
  the test entries to `u.Host` of each server, not to `127.0.0.1`.
- A redirect between two loopback servers passes the SSRF guard only with
  `WithAllowPrivate(true)`. The guard runs in `CheckRedirect`, before the
  hop's `RoundTrip`; it is unchanged.
- `RoundTrip` must not mutate the incoming request (the `http.RoundTripper`
  contract), hence the clone.
- Never wrap a header value into an error or a log line. `headerTransport`
  holds the set in an unexported field: do not format it with `%v` (see the
  `fmt` note in `fee-3mmh`).
- `If-None-Match` and `If-Modified-Since` cannot appear in the set
  (`HeaderSet.Validate` rejects them), so the conditional-GET validators are
  safe.

## Acceptance Criteria

- Re-run the evidence checks first; stop and add a note if the client
  construction in `fetch.New` changed since 2026-12-24.
- A redirected request to another host carries the global headers and that
  host's scoped headers, and none scoped to the original host.
- Feed requests carry the `Accept` header; `discover` tests still pass.
- `Config.Headers` exists, is validated by `Config.Validate`, and is honored by
  a library-built `App`.
- No header value appears in any error returned by the fetch client.
- `make build` is green.
- Non-obvious decisions are appended to `docs/specs/learnings.md` under this
  ticket's heading.

## Notes

**2026-12-25T11:10:25Z**

Added `internal/fetch/headers.go` (`WithHeaders`, `headerTransport`), the `Accept` header, and `Config.Headers`, validated by `Config.Validate` and passed through `resolveFetcher`. With an empty set the transport is not wrapped and requests change only by `Accept`; a test pins the exact header map. Two-server redirect tests cover both scopes. No golden changed.

For the next person: a configured `Accept-Encoding` disables the transport's transparent decompression and is not on the forbidden list in Requirement 8.10; raised for the owner, not changed here.
