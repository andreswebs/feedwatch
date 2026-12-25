---
id: fee-4hr9
status: closed
deps: [fee-w4yo, fee-ktbs]
links: []
created: 2026-12-24T21:43:15Z
type: task
priority: 1
assignee: Andre Silva
parent: fee-0jfd
tags: [poll, improvements, implementation]
---
# poll: rate-limited and deferred lifecycle paths

Route a 429 outcome and a deferred feed through their own non-penalizing lifecycle writes: last error recorded, failure count and status untouched, next poll scheduled at the hinted time or one interval ahead, and a feed_rate_limited warning once at the threshold.

## Design

Part of epic `fee-0jfd`. Depends on `fee-w4yo` (the `RecordRateLimited` and
`Defer` store methods) and `fee-ktbs` (the deferrals the lane runner
returns).

Spec: [docs/specs/004-improvements/technical-design.md](docs/specs/004-improvements/technical-design.md),
component "Lifecycle", Properties 8 and 9. Requirements 3.1 to 3.9, 3.14,
3.15, 4.9, and 10.7 in
[docs/specs/004-improvements/requirements.md](docs/specs/004-improvements/requirements.md).

A throttled feed is healthy. Today it is treated as broken: each 429 counts
toward auto-disable, and after ten of them the feed is switched off.

## Evidence (verified 2026-12-24)

- `internal/poll/consume.go` `consume` sends every outcome with an error to
  `d.recordFailure`, whatever its status.
- `internal/poll/lifecycle.go:45` `RecordFailure` increments the count,
  schedules an exponential backoff from the feed's effective interval, and
  calls `SetStatus(..., core.FeedDisabled)` when `threshold > 0 && count >=
  threshold`. The `threshold > 0` guard means a zero threshold already never
  disables (4.9).
- The effective interval on a failure is
  `effectiveInterval(oc.feed.Interval, 0, d.DefaultInterval)`.
- `poll.Run` returns `(Result, []*core.FeedError, error)`; `Result` has no
  field for deferrals or per-feed due times.
- Persistence runs on `persistCtx` from `graceAfterCancel`, so an interrupt
  still records completed work.

## 1. `internal/poll/lifecycle.go`

```go
// pure
func rateLimitedNextDue(now time.Time, wait, interval, maxBackoff time.Duration) time.Time
func deferredNextDue(now time.Time, wait, interval, maxBackoff time.Duration) time.Time

func RecordRateLimited(ctx context.Context, s store.Store, clk core.Clock, url, msg string,
	wait, interval, maxBackoff time.Duration, threshold int, warn WarnFunc) (nextDue time.Time, err error)
func RecordDeferred(ctx context.Context, s store.Store, clk core.Clock, url string,
	wait, interval, maxBackoff time.Duration) (nextDue time.Time, err error)
```

- Both pure functions return `now + min(wait, maxBackoff)` when `wait > 0`
  (3.4, 3.6, 3.7) and `now + interval` when `wait == 0` (3.5, 3.7). The cap
  applies to deferred feeds too: their wait comes from the same hint, and an
  uncapped sibling would be scheduled later than the feed that was refused.
- `RecordRateLimited` calls `Store.RecordRateLimited`, which writes the last
  error and its time (3.1), leaves the failure count alone (3.2), and returns
  the new consecutive count. It never calls `SetStatus` (3.3, 10.7).
- When the returned count **equals** the threshold and the threshold is
  positive, raise `feed_rate_limited` through `warn` with details `feed_url`
  and `rate_limited` (3.14). Not before, not after, and never at a zero
  threshold (3.15).
- `RecordDeferred` calls `Store.Defer` and nothing else (3.8).

## 2. `internal/poll/consume.go` and `run.go`

- In `consume`, an outcome whose error has `Category == core.CatHTTP` and
  `Status == 429` goes to the rate-limited path with `wait =
  oc.err.RetryAfter`. It still counts in `failed` and still appears in the
  returned feed errors. Every other failure takes the existing path,
  unchanged.
