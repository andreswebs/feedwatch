---
id: fee-2zq2
status: closed
deps: [fee-w4yo]
links: []
created: 2026-12-24T21:43:15Z
type: task
priority: 2
assignee: Andre Silva
parent: fee-0jfd
tags: [cmd, improvements, implementation]
---
# OPML: export and import local feeds as feedwatch-local outlines

Write a local feed to export as an outline of type feedwatch-local with a feedwatchId attribute and no xmlUrl, and make import create local feeds from such outlines without requesting them. One ticket because a half-implemented round trip loses subscriptions silently.

## Design

Part of epic `fee-0jfd`. Depends on `fee-w4yo` for `core.Feed.Source` and the
store's source-on-insert rule.

Spec: [docs/specs/004-improvements/technical-design.md](docs/specs/004-improvements/technical-design.md),
component "Selection and envelopes" (the `export` and `import` bullets), data
model "OPML outline", error scenario "Unusable local outline on import".
Requirements 9.24 to 9.27 and 10.6 in
[docs/specs/004-improvements/requirements.md](docs/specs/004-improvements/requirements.md).

Decided with the plan owner on 2026-12-24:

- `export` writes a local feed as an outline of type `feedwatch-local` with
  its identifier in a `feedwatchId` attribute and **no** `xmlUrl`. An `xmlUrl`
  plus a marker attribute was rejected: other readers would try to subscribe
  to the identifier.
- `import` creates local feeds from such outlines.

```xml
<outline type="feedwatch-local" text="source" title="source"
         category="news" feedwatchId="https://example.org/source"/>
```

Export and import are one ticket deliberately: with only the write side,
`export` would emit outlines that `import` silently drops, and a backup would
lose every local subscription without a single failed entry.

## Evidence (verified 2026-12-24)

- `internal/opml/opml.go` `walk`: an outline is a feed when it has `xmlUrl` or
  `url`; otherwise it is reported as invalid only when its type is `rss`,
  `atom`, or `rdf` (`isFeedType`); otherwise it is ignored as a folder. So a
  `feedwatch-local` outline with no `xmlUrl` is **silently ignored** today,
  by this binary and by every older one.
- `exportOutline` has `Type`, `Text`, `Title`, `XMLURL` (no `omitempty`), and
  `Category` (`omitempty`, after `XMLURL` because `encoding/xml` emits
  attributes in field order). `Write` hardcodes `Type: "rss"`.
- `opml.Feed` has `XMLURL`, `Title`, `Tags`.
- `export.go` `Export` maps every listed feed to an `opml.Feed`.
- `import.go` `Import` runs three phases: sequential classification against
  the existing URLs, concurrent validation (`validateCandidates`, which
  fetches), sequential subscribe. Existing feeds are tracked in a
  `map[string]bool` of URLs, with no notion of kind. `ImportFail` has `xmlUrl`
  and `reason`.

## 1. `internal/opml/opml.go`

```go
const typeLocal = "feedwatch-local"

type Feed struct {
	// existing fields unchanged
	Local bool // parsed from, and written as, a feedwatch-local outline
}
```

Parse side, on `outline`:

```go
FeedwatchID string `xml:"feedwatchId,attr"`
```

- In `walk`, an outline of type `feedwatch-local` is a local entry: a `Feed`
  with `Local: true` and the `feedwatchId` value carried in the existing
  `XMLURL` field (document the dual meaning on the field).
- Any `xmlUrl` or `url` on such an outline is ignored. One with an empty
  `feedwatchId` is reported in `invalid`.

Write side, on `exportOutline`, appended **after** `Category`:

```go
FeedwatchID string `xml:"feedwatchId,attr,omitempty"`
```

- `exportOutline.XMLURL` also gains `omitempty`.
- A local feed is written with `Type: typeLocal`, the identifier in
  `FeedwatchID`, and an empty `XMLURL`; the label and the `category` tags are
  written as for a fetched feed (9.24).

## 2. `export.go`

Set `Local` from `f.Source == core.SourceLocal`. `export --tag` filters local
and fetched feeds alike.

## 3. `import.go`

- Track the kind of each existing feed, not only its presence.
- In the sequential classification phase, for a local entry:
  - identifier already names a **local** feed: `Skipped++` (9.26);
  - identifier already names a **fetched** feed: a `Failed` entry with a
    reason, nothing changed (9.27);
  - identifier is not an absolute URI (it must parse and have a non-empty
    scheme): a `Failed` entry (9.27);
  - otherwise reserve it and add a candidate marked local.
