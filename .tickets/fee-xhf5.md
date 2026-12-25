---
id: fee-xhf5
status: closed
deps: [fee-4hr9]
links: []
created: 2026-12-24T21:43:15Z
type: task
priority: 2
assignee: Andre Silva
parent: fee-0jfd
tags: [poll, improvements, implementation]
---
# poll envelope: deferred, deferrals, hint, and retry_after

Report deferred feeds in the poll result envelope, add hint and retry_after to failure entries, keep the polled, succeeded, failed, and skipped arithmetic and the exit code unaffected by deferrals, and carry a specific remediation hint through add to the stderr error envelope.

## Design

Part of epic `fee-0jfd`. Depends on `fee-4hr9`, which produces the deferrals
and the per-feed next-due times this ticket renders.

Spec: [docs/specs/004-improvements/technical-design.md](docs/specs/004-improvements/technical-design.md),
component "Selection and envelopes", Property 7. Requirements 2.5 to 2.8,
3.10, 3.11, 7.1, and 7.4 in
[docs/specs/004-improvements/requirements.md](docs/specs/004-improvements/requirements.md).

Every envelope change is additive; `feedwatch.SchemaVersion` stays 1.

## Evidence (verified 2026-12-24)

- `poll.go` `PollFailure` has `feed_url`, `category`, `status`, `message`.
- `PollResult` and `ProjectedPollResult` each list their fields separately,
  each has its own `MarshalJSON` coalescing `items`, `failures`, and `renamed`
  to `[]`, and `Project` copies field by field. A new field must be added in
  all of those places or the projected envelope silently loses it.
- `shapePollResult` builds the envelope for both the success path and the
  mid-persist failure path.
- `PollResult.ExitCode` and `poll.Result.ExitCode` read only `Polled` and
  `Failed`; `TestPollExitCodeAgreesWithTheOrchestrator` in `poll_test.go`
  pins that they agree.
- `internal/poll/run.go` `skippedCount` returns `len(active) - polled` on the
  due path and 0 for a named or forced run.
- `poll` writes per-feed failures to stdout only. The one place a fetch
  failure reaches the stderr error envelope is `add`: `add.go`
  `validateParsesAsFeed` wraps the fetch error in a new usage-category
  `FeedError`, whose `Hint()` is the generic usage hint.

## 1. `poll.go`

```go
type PollFailure struct {
	FeedURL    string        `json:"feed_url"`
	Category   core.Category `json:"category"`
	Status     int           `json:"status,omitempty"`
	Message    string        `json:"message"`
	Hint       string        `json:"hint,omitempty"`
	RetryAfter int           `json:"retry_after,omitempty"` // seconds
}

type PollDeferral struct {
	FeedURL string    `json:"feed_url"`
	NextDue time.Time `json:"next_due"`
}

// PollResult and ProjectedPollResult gain:
//   Deferred  int            `json:"deferred"`
//   Deferrals []PollDeferral `json:"deferrals"`
```

- `deferrals` serializes as `[]`, never null or absent (2.6); `deferred`
  equals its length (2.5).
- A rate-limited feed stays in `failures` with category `http` and status
  `429`, and counts in `failed` and in the exit code (3.10).
- `retry_after` is the whole seconds from now to the next-due time the
  lifecycle wrote, rounded up, so it reflects the max-backoff cap (3.11). Use
  the `App`'s clock.
- `hint`: for an HTTP failure, `core.RemediationHint(status, nextDue)`, with
  the due time for a 429 (7.4) and nil otherwise; fall back to the error's
  `Remedy`. Deriving it from the status, not only from `Remedy`, keeps hints
  working with a caller-supplied `Fetcher`. A failure with no specific remedy
  has no `hint` key (7.1).

## 2. `internal/poll/run.go`

`skippedCount` on the due path becomes
`len(active) - polled - deferred`: a deferred feed was selected, so it is not
"skipped as not due" (2.7). Deferred feeds never enter `polled`, `succeeded`,
or `failed`, so `polled == succeeded + failed` holds and the exit code is the
same as without them (2.8).

## 3. `add.go`: carry the specific hint to stderr

