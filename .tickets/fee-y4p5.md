---
id: fee-y4p5
status: closed
deps: [fee-1y4n]
links: []
created: 2026-12-24T21:43:14Z
type: task
priority: 1
assignee: Andre Silva
parent: fee-0jfd
tags: [fetch, improvements, implementation]
---
# fetch: read rate-limit headers and stop retrying into a closed window

Teach the shipped fetch client to read Retry-After, RateLimit-Reset, and X-RateLimit-Reset, to retry a 429 only when the hinted wait fits the remaining per-feed timeout, and to report the hint on both its result and its error.

## Design

Part of epic `fee-0jfd`. Depends on `fee-1y4n` for `core.RateLimit`,
`FeedError.RetryAfter`, `FeedError.Remedy`, and `core.RemediationHint`.

Spec: [docs/specs/004-improvements/technical-design.md](docs/specs/004-improvements/technical-design.md),
components "Rate-limit reader" and "Fetch client", data model "Rate-limit
hint", Properties 1 to 4. Requirements 1.1 to 1.9 and 4.8 in
[docs/specs/004-improvements/requirements.md](docs/specs/004-improvements/requirements.md).

The problem being fixed: a server that answers 429 with `X-RateLimit-Reset: 60`
and no `Retry-After` is retried blindly, and a server that answers
`Retry-After: 60` makes feedwatch sleep until its own 30 second deadline and
then fail anyway.

## Evidence (verified 2026-12-24)

- `internal/fetch/http.go` `attempt` reads exactly one header, and only on a
  429: `retryAfter = parseRetryAfter(resp.Header.Get("Retry-After"))`.
- `Fetch` sets `delay = retryAfter` and then calls `f.sleep(ctx, delay)` at the
  top of the next attempt. `ctx` carries the overall per-feed timeout, so a
  wait longer than the remaining time blocks until the deadline and returns
  `lastErr`.
- `internal/fetch/retry.go` `parseRetryAfter` uses `time.Until`, so it is not
  testable against a fixed time.
- `isTransient` treats 429 and 5xx as retryable; that stays.
- The loop is `for attempt := 0; attempt < f.retryAttempts; attempt++`, so an
  attempt count of 1 already means a single attempt (4.8). `New` clamps a count
  below 1 to 1.
- `app.go` `resolveFetcher` passes `fetch.WithRetry(a.cfg.RetryAttempts, 0)`;
  the default is 3 attempts with the 500 ms fixed backoff.

## 1. New file `internal/fetch/ratelimit.go`

```go
const maxPlausibleWait = 366 * 24 * time.Hour

func readRateLimit(h http.Header, now time.Time) core.RateLimit

func retryDecision(status int, wait, backoff, remaining time.Duration) (delay time.Duration, retry bool)
```

`readRateLimit`:

- Tries `Retry-After`, then `RateLimit-Reset`, then `X-RateLimit-Reset`, and
  uses the first that yields a valid value (1.1, 1.2). A header that fails
  validation does not stop the search.
- `Retry-After`: a positive integer of seconds, or an HTTP date later than
  `now` (1.3).
- The two reset headers: a positive integer. Up to `maxPlausibleWait` in
  seconds it is a number of seconds to wait; above that it is a Unix timestamp
  and the wait is its distance from `now` (1.4).
- Malformed, zero, negative, or past values yield no hint (1.5).
- `Exhausted` is true when `RateLimit-Remaining` or `X-RateLimit-Remaining`
  parses to zero. Parse it as a decimal number, so `0` and `0.0` both count;
  servers send both forms.

`retryDecision` for a 429: retry after exactly `wait` when `0 < wait <=
remaining` (1.7); do not retry when `wait > remaining` (1.8); retry after
`backoff` when `wait == 0` (1.9). For any other transient status it returns
`(backoff, true)`. It never decides whether attempts are left; the loop keeps
that.

## 2. `internal/fetch/http.go`

- `attempt` calls `readRateLimit` on every response. On 2xx and 304 it sets
  `FetchResult.RateLimit`. On a 429 it returns the wait to the loop.
- `Fetch` computes `remaining` from the context deadline and asks
  `retryDecision`. When it says no, return the HTTP error at once.
- Every 429 error returned carries `RetryAfter` (the last hint seen, 0 when
  none). Every 401, 403, and 429 error carries
  `Remedy: core.RemediationHint(status, nil)`.