- Local candidates never reach the fetch: `validateCandidates` must skip them
  whatever the validation setting (9.25).
- In the subscribe phase, a local candidate is added with
  `Source: core.SourceLocal`, its alias (same collision rule as fetched
  entries), and its tags.
- A failed local entry reports its identifier in the existing `xmlUrl` field
  of `ImportFail`; no new field.
- An ordinary outline keeps the existing rule: `xmlUrl` must be an absolute
  http or https URL (10.6). An ordinary outline whose `xmlUrl` equals an
  existing local feed's identifier is skipped as already subscribed, and the
  feed stays local.

## What this ticket does NOT do

- Items are not exported; an imported local feed starts empty.
- No change to how fetched feeds are written or read.

## TDD plan

Package tests in `internal/opml/opml_test.go` use inline string fixtures.
Library tests in `export_test.go` and `import_test.go` parse the output back
with `opml.Parse`.

1. **(tracer)** `opml.Write` for a local feed emits `type="feedwatch-local"`,
   `feedwatchId`, and **no** `xmlUrl` attribute at all.
2. `opml.Parse` reads that outline back as `Feed{Local: true}` with the
   identifier, title, and tags.
3. A `feedwatch-local` outline with no `feedwatchId` lands in `invalid`.
4. `App.Export` writes local feeds as local outlines and fetched feeds exactly
   as before.
5. **Full round trip**: one fetched and one local feed, each with an alias and
   tags; `export`; `import` into a fresh store with validation **on** and a
   fetcher that fails the test if asked for the local identifier. Both feeds
   come back with the same kind, alias, and tags.
6. Re-importing the same file: both entries count as skipped.
7. A local outline whose identifier is an existing fetched feed: one `failed`
   entry, the feed still fetched, the import continues.
8. A local outline with `feedwatchId="not a uri"`: one `failed` entry.
9. A local outline with a `urn:` identifier imports fine; a regular outline
   with `xmlUrl="file:///x"` is still rejected.

## Golden fallout

`internal/command/testdata/opml/export.stdout` must be **unchanged**: its feed
is a fetched feed, and both new attributes are `omitempty`. If it changed, an
`omitempty` is missing or the attribute order moved.

## Gotchas

- Attribute order follows struct field order. Append `FeedwatchID` last so
  existing outlines stay byte-identical.
- `validateCandidates` returns a position-indexed slice; skipping local
  candidates must keep the indexes aligned with `candidates`.
- An older feedwatch ignores a `feedwatch-local` outline without reporting it
  (see the evidence). `fee-ep6c` states that in the changelog; it is not
  "reported as invalid".
- Both this ticket and `ingest.go` (`fee-biyl`) need an "absolute URI of any
  scheme" check. Whichever lands first adds one helper beside
  `isAbsoluteHTTPURL` in `add.go`; the other reuses it.

## Acceptance Criteria

- Re-run the evidence checks first; stop and add a note if `walk`,
  `exportOutline`, or the three phases of `Import` changed since 2026-12-24.
- `export` writes a local feed as a `feedwatch-local` outline with
  `feedwatchId`, no `xmlUrl`, and its alias and tags.
- `import` creates the local feed from such an outline without requesting it,
  with validation on or off.
- An already existing local feed is counted as skipped; a non-URI identifier
  or one naming a fetched feed is a failed entry and the import continues.
- A local feed survives an export and re-import with its kind, alias, and
  tags.
- The export of a store with only fetched feeds is byte-identical to before.
- `make build` is green.
- Non-obvious decisions are appended to `docs/specs/learnings.md` under this
  ticket's heading.

## Notes

**2026-12-25T11:31:56Z**

Done. `internal/opml` has `Feed.Local`; `export.go` and `import.go` map it to and
from `core.Feed.Source`. The evidence checks still held before the change.

`opml/export.stdout` is unchanged. An outline typed `feedwatch-local` with an
`xmlUrl` but no `feedwatchId` is a failed entry, never a fetched feed.

For the next person: a feed with no alias comes back with its address as alias,
as fetched feeds always did, because the outline label becomes the alias.
`fee-ep6c` must state in the changelog that an older feedwatch silently ignores
these outlines.