In `validateParsesAsFeed`, when the wrapped fetch error is a `*core.FeedError`
with a non-empty `Remedy`, copy it onto the wrapping usage error. Then
`feedwatch add` against a 401 or 403 reports "set a host header" or "try a
user agent" under `error.hint` on stderr instead of "check the command
arguments". Category, exit code (64), and message are unchanged.

## What this ticket does NOT do

- `check` (`fee-9ayl`), `list` (`fee-fm92`).
- Local feeds and their effect on the skipped count (`fee-dxzx`).
- Documentation examples (`fee-ep6c`).

## TDD plan

1. **(tracer)** Three feeds on one site, the second answers 429 with a 60
   second hint: `polled` 2, `succeeded` 1, `failed` 1, `deferred` 1, one
   `deferrals` entry with a `next_due` 60 seconds ahead, exit code 3.
2. The 429 failure entry carries `retry_after` 60 and a hint naming
   `--per-host-delay` and the due time.
3. A 403 failure carries a hint naming `--user-agent`; a 404 has no `hint`
   key and no `retry_after` key in the raw JSON.
4. No deferrals: raw JSON has `"deferred":0,"deferrals":[]`.
5. `--fields title` keeps `deferred`, `deferrals`, and the hint on failures.
6. Property 7 (`testing/quick`, `MaxCount: 200`, tagged
   `**Feature: 004-improvements, Property 7: ...**`): for random counts of
   successes, failures, and deferrals, `polled == succeeded + failed`,
   `deferred == len(deferrals)`, and the exit code equals that of the same
   outcome with the deferrals removed.
7. Due-only run with 5 active feeds, 2 due on one cooled site (1 polled, 1
   deferred): `skipped` is 3.
8. `add` of a URL answering 401: stderr `error.hint` names `--host-header`,
   exit code 64.

## Golden fallout

Every golden that holds a `poll` envelope gains `"deferred":0,"deferrals":[]`:
the scenario directories under `internal/command/testdata/` (`lifecycle`,
`partial`, `all_failed`, `auto_disable`, and any other with a `poll` step) and
`internal/command/testdata/schema/poll.stdout` and `all.stdout`. Regenerate
with `-update`, review, and record the changed file count in the close note.

## Gotchas

- Add the two fields to `PollResult`, `ProjectedPollResult`, both
  `MarshalJSON` methods, and `Project`. Missing one compiles and passes most
  tests.
- `retry_after` uses `omitempty`, so a due time already in the past (clock
  skew in a test) drops the key; clamp to at least 1 for a rate-limited entry.
- The daemon publishes `PollResult` as is; the new fields reach its consumers
  with no daemon change.
- The mid-persist partial envelope goes through `shapePollResult` too; make
  sure it reports the deferrals recorded before the failure.

## Acceptance Criteria

- Re-run the evidence checks first; stop and add a note if `PollResult`,
  `ProjectedPollResult`, or `skippedCount` changed since 2026-12-24.
- The `poll` envelope reports `deferred` and `deferrals` (always an array),
  each entry with `feed_url` and `next_due`.
- A deferred feed is counted in none of `polled`, `succeeded`, `failed`,
  `skipped`, and does not affect the exit code.
- A 429 failure entry has category `http`, status `429`, `retry_after`, and a
  hint; 401 and 403 entries have a hint; other failures have no `hint` key.
- `add` reports the specific hint on stderr for a 401 or 403.
- Property 7 has one tagged `testing/quick` test running at least 100
  iterations.
- `make build` is green, goldens regenerated and reviewed.
- Non-obvious decisions are appended to `docs/specs/learnings.md` under this
  ticket's heading.

## Notes

**2026-12-25T11:24:02Z**

Done. `deferred` and `deferrals` are on both poll envelopes; failures carry
`hint` and `retry_after`; `add` copies a fetch error's `Remedy` onto its usage
error, so the specific hint reaches stderr.

`skippedCount` was left as it is: it already subtracts the selected feeds,
deferred ones included.

Goldens changed: 9 (7 poll scenario envelopes, `schema/poll.stdout`,
`schema/all.stdout`), each only gaining the new keys.

For `fee-9ayl`: `shapePollFailure` in `poll.go` shows the hint rule to share.
`poll.WaitSeconds` is exported for rounding.
