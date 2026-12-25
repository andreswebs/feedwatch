---
id: fee-fm92
status: closed
deps: [fee-w4yo]
links: []
created: 2026-12-24T21:43:15Z
type: task
priority: 3
assignee: Andre Silva
parent: fee-0jfd
tags: [cmd, improvements, implementation]
---
# list: report source and rate_limited

Add the source and rate_limited fields to the feed view used by list, enable, and disable, and to the text table.

## Design

Part of epic `fee-0jfd`. Depends on `fee-w4yo` for `core.Feed.Source` and
`core.Feed.RateLimitCount`.

Spec: [docs/specs/004-improvements/technical-design.md](docs/specs/004-improvements/technical-design.md),
component "Selection and envelopes". Requirements 3.12 and 9.13 in
[docs/specs/004-improvements/requirements.md](docs/specs/004-improvements/requirements.md).

An operator needs to see that a feed is being throttled (it stays `active`
with a failure count of 0, so nothing else shows it) and which subscriptions
are local.

## Evidence (verified 2026-12-24)

- `list.go` `FeedView` has `url`, `alias`, `interval`, `tags`, `status`,
  `failures`, `last_error`. `feedView` projects a `core.Feed` onto it.
- `FeedView` is nested in the `list`, `enable`, and `disable` envelopes (its
  `MarshalJSON` comment says so), so a field added here appears in all three.
- `ListResult.RenderText` prints seven columns:
  `URL ALIAS INTERVAL TAGS STATUS FAILURES LAST ERROR`.

## Changes in `list.go`

```go
// FeedView gains:
Source      string `json:"source"`       // "http" or "local"
RateLimited int    `json:"rate_limited"` // consecutive rate-limit responses
```

- Both keys are always present (no `omitempty`): `source` is `http` for a
  fetched feed and `local` for a local feed; `rate_limited` is 0 for a feed
  that was never throttled.
- `feedView` maps an empty `Feed.Source` to `http`, so a store that predates
  the field still renders a valid value.
- `RenderText` gains `SOURCE` and `RATE LIMITED` columns.

The requirement asks for the fields in `list`. They also appear in `enable`
and `disable` because those reuse the view; that is additive and
`fee-ep6c` notes it in the changelog.

## TDD plan

1. **(tracer)** `list` on a store with one fetched feed: raw JSON has
   `"source":"http","rate_limited":0`.
2. A feed with `RateLimitCount` 3 reports `rate_limited` 3 and `failures` 0.
3. A feed added with `core.SourceLocal` (through the store directly; `ingest`
   is a later ticket) reports `source` `local`.
4. Text format prints the two new columns.

## Golden fallout

`internal/command/testdata/schema/list.stdout`, `enable.stdout`,
`disable.stdout`, `all.stdout`, and every scenario golden holding a `list`,
`enable`, or `disable` envelope (for example
`internal/command/testdata/lifecycle/list.stdout`). Regenerate with `-update`,
review, and record the changed file count in the close note.

## Acceptance Criteria

- Re-run the evidence checks first; stop and add a note if `FeedView` changed
  since 2026-12-24.
- `list` reports `source` and `rate_limited` for every feed, in JSON and in
  the text table.
- `rate_limited` is independent of `failures`.
- `make build` is green, goldens regenerated and reviewed.
- Non-obvious decisions are appended to `docs/specs/learnings.md` under this
  ticket's heading.

## Notes

**2026-12-25T11:25:32Z**

Done. Both keys are always present in `FeedView`, so they appear in `list`,
`enable`, and `disable`; the text table gains SOURCE and RATE LIMITED columns.
An empty stored source renders as `http`. No learnings entry: nothing
non-obvious came up.

Goldens changed: 5 (`lifecycle/list.stdout`; `schema/` list, enable, disable,
all).
