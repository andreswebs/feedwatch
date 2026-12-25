---
id: fee-0c00
status: closed
deps: []
links: []
created: 2026-12-25T12:05:40Z
type: task
priority: 2
assignee: Andre Silva
parent: fee-0jfd
tags: [poll, improvements, implementation]
---
# poll: raise site_cooldown only when feeds were deferred

With one feed on a throttled site the warning says "feeds left unrequested: 0", which repeats the feed's own failure. Raise it only when the cooldown deferred something.

## Design

Part of epic `fee-0jfd`. No dependency on other tickets; blocks the QA gate
`fee-sqai`. Approved by the plan owner on 2026-12-25, after the first round of
implementation.

Spec: Requirement 2.9 in
[docs/specs/004-improvements/requirements.md](docs/specs/004-improvements/requirements.md);
"Lane runner" in
[docs/specs/004-improvements/technical-design.md](docs/specs/004-improvements/technical-design.md).
The specs are already amended.
The QA plan named below is
[docs/specs/004-improvements/manual-qa.md](docs/specs/004-improvements/manual-qa.md).

## Evidence (verified 2026-12-25)

- `internal/poll/lanes.go` `warnCooldown` is called for every cooled lane and
  reports `len(l.deferred)`, 0 included.
- `internal/poll/lanes_test.go` pins a warning with `deferred: 0`, near line
  119.
- QA cases that read the warning with a single feed on the site:
  TC-RATELIMIT-006 takes `wait_seconds` from the warning of `check`, and
  TC-RATELIMIT-007 expects two `site_cooldown` warnings.

## How

Skip the warning when the lane deferred nothing. This covers both causes of a
cooldown: a refused last feed, and a last feed that succeeded with no requests
remaining. The cooldown itself, the deferrals, and the lifecycle do not change.

## Gotchas

- `feed_rate_limited` is a different warning and stays as it is.
- `check` reports no `retry_after`, so with a single feed it no longer shows the
  wait anywhere. That is accepted.
- Rework TC-RATELIMIT-006 to read the wait from `poll`, one feed at a time, for
  example `feedwatch poll --force "${URL}" | jq '.failures[0].retry_after'`.
  Drop the sentence on warnings from TC-RATELIMIT-007; `retry_after` 3600
  already shows the unknown wait. Re-run TC-RATELIMIT-008, TC-RATELIMIT-009, and
  TC-HINT-001 as well and correct any that relied on the warning.

## TDD plan

1. **(tracer)** Change the pinned test: a lane with one feed and a cooldown
   verdict raises no warning; a lane with two raises one with `deferred` 1.
2. A successful last feed with no requests remaining raises none.
3. The stderr of a single-feed `poll` against a 429 carries no `site_cooldown`.

## Docs

- `docs/usage.md`: the warnings table and "Rate limits".
- `CHANGELOG.md`: the warning is still unreleased; amend its entry only if it
  describes when it is raised.
- QA plan: as above.

## Acceptance Criteria

- Re-run the evidence checks first; stop and add a note if the cited code
  changed since 2026-12-25.
- `site_cooldown` appears exactly when at least one feed of the site was
  deferred, for `poll` and `check`.
- Every QA case named above passes against the built binary.
- The user guide and the QA plan are updated as described above.
- `make build` is green, and any regenerated golden was reviewed.
- Non-obvious decisions are appended to `docs/specs/learnings.md` under this
  ticket's heading.

## Notes

**2026-12-25T12:13:58Z**

Done. `RunLanes` warns only for a lane that has deferrals, whichever response
started the cooldown. The lane's `cooled` field had no other use and is gone.

TC-RATELIMIT-006 now reads the wait from `poll`; its subscriptions moved into the
steps. TC-RATELIMIT-001, 004, and 006 to 010 and TC-HINT-001 were run against the
built binary and match their expectations.