- After the outcomes, each deferral from the lane runner goes through
  `RecordDeferred`, on the same `persistCtx`.
- `poll.Result` gains what the envelope needs, for example:

```go
type Deferred struct {
	FeedURL string
	NextDue time.Time
}

// on Result
Deferrals []Deferred            // in feed-selection order
RetryAt   map[string]time.Time  // feed URL to next-due time, rate-limited failures only
```

A feed scheduled this way is simply not due, so the existing due selection
skips it on the next run and the skipped count includes it (3.9). No new
selection code.

## What this ticket does NOT do

- No envelope change; `Deferrals` and `RetryAt` are produced here and
  rendered by `fee-xhf5`.
- The non-429 failure path, its backoff, and auto-disable are untouched.

## TDD plan

Property tests use `testing/quick` with `quick.Config{MaxCount: 200}` and a doc
comment `**Feature: 004-improvements, Property N: <property text>**`.

1. **(tracer)** Property 8: for random `now`, `w >= 0`, `i > 0`, `m > 0`,
   `rateLimitedNextDue` is `now + min(w, m)` when `w > 0`, `now + i` when
   `w == 0`, and always later than `now`.
2. Property 9: for random sequences of rate-limited and deferred outcomes
   applied through these functions to a feed in the in-memory SQLite store,
   with any threshold, the feed's failure count and status equal their
   starting values.
3. Twelve consecutive 429 polls with threshold 10: the feed stays active,
   `RateLimitCount` is 12, `FailureCount` is 0, and `feed_rate_limited` fires
   exactly once, on the tenth.
4. The same with threshold 0: no warning.
5. A 429 with a 60 second hint schedules the feed 60 seconds ahead; with a
   hint above the max backoff, exactly the max backoff ahead; with no hint,
   one effective interval ahead (feed interval, else the default).
6. A deferred feed's row is identical before and after except `NextDueAt`.
7. A 429 followed by a 503: the 503 takes the ordinary failure path and
   increments the failure count from 0 to 1.
8. A threshold of 0 with eleven ordinary failures never disables the feed
   (pins 4.9).
9. After a rate-limited run, an immediate due-only poll selects neither the
   refused feed nor its deferred siblings.

## Gotchas

- The crossing check is on the count the store returned, not on a count read
  beforehand; `RecordFailure` reads first, this path must not need to.
- A hard store failure while recording a deferral aborts the run like any
  other store write failure, and the partial result must still be truthful.
- `ctxCheckStore` in `internal/poll/run_interrupt_test.go` asserts that
  persistence uses the detached context. Extend it to the two new store calls
  so the interrupt guarantee covers them.
- The last-error text stored for a 429 is `oc.err.Error()`, as on the failure
  path. It must not include a header value; it cannot today, keep it so.

## Acceptance Criteria

- Re-run the evidence checks first; stop and add a note if `consume` or
  `RecordFailure` changed since 2026-12-24.
- A 429 outcome records the last error, leaves the failure count and status
  unchanged, and schedules the feed at the hinted time capped at the max
  backoff, or one interval ahead without a hint.
- A deferred feed has only its next-due time changed, with the same cap.
- No number of 429 responses disables a feed.
- `feed_rate_limited` is raised exactly once, when the consecutive count
  reaches a positive threshold.
- Properties 8 and 9 each have one tagged `testing/quick` test running at
  least 100 iterations.
- `make build` is green.
- Non-obvious decisions are appended to `docs/specs/learnings.md` under this
  ticket's heading.

## Notes

**2026-12-25T11:22:55Z**

Done. `RecordRateLimited` and `RecordDeferred` in `internal/poll/lifecycle.go`;
`consume` routes HTTP 429 to the first, and `Run` records the lane runner's
deferrals after the outcomes, on the detached persistence context.

For `fee-xhf5`: `poll.Result.Deferrals` (`FeedURL`, `NextDue`, selection order)
and `poll.Result.RetryAt` (feed URL to next-due time, 429 failures only) are
ready to render. Deferred feeds are outside `Polled` and `Skipped`.

The warning's `rate_limited` detail is the consecutive count.
