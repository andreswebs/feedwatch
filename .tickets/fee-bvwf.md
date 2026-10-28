---
id: fee-bvwf
status: closed
deps: []
links: []
created: 2026-10-28T12:01:55Z
type: task
priority: 2
assignee: Andre Silva
tags: [user-feedback, docs, poll]
---
# docs: cron recipe should project the poll step with --fields

## Context

User feedback (feedwatch v0.0.6, daily digest agent):

> The digest pipeline required parsing a 3.7 MB combined log because the
> `poll` step carried full `content_html` and `content_text` for all 46 new
> items, and the script's output is not section-splittable with simple
> tooling. A `--fields` projection on the poll step of the daily script
> (e.g. `poll --force --fields title --fields feed_url`) would shrink this
> about 100x. The docs say `poll --fields` exists as of v0.0.6.

## Investigation findings

- `poll --fields` landed in `fee-5ggw` and is in v0.0.6. The reporter's
  script predates it.
- The script is outside this repository (handoff). The same weakness is in
  feedwatch's own cron recipe: the "One cron entry per lane" script in
  `docs/usage.md` runs `poll --force --tag ai --timeout 20s --concurrency
  12` unprojected, then a projected `items` query. Anyone copying the recipe
  gets the 3.7 MB poll envelope.
- In a poll-then-query digest the poll `items[]` are redundant with the
  `items` query that follows, so the recipe only needs enough of each new
  item to log what arrived.

## Plan

- `docs/usage.md`, "One cron entry per lane": add `--fields title
  --fields feed_url` to the poll step, with a sentence explaining that the
  projection keeps the poll envelope small because the `items` query that
  follows is the digest's source of content. Mention that the full item is
  still stored.
- `docs/usage.md`, "cron" one-liner: leave the plain `poll` as is (it is
  the append-items-to-JSONL pattern, where the content is the point), but
  add a second line showing the projected form for a counts-only log.
- `README.md`: check the poll example near the top and add `--fields` to
  the scheduling pointer if it shows a cron form.

## Acceptance Criteria

- Both cron recipes in `docs/usage.md` show `poll --fields` where the poll
  envelope is not the digest content.
- `markdownlint-cli2` reports no errors; `make build` passes.

## Notes

**2026-10-28T12:06:05Z**

Both cron recipes in docs/usage.md now show poll --fields: the one-liner gained a projected sibling for a counts-only log, and the per-lane script projects its poll step to title and feed_url with a sentence on why. README has no cron form, nothing to change there. The script itself is in the handoff.
