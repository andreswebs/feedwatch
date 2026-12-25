---
id: fee-dxzx
status: closed
deps: [fee-w4yo, fee-xhf5, fee-9ayl]
links: []
created: 2026-12-24T21:43:15Z
type: task
priority: 2
assignee: Andre Silva
parent: fee-0jfd
tags: [poll, improvements, implementation]
---
# local feeds are never fetched: selection, named usage error, and add

Exclude local feeds from every unnamed poll and check selection and from the skipped count, fail a poll or check that names a local feed as a usage error before any request, and make add of an existing local feed report it unchanged with a warning.

## Design

Part of epic `fee-0jfd`. Depends on `fee-w4yo` (`Feed.Source`,
`ListFilter.Source`, fetched-only `DueFeeds`), on `fee-xhf5` (the skipped
arithmetic this ticket narrows to fetched feeds), and on `fee-9ayl` (the
`check` target selection this ticket edits after its move to the lane
runner).

Spec: [docs/specs/004-improvements/technical-design.md](docs/specs/004-improvements/technical-design.md),
component "Selection and envelopes", error scenarios "Local feed named in
`poll` or `check`" and "`add` of an existing local feed". Requirements 9.9,
9.11, 9.12, and 10.6 in
[docs/specs/004-improvements/requirements.md](docs/specs/004-improvements/requirements.md).

A local feed's identifier is an opaque name that must never be dereferenced:
it may be a `urn:`, a `file://` path, or an internal URL. Nothing in `poll`,
`check`, or `add` may send a request for it.

Decided with the plan owner on 2026-12-24: naming a local feed in `poll` or
`check`, alone or beside fetched feeds, is a usage error (exit 64). Silently
dropping it was rejected because a narrowed selection is not observable from
stdout and the exit code.

## Evidence (verified 2026-12-24)

- `internal/poll/select.go` `selectFeeds`: the named path calls
  `Store.GetFeed` per reference and returns the feeds as is; the forced path
  is `Store.ListFeeds(activeIn(filter))`; the due path is `Store.DueFeeds`.
- `internal/poll/run.go` `skippedCount` lists `activeIn(filter)` too, so the
  forced selection and the skipped count measure the same set by sharing
  `activeIn`.
- `check.go` `checkTargets` has the same two shapes: named references, or
  `ListFeeds` with `Status: core.FeedActive`.
- `add.go` `Add` runs in this order: `req.Validate()` (rejects anything that
  is not an absolute http or https URL), fetch and parse, **then** open the
  store and look the feed up with `feedIsNew`. So today an existing feed is
  re-fetched before `add` learns it exists.
- `add`, `discover`, and `import` each gate on `isAbsoluteHTTPURL`.

## 1. Unnamed selections (9.11)

- `activeIn` also sets `Source: core.SourceHTTP`, which narrows the forced
  selection and the skipped count together.
- The due path needs nothing: `DueFeeds` is fetched-only since `fee-w4yo`.
- `checkTargets` sets `Source: core.SourceHTTP` on its unnamed path.

Result: a local feed is never requested, and never counted in `polled`,
`skipped`, `deferred`, or `checked`, whether the run is due-only, forced, or
by tag. No warning, no error: an unnamed selection simply does not contain
it.

## 2. Named selections (9.12)

In both `selectFeeds` and `checkTargets`, after **all** names resolve, if any
resolved feed has `Source == core.SourceLocal`, return a usage-category
`*core.FeedError` (exit 64) before the lane runner starts, so no request is
sent for any feed, fetched ones included. The message lists every local feed
named. Set `Remedy` to point at `ingest`, for example:

```text
local feeds are not fetched; supply their content with 'feedwatch ingest <feed>'
```

An unknown name still fails first, as today.

## 3. `add` of an existing local feed (9.9)

After `req.Validate()` and **before** the fetch, look the URL up. When it
identifies a local feed: return the existing feed with `created: false`, send
no request, change nothing (alias, interval, and tags flags are ignored), and
raise a `feed_is_local` warning through `a.warnf` whose hint says that
changing its kind requires `rm` and then `add`. Exit code 0, consistent with
the idempotent re-add of a fetched feed.

Interpretation recorded here, flag it in the close note if it proves wrong:
9.9 applies to a local feed whose identifier passes `add`'s existing syntax
check, that is, an http or https identifier. A local feed named `urn:x` or
`file:///x` is rejected by `req.Validate()` first, as any non-HTTP URL is
(10.6). That keeps "no store access before syntactic validation" and never
accepts a non-HTTP string in `add`.

## What this ticket does NOT do

- It does not create local feeds (`fee-biyl`, `fee-2zq2`). Tests seed them
  through the store with `Source: core.SourceLocal`.
- `items`, `prune`, `tag`, `tags`, `rm`, `enable`, and `disable` are not
  changed; they ignore `source`.

## TDD plan

1. **(tracer)** `poll --force` with one fetched and one local feed: the fake
   fetcher sees only the fetched URL, and `polled` is 1.
2. Due-only `poll` with a local feed present: `skipped` does not count it.
3. `poll --tag x --force` where both feeds carry `x`: only the fetched one is
   requested.
4. `poll local-alias` exits 64, sends no request, and stderr names the feed
   and `ingest`.
5. `poll fetched-alias local-alias` exits 64 and sends **no** request, not
   even for the fetched feed.
6. `poll unknown local-alias` fails on the unknown name, as before.
7. Tests 1, 4, and 5 again for `check`.
8. `add https://example.org/source` where that URL is a local feed: no
   request, `created` false, one `feed_is_local` warning, the row unchanged,
   exit 0.
9. `add file:///x` and `add urn:x` still exit 64 from validation, whether
   or not a local feed has that identifier.

## Gotchas

- Do the local check after resolving every name, so the error can list all of
  them and so an unknown name keeps its existing precedence.
- `add` now opens the store before fetching, which means a first `add` on a
  fresh machine creates the store directory even when the fetch then fails.
  Check the existing "nothing is left behind" tests in `add_test.go`
  (`wantNoFeeds`) and adjust only what the reordering legitimately changes: no
  feed row may be left behind.
- `activeIn` is shared on purpose; do not add the source filter in one caller
  only.

## Acceptance Criteria

- Re-run the evidence checks first; stop and add a note if `selectFeeds`,
  `checkTargets`, or the order of steps in `Add` changed since 2026-12-24.
- No `poll` or `check` selection that does not name feeds ever requests or
  counts a local feed.
- Naming any local feed in `poll` or `check` exits 64 with no request sent,
  and the error directs the caller to `ingest`.
- `add` of a URL that identifies a local feed sends no request, leaves the
  feed local and unchanged, reports `created: false`, and warns
  `feed_is_local`.
- `add`, `import`, and `discover` still reject non-HTTP URLs.
- `make build` is green.
- Non-obvious decisions are appended to `docs/specs/learnings.md` under this
  ticket's heading.

## Notes

**2026-12-25T11:26:31Z**

Done. `activeIn` and `checkTargets` select `source = http`; `poll.RejectLocal`
is the shared usage error for named feeds; `add` looks the feed up before the
fetch and returns a local one unchanged with a `feed_is_local` warning.

`findFeed` in `add.go` replaces `feedIsNew` and returns the feed as well; the
ingest use case can reuse it. The reading of Requirement 9.9 recorded in this
ticket held: a non-HTTP identifier is still refused by `add`'s validation.
