---
id: fee-icue
status: closed
deps: []
links: []
created: 2026-10-28T12:01:55Z
type: task
priority: 1
assignee: Andre Silva
tags: [user-feedback, docs, items, cli]
---
# items: undated items are invisible to published-axis --since digests

## Context

Two independent reports on feedwatch v0.0.6 of the same effect, the second
verified by the author:

> `items --since 24h` excluded 482 stored items with no publication date
> (logged nicely on stderr). Feeds that omit `pubDate`, e.g. cryptojobslist
> job posts (`published_at: null`), are permanently invisible to `--since`
> digests. Suggestion: an `--include-undated` flag or an opt-in fallback to
> `fetched_at` when `published_at` is missing.
>
> `items --since 24h` returns 16 items; `items --since 24h --time-field
> fetched` returns 41. Same window, 2.5x difference. 10% of the corpus
> (860 of 8,645 items) has null `published_at`. Yesterday's digest covered
> 19 of 41 freshly stored items. Three directions: (a) COALESCE to
> `fetched_at` on the published axis, (b) document `--time-field fetched`
> as the digest-safe axis, (c) an `--undated` filter flag.

## Investigation findings

- The exclusion is deliberate and not silent. Ticket `fee-aag4` removed the
  `COALESCE(published_at, fetched_at)` fallback because it made undated
  items look freshly published inside every window, and replaced it with the
  `omitted_no_date` envelope count plus a stderr info line. Both are present
  in v0.0.6 and both reports saw them.
- COALESCE would not have closed the 19-of-41 gap. A published-axis 24h
  window also excludes items that carry an old publication date but were
  fetched today (new subscriptions, feeds that were down, backfill batches).
  Only the fetched axis answers "what newly arrived".
- `--time-field fetched` already exists and already governs `--since` and
  `--until`; `fetched_at` is never null, so no item is dropped on that axis.
  The feature the reporters asked for is present. What is missing is
  discoverability: the stderr line names the count and axis but not the
  remedy, and the cron recipe in `docs/usage.md` windows on the published
  axis, so a reader copying it inherits the problem.

## Decision

Docs only, plus a one-line hint. The default stays honest: a publication
window includes only items that declare a publication date. No new flag, no
COALESCE. The digest-safe axis is `--time-field fetched`, and the docs say
so where a digest author looks.

## Plan

- `internal/command/items.go`: add a `hint` attribute to the existing info
  line, naming `--time-field fetched` as the way to window on fetch time.
  Update the test that pins the line.
- `docs/usage.md`, `items` section: state plainly, in its own sentence near
  the top of the `--time-field` bullet, that a digest or "what is new" query
  should use `--time-field fetched`, and why (undated and backfilled items).
- `docs/usage.md`, dates paragraph after the item shape: cross-reference the
  same guidance.
- `README.md`: the quick-start `items --since` example gains a one-line
  comment or sibling example on the fetched axis, so the first thing a
  reader copies is digest-safe.
- The cron recipe change itself is `fee-7pim`.

## Acceptance Criteria

- `items --since 24h` on a store with undated items logs the info line with
  a `hint` attribute naming `--time-field fetched`; the envelope is
  unchanged.
- `docs/usage.md` names `--time-field fetched` as the digest-safe axis in
  the `items` section and the dates paragraph.
- `README.md` shows a fetched-axis example.
- `CHANGELOG.md` Unreleased records the stderr hint under Changed.
- `markdownlint-cli2` reports no errors; `make build` passes.

## Notes

**2026-10-28T12:05:03Z**

Implemented. Stderr info line now carries hint="use --time-field fetched to window on fetch time, which is never null"; envelope unchanged. docs/usage.md --time-field bullet and the dates paragraph name the fetched axis as the digest-safe one and say why (undated plus backfilled items). README quickstart gained a fetched-axis example. CHANGELOG Unreleased/Changed records the hint. Unrelated: golangci-lint 2.15 started flagging two unchecked error-channel receives in daemon/daemon_test.go (pre-existing on a clean tree, blocked make build); replaced the bare receives with the same context.Canceled assertion the file already uses elsewhere.
