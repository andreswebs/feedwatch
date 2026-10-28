---
id: fee-7pim
status: closed
deps: [fee-bvwf]
links: []
created: 2026-10-28T12:01:55Z
type: task
priority: 2
assignee: Andre Silva
tags: [user-feedback, docs, items]
---
# docs: cron recipe should window the digest on the fetched axis

## Context

User feedback (feedwatch v0.0.6, daily digest agent):

> The 24h query (published axis) excluded 505 stored items with no
> publication date, and only 19 of the 41 freshly stored items landed in the
> digest window. Backfilled and undated items are invisible to `--since`
> digests. Consider `--time-field fetched` in the daily script for
> guaranteed coverage of newly fetched content.

## Investigation findings

- Agreed. See `fee-icue` for the full analysis: a published-axis window
  misses undated items and dated-but-backfilled items, and the fetched axis
  is the one that answers "what newly arrived". `fetched_at` is never null.
- The reporter's script is outside this repository (handoff). feedwatch's
  own "One cron entry per lane" recipe in `docs/usage.md` has the same
  defect: `items --tag ai --since 24h` on the default axis.
- One subtlety for the recipe text: a digest on the fetched axis with
  `--order published desc` sorts undated items last, which is the readable
  order for a human summary. Window on fetched, sort on published.

## Plan

- `docs/usage.md`, "One cron entry per lane": change the `items` step to
  `--since 24h --time-field fetched`, keep the default published sort, and
  add one sentence saying why (coverage of undated and backfilled items).
- `docs/usage.md`, "Scheduling" intro: one sentence stating the rule
  "window on fetch time for digests".
- Do this after `fee-bvwf`, which edits the same recipe block.

## Acceptance Criteria

- The per-lane cron recipe windows on `--time-field fetched` and explains
  why in one sentence.
- `markdownlint-cli2` reports no errors; `make build` passes.

## Notes

**2026-10-28T12:06:21Z**

The per-lane cron recipe in docs/usage.md now windows on --time-field fetched with a sentence on why, keeping the published sort; the Scheduling intro states the rule once. The daily script itself is in the handoff.