- The client needs the current time. Add an unexported `now func() time.Time`
  field defaulting to `time.Now`, injected in tests the same way `sleep` is
  (see `internal/fetch/retry_internal_test.go`).
- Delete `parseRetryAfter` once nothing calls it.

## What this ticket does NOT do

- No cooldown and no deferral: that is the lane runner (`fee-ktbs`).
- No `Accept` header and no custom headers (`fee-nkfh`).
- No change to `isTransient` or to the retry of 5xx and network errors.

## TDD plan

Property tests use `testing/quick` with `quick.Config{MaxCount: 200}` and a doc
comment of the form
`**Feature: 004-improvements, Property N: <property text>**`.

1. **(tracer)** Property 1: for random subsets of the three headers with valid
   and invalid values and random header-name casing, the wait is that of the
   first valid header in precedence order.
2. Property 2: a reset of `n` seconds yields `n` seconds for every `n` up to
   the bound; a future Unix timestamp beyond the bound yields `t - now`; a
   future HTTP date in `Retry-After` yields `d - now`.
3. Property 3: every value that is not a positive integer and not a future
   date, and every timestamp at or before `now`, yields a zero wait.
4. Property 4: `retryDecision(429, w, b, r)` for random `w`, `b`, `r`.
5. `httptest`: a 429 with `X-RateLimit-Reset: 1` then a 200 succeeds, and the
   recorded sleep is exactly 1 second.
6. `httptest`: a 429 with `Retry-After: 60` under a 30 second timeout returns
   immediately, makes exactly one request, records no sleep, and the error has
   `Status` 429, `RetryAfter` 60 seconds, and a non-empty `Remedy`.
7. A 429 with no recognized header retries after the fixed backoff.
8. A 200 and a 304 carrying `X-RateLimit-Remaining: 0` and
   `X-RateLimit-Reset: 45` return `RateLimit{Wait: 45s, Exhausted: true}`.
9. With one attempt configured a 503 is not retried.
10. A 401 and a 403 error carry a `Remedy`; a 404 does not.

## Gotchas

- Build test headers with `http.Header.Set` or canonical keys. `Header.Get`
  canonicalizes the name it is asked for but not the keys of a map literal, so
  a literal `http.Header{"x-ratelimit-reset": ...}` is never found. Real
  responses are canonicalized by `net/http` on read.
- Existing tests in `internal/fetch/retry_test.go` and
  `retry_internal_test.go` pin the old behavior in which a large `Retry-After`
  is slept until the deadline. Rewrite them to the new contract; do not keep
  both.
- `sleepContext` returns `ctx.Err()` for a non-positive delay; do not route a
  zero delay through it expecting an immediate nil.
- The combined `RateLimit` structured header of the newer IETF draft is out of
  scope; read only the five headers named here.

## Acceptance Criteria

- Re-run the evidence checks first; stop and add a note if `Fetch` or
  `attempt` changed since 2026-12-24.
- `readRateLimit` and `retryDecision` exist, are pure, and take time as an
  argument.
- Properties 1 to 4 each have one tagged `testing/quick` test running at least
  100 iterations.
- A hinted wait that fits the remaining timeout is waited exactly; one that
  does not fit stops the fetch without sleeping.
- `FetchResult.RateLimit` is populated on 2xx and 304; a 429 error carries
  `RetryAfter`; 401, 403, and 429 errors carry `Remedy`.
- `parseRetryAfter` and any direct `time.Until` call are gone from the package.
- `make build` is green.
- Non-obvious decisions are appended to `docs/specs/learnings.md` under this
  ticket's heading.

## Notes

**2026-12-25T11:09:23Z**

Added `internal/fetch/ratelimit.go` (`readRateLimit`, `retryDecision`) with Properties 1 to 4, wired into `Fetch` and `attempt`; `parseRetryAfter` and `time.Until` are gone. `FetchResult.RateLimit` is set on 2xx and 304; 401, 403, and 429 errors carry `Remedy`; a 429 carries `RetryAfter`.

Two decisions: the error carries the final response's own hint, not one from an earlier attempt that was already waited out; and header values saturate rather than overflow. `Client.now` is injectable like `sleep`, but the remaining timeout is computed against it, so a test that fakes it must keep it near the real clock.
