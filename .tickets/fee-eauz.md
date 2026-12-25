---
id: fee-eauz
status: closed
deps: []
links: []
created: 2026-12-25T12:05:40Z
type: task
priority: 2
assignee: Andre Silva
parent: fee-0jfd
tags: [poll, fetch, improvements, implementation]
---
# poll: treat a 403 with a spent request budget as a rate limit

Some servers answer 403, not 429, once a request budget is spent. When the response says no requests remain and names a wait, cool the site and reschedule the feed instead of counting a failure.

## Design

Part of epic `fee-0jfd`. No dependency on other tickets; blocks the QA gate
`fee-sqai`. Approved by the plan owner on 2026-12-25, after the first round of
implementation.

Spec: Requirements 1.10, 2.1, 3.1 to 3.14, 7.3, and 7.4, with the glossary's "rate-limit response" in
[docs/specs/004-improvements/requirements.md](docs/specs/004-improvements/requirements.md);
"Fetch client", "Lane runner", "Lifecycle", and "Hint function" in
[docs/specs/004-improvements/technical-design.md](docs/specs/004-improvements/technical-design.md).
The specs are already amended.
The QA plan named below is
[docs/specs/004-improvements/manual-qa.md](docs/specs/004-improvements/manual-qa.md).

## Evidence (verified 2026-12-25)

- `internal/fetch/ratelimit.go` `readRateLimit` already reads the remaining
  count and the wait on every response, a refused one included.
- `internal/fetch/http.go` `Fetch` drops that for any status other than 429: it
  sets `FeedError.RetryAfter` on a 429 only and returns an empty `FetchResult`.
- `internal/poll/consume.go` `isRateLimited` tests for 429. `consume` and
  `VerdictFor` (`internal/poll/lanes.go`) both go through it, and `check` calls
  `VerdictFor`.
- `core.RemediationHint` and `poll.go` `failureHint` choose the text by status.
- `internal/fetch/retry.go` `isTransient` is false for 403, so it is not retried
  today.

## How

Decided with the plan owner on 2026-12-25: a 403 with `Exhausted` **and** a
positive `Wait` is handled like a 429. Its status stays 403.

- `Fetch` sets `RetryAfter` on a 403 only when both conditions hold.
- `core` gains `(*FeedError).RateLimited() bool`: an HTTP 429, or an HTTP 403
  with `RetryAfter > 0`. It replaces `isRateLimited`.
- The hint for such an error is the rate-limit text, both in `Remedy` and in
  `failureHint`, with the due time where it is known.

No new field is needed, and a caller-supplied `Fetcher` can report the same
condition by setting `RetryAfter`.

## Gotchas

- A 403 with only one of the two signals, a `Retry-After` alone for example,
  stays an ordinary failure: it counts, backs off, and can disable the feed.
- Do not retry it within the run, even when the wait fits the timeout
  (requirement 1.10). Requirements 1.7 to 1.9 are about 429 only.
- `retry_after` in `failures` is filled from the next-due time that was written,
  so it should follow without a change; pin it.
- Update the comments that say "429" where they now mean both: `FeedError`,
  `pollTotals`, `consume`, `VerdictFor`, `RecordRateLimited`, `run.go`.
- `FeedError.RetryAfter` and the new method are public API: document them in
  `docs/library.md` where `RetryAfter` is described.

## TDD plan

1. **(tracer)** `Fetch` against a 403 with `X-RateLimit-Remaining: 0` and
   `X-RateLimit-Reset: 60` returns status 403, `RetryAfter` of 60 seconds, a
   rate-limit remedy, and makes one request.
2. Table: remaining 0 without a wait, a wait without remaining 0, and remaining
   5 with a wait each return `RetryAfter` 0 and the 403 remedy.
3. `VerdictFor` returns a cooldown for it.
4. Poll of two feeds on one site: the first gets the 403, the second is
   deferred; `failures` has status 403, `retry_after`, and the rate-limit hint;
   `list` shows failure count 0 and `rate_limited` 1; exit code 3 or 2 as for a
   429.
5. `check` defers the second feed as well.
6. Design Property 9 generates both kinds of refusal.

## Docs

- `docs/usage.md`, "Rate limits", and `docs/library.md`.
- `CHANGELOG.md`: extend the entry on HTTP 429 and the lifecycle.
- `cmd/qafixtures`: `/throttled/<name>` always answers 429. Give it a way to
  answer 403 with a remaining count, and document it in the package comment.
- QA plan: a case next to the 429 ones, and an ordinary 403 beside it.

## Acceptance Criteria

- Re-run the evidence checks first; stop and add a note if the cited code
  changed since 2026-12-25.
- A 403 with no requests left and a wait cools its site, reschedules the feed
  for the end of the wait, leaves the failure count at 0, and reports status 403.
- Any other 403 behaves as before.
- The user guide and the QA plan are updated as described above.
- `CHANGELOG.md` has the entry described above.
- `make build` is green, and any regenerated golden was reviewed.
- Non-obvious decisions are appended to `docs/specs/learnings.md` under this
  ticket's heading.

## Notes

**2026-12-25T12:16:29Z**

Done. `Fetch` sets `RetryAfter` on a 403 only when the response reports no
requests left and names a wait; `core` gains `(*FeedError).RateLimited`, which
the lane verdict, the lifecycle, and the hints consult in place of
`isRateLimited`. The status stays 403 and it is never retried within a run.

Design Property 9 now sends its refusals through `consume`, with both statuses,
so it covers the routing as well as the lifecycle functions.

The fixture route `/throttled/<name>` takes `status` and `remaining`. The
`subscribe` helper of the QA plan did not escape `&` in a URL; it does now. After
this change every case of the 004 QA plan was run against the built binary and
matched its expectation. That was a rehearsal: the gate `fee-sqai` is still the
owner's.
