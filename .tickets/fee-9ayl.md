---
id: fee-9ayl
status: closed
deps: [fee-ktbs]
links: []
created: 2026-12-24T21:43:15Z
type: task
priority: 2
assignee: Andre Silva
parent: fee-0jfd
tags: [cmd, improvements, implementation]
---
# check: run on the lane runner, report deferrals and hints

Move check from its flat worker pool onto the shared lane runner so it serializes per site and honors cooldowns, report the feeds it did not request as deferrals instead of failures, and add hint to its failure entries.

## Design

Part of epic `fee-0jfd`. Depends on `fee-ktbs` for `poll.RunLanes` and
`poll.VerdictFor`.

Spec: [docs/specs/004-improvements/technical-design.md](docs/specs/004-improvements/technical-design.md),
components "Lane runner" and "Selection and envelopes". Requirements 2.10 and
7.1 in
[docs/specs/004-improvements/requirements.md](docs/specs/004-improvements/requirements.md).

`check` is the command an agent runs to probe many subscriptions at once, so
it is the likeliest to trip a rate limit. Moving it onto the lane runner
gives it site serialization and cooldowns with no second implementation.

## Evidence (verified 2026-12-24)

- `check.go` `Check` fetches every target in a flat `errgroup` limited to
  `a.cfg.Concurrency`. It does not group by host and applies no per-host
  delay, so ten feeds of one site are requested at once.
- It sends no conditional-GET validators and writes nothing to the store.
- `CheckFailure` has `feed_url`, `category`, `status`, `message`.
- `CheckResult` has `checked`, `passed`, `failed`, `failures`; `Checked` is
  `len(feeds)` and `ExitCode` reads `Checked` and `Failed`.
- The root package already imports `internal/poll` (`poll.go`).

## Changes in `check.go`

```go
type CheckFailure struct {
	// existing fields unchanged
	Hint string `json:"hint,omitempty"`
}

type CheckDeferral struct {
	FeedURL string `json:"feed_url"`
}

// CheckResult gains:
//   Deferred  int             `json:"deferred"`
//   Deferrals []CheckDeferral `json:"deferrals"`
```

- Replace the `errgroup` loop with `poll.RunLanes`, using
  `poll.Lanes{Concurrency: a.cfg.Concurrency, PerHostDelay:
  a.cfg.PerHostDelay, Warn: a.warnf}`. The visit function fetches, parses,
  records the per-feed error by index, and returns
  `poll.VerdictFor(res, feedErr)`.
- A feed the runner deferred is reported in `deferrals` and is **not** a
  failure (2.10). `check` still writes nothing, so a deferral has no next-due
  time.
- `Checked` counts only the feeds actually requested, so
  `checked == passed + failed` still holds and the exit code ignores
  deferrals.
- `deferrals` serializes as `[]` when empty.
- `hint` on a failure: `core.RemediationHint(status, nil)` for an HTTP
  failure, falling back to the error's `Remedy` (7.1). With a nil due time the
  429 hint has no "next due" sentence.

## Behavior change to record

Same-site feeds are now checked one after another with the per-host delay
between them, where they used to run fully in parallel. A `check` over many
feeds of one site takes longer. This is intended (it is the politeness `poll`
already has) and `fee-ep6c` records it in the changelog.

## What this ticket does NOT do

- `check` still advances no lifecycle and stores nothing.
- Local feeds in the target selection are `fee-dxzx`.

## TDD plan

1. **(tracer)** Three feeds on one site, the first answers 429: `checked` 1,
   `failed` 1, `deferred` 2, two `deferrals` entries, exit code 2, and the
   site received exactly one request.
2. The 429 failure carries a hint naming `--per-host-delay` and no due time.
3. A 401 failure carries a hint naming `--host-header`; a parse failure has no
   `hint` key.
4. No deferrals: raw JSON has `"deferred":0,"deferrals":[]`.
5. Two feeds on one site are requested sequentially (never concurrently) and
   two feeds on different sites concurrently.
6. One `site_cooldown` warning reaches the `Warner`.
7. After a `check` with a cooldown, no feed row changed (compare `list` before
   and after).
8. A 200 with an exhausted budget defers the rest of its lane, and the first
   feed still counts as passed.

## Golden fallout

`internal/command/testdata/schema/check.stdout` and `all.stdout`, and every
scenario golden holding a `check` envelope. Regenerate with `-update`, review,
and record the changed file count in the close note.

## Gotchas

- Existing `check` tests that seed several feeds on one fake host and assume
  parallelism may now take one per-host delay per feed. Set the delay to zero
  in those tests through the config; do not weaken the runner.
- `checkFeedError` already normalizes any error to a `*core.FeedError`; pass
  that to `VerdictFor`.
- Keep failures in feed-selection order; the runner reports by index.

## Acceptance Criteria

- Re-run the evidence checks first; stop and add a note if `Check` changed
  since 2026-12-24.
- `check` serializes requests per site with the per-host delay and stops
  requesting a site after a rate-limit response or an exhausted-budget
  response.
- Feeds not requested are reported in `deferrals`, not in `failures`, and do
  not affect the exit code.
- `checked == passed + failed` holds with deferrals present.
- Failure entries carry `hint` for 401, 403, and 429 and omit it otherwise.
- `check` still writes nothing to the store.
- `make build` is green, goldens regenerated and reviewed.
- Non-obvious decisions are appended to `docs/specs/learnings.md` under this
  ticket's heading.

## Notes

**2026-12-25T11:25:00Z**

Done. `Check` runs on `poll.RunLanes`; the envelope gains `deferred`,
`deferrals`, and `hint` on failures.

Behavior changes for the changelog (`fee-ep6c`): feeds of one site are checked
one at a time with the per-host delay between them, so a check over many feeds
of one site takes longer; and an interrupted check omits the feeds it did not
reach instead of reporting them as failures.

Goldens changed: 2 (`schema/check.stdout`, `schema/all.stdout`).
