---
id: fee-1y4n
status: closed
deps: []
links: []
created: 2026-12-24T21:43:14Z
type: task
priority: 1
assignee: Andre Silva
parent: fee-0jfd
tags: [core, improvements, implementation]
---
# core: rate-limit hint, remediation hint, and FeedError fields

Add the pure core vocabulary the rest of the 004 work builds on: core.RateLimit, FetchResult.RateLimit, FeedError.RetryAfter and FeedError.Remedy, a Hint() that prefers the instance remedy, and the pure RemediationHint function for 401, 403, and 429.

## Design

First ticket of the 004 improvements epic `fee-0jfd`. It adds types and one
pure function to `core` and changes no behavior on its own: nothing sets the
new fields until `fee-y4p5` (fetch) and nothing reads them until `fee-ktbs`
(lane runner) and `fee-xhf5` (poll envelope).

Spec: [docs/specs/004-improvements/technical-design.md](docs/specs/004-improvements/technical-design.md),
components "Rate-limit reader" (types only), "Fetch client" (the `core`
fields), and "Hint function". Requirements 7.2 to 7.7 in
[docs/specs/004-improvements/requirements.md](docs/specs/004-improvements/requirements.md).

Rate-limit information travels on the existing fetch contract so that a
caller-supplied `Fetcher` (the `WithFetcher` option) can take part. A side
channel from the shipped fetch client to the poll layer was rejected for that
reason.

## Evidence (verified 2026-12-24)

- `core/fetch.go` declares `FetchResult` with `NotModified`, `Status`,
  `FinalURL`, `Permanent`, `ETag`, `LastModified`, `Body`, `MIMEType` and
  nothing about rate limits.
- `core/errors.go` declares `FeedError` with `FeedURL`, `Category`, `Status`,
  `Message`, `Err`. `Hint()` is one line, `return e.class().Hint()`, so every
  HTTP failure carries the same class hint ("check the feed URL and the
  reported HTTP status") whatever its status.
- `internal/output/output.go` `EmitError` fills the stderr envelope's `hint`
  from `terr.Coded.Hint()`, so overriding `FeedError.Hint()` is all it takes
  for a specific hint to reach stderr.

## 1. `core/fetch.go`

```go
// RateLimit is what a response declared about the caller's request budget.
type RateLimit struct {
	Wait      time.Duration // the rate-limit hint; 0 when the response carries none
	Exhausted bool          // the response declared zero requests remaining
}

type FetchResult struct {
	// existing fields unchanged
	RateLimit RateLimit // populated on 2xx and 304 responses
}
```

## 2. `core/errors.go`

```go
type FeedError struct {
	// existing fields unchanged
	RetryAfter time.Duration // rate-limit hint on a 429; 0 when none
	Remedy     string        // instance-level hint; overrides the class hint
}
```

`Hint()` returns `Remedy` when it is non-empty and the class hint otherwise.
`Code()`, `ExitCode()`, `Is()`, `Error()`, `Detail()`, and `ErrorDetails()`
are not touched: setting `Remedy` must never change `Category`, `Status`, or
`Message` (7.7).

## 3. New file `core/hint.go`

```go
func RemediationHint(status int, nextDue *time.Time) string
```

- `401`: the feed requires credentials; name both `--host-header` and
  `FEEDWATCH_HOST_HEADERS` (7.2).
- `403`: the host may be rejecting this client; name `--user-agent` and
  `--host-header` (7.3).
- `429`: the host is rate limiting; name `--per-host-delay`. When `nextDue` is
  non-nil, state it in RFC 3339 UTC; when nil, omit that sentence (7.4).
- Any other status returns `""` (7.5).

The text is built from the status and the timestamp only (7.6). The function
takes no URL, no body, and no header set, so it cannot leak one.

## What this ticket does NOT do

- It does not parse any header (`fee-y4p5`).
- It does not add `hint` to any envelope (`fee-xhf5`, `fee-9ayl`).
- It does not add `core.Secret` or the header types (`fee-3mmh`).

## TDD plan

1. **(tracer)** Table test for `RemediationHint`: 401, 403, 429 with and
   without a due time, and 200, 404, 500 returning `""`. Assert on the setting
   names and the RFC 3339 timestamp, not on whole sentences.
2. `(&FeedError{Category: CatHTTP, Status: 403}).Hint()` is the class hint;
   with `Remedy` set it is the remedy.
3. Setting `Remedy` leaves `Error()`, `Detail()`, `Code()`, `ExitCode()`, and
   `ErrorDetails()` byte-identical.
4. `EmitError` on a `FeedError` with `Remedy` renders it under `error.hint`
   (extend the existing tests in `internal/output`).

## Gotchas

- `FeedError` is compared and constructed by struct literal across the tree
  (`core.HTTPErr`, `core.NetworkErr`, and friends). New fields are additive, so
  no constructor needs to change.
- Do not put the hint into `feedErrorDetails`; the envelope already has a
  `hint` slot.

## Acceptance Criteria

- Re-read the evidence above before starting; stop and add a note if
  `FeedError` or `FetchResult` changed shape since 2026-12-24.
- `core.RateLimit`, `FetchResult.RateLimit`, `FeedError.RetryAfter`, and
  `FeedError.Remedy` exist with the shapes above.
- `FeedError.Hint()` prefers `Remedy`; every other method is unchanged.
- `core.RemediationHint` returns a hint for 401, 403, and 429 naming the
  settings listed above, and `""` for every other status.
- No golden file changes in this ticket.
- `make build` is green.
- Non-obvious decisions are appended to `docs/specs/learnings.md` under this
  ticket's heading.

## Notes

**2026-12-25T11:04:36Z**

Added `core.RateLimit`, `FetchResult.RateLimit`, `FeedError.RetryAfter`, `FeedError.Remedy`, and `core.RemediationHint` (`core/hint.go`). `FeedError.Hint()` prefers `Remedy`; every other method is unchanged and pinned by a test. Evidence re-read, no drift. No golden changed, no learnings entry needed. Nothing sets or reads the new fields yet: `fee-y4p5`, `fee-ktbs`, `fee-xhf5`.
