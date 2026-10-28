---
id: fee-uvfz
status: closed
deps: []
links: []
created: 2026-10-28T12:01:55Z
type: task
priority: 2
assignee: Andre Silva
tags: [user-feedback, docs, items]
---
# items: --fetched-since request is already served by --time-field fetched

## Context

User feedback (feedwatch v0.0.6, daily digest agent):

> The crypto-jobs feed (25 of 31 of today's items) publishes no
> `published_at`, so `items --since 24h` systematically drops them
> (`omitted_no_date: 472`). For digest purposes I merged in `poll.items[]`
> to compensate. A `--fetched-since` time filter (using `fetched_at`, which
> is always set) would make undated feeds digestable without that
> workaround. `--time-field fetched` exists for sorting but not for the
> `--since`/`--until` bound.

## Investigation findings

- The premise is wrong. `--time-field` is the axis for `--since`/`--until`
  (`ItemsRequest.TimeField`, usage text "axis for --since/--until"), and
  `--order` is the sort. `items --since 24h --time-field fetched` is exactly
  the requested `--fetched-since 24h`. `docs/usage.md` says this and shows
  the example.
- The confusion comes from the consumer's skill, which documents
  `--time-field fetched` under "Sort by fetched time instead of published"
  next to `--order "fetched desc"`. That fix belongs to the handoff.
- A second cause is feedwatch-side: `schema items` lists `--time-field` with
  only its name, type and default. The skill names `schema` as the source
  of truth, and an agent reading it cannot learn what the flag governs.
  That is `fee-tndv`.

## Decision

No `--fetched-since` flag. The axis flag is the right shape (one flag, two
axes, independent of sort) and adding an alias would give the same bound two
spellings.

## Plan

- `docs/usage.md`, `items` section: add a short "Window versus sort"
  note stating that `--time-field` picks the time the window matches and
  `--order` picks the time results are sorted by, with the two combined in
  one example. The existing `--time-field` bullet already says it; the note
  makes the distinction scannable.
- Record in this ticket's notes that the feature request is satisfied by
  existing behavior, so the next report of it resolves fast.

## Acceptance Criteria

- `docs/usage.md` `items` section carries the window-versus-sort note and
  a combined example.
- `markdownlint-cli2` reports no errors; `make build` passes.

## Notes

**2026-10-28T12:05:45Z**

Resolved without a new flag: --fetched-since is spelled --since <when> --time-field fetched today, and --order is the sort. docs/usage.md items section gained a "Window versus sort" note with the combined example. The skill text that calls --time-field a sort option is corrected in the handoff; the flag-description gap in schema is fee-tndv.
