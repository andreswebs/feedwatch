---
id: fee-biyl
status: closed
deps: [fee-w4yo, fee-1y4n]
links: []
created: 2026-12-24T21:43:15Z
type: task
priority: 2
assignee: Andre Silva
parent: fee-0jfd
tags: [core, improvements, implementation]
---
# ingest use case: record a caller-supplied feed document

Add App.Ingest, which parses a feed document from a byte stream with the same decoding, normalization, and dedup rules as poll and records its items against a local feed, creating the feed on request, with an unparseable document failing as a data error.

## Design

Part of epic `fee-0jfd`. Depends on `fee-w4yo` (`core.SourceLocal` and the
store's source-on-insert rule) and on `fee-1y4n` (`FeedError.Remedy`, used
for the `--create` hint). The command that wraps this use case is
`fee-29lh`.

Spec: [docs/specs/004-improvements/technical-design.md](docs/specs/004-improvements/technical-design.md),
component "Ingest use case", error scenarios "Ingest target missing or of the
wrong kind" and "Unparseable ingested document", Property 14. Requirements
9.2 to 9.8, 9.14 to 9.18, 9.21, and 9.23 in
[docs/specs/004-improvements/requirements.md](docs/specs/004-improvements/requirements.md).

Some sources no longer publish a feed over HTTP, but a caller can still
produce an equivalent feed document by other means. `Ingest` lets that
document benefit from feedwatch's storage, deduplication, and history
queries. It reuses the parser, the dedup key, and the item upsert that `poll`
uses, so formats and rules cannot diverge.

The library takes an `io.Reader`. Opening a file and detecting a terminal are
frontend concerns.

## Evidence (verified 2026-12-24)

- `internal/poll/consume.go` `consumeSuccess` is the model: set
  `items[i].DedupKey = parse.DedupKey(items[i])`, call `Store.UpsertItems`,
  which returns only unseen items, then record the success.
- `internal/fetch/charset.go:28` `decodeBody(raw []byte, contentType string)`
  is unexported; it has one production caller (`internal/fetch/http.go`) and
  five test call sites in `charset_internal_test.go`.
- `Parser.Parse(ctx, body, baseURL)`. In `internal/parse/normalize.go` the
  item's `BaseURL` is
  `firstNonEmpty(raw.XMLBase, it.Link, feedBase, feedURL)`, where `feedURL` is
  the `baseURL` argument: it is consulted **last**.
- `Store.GetFeed` resolves a URL or an alias; a missing feed is a
  usage-category `*core.FeedError` (`feedIsNew` in `add.go` relies on that).
- `core.ErrSchemaTooNew` is the existing exit-65 sentinel, built with
  `terr.New`; `internal/store/sqlite/migrate.go` raises it by wrapping with
  `%w`. Every `terr.New` sentinel is enumerated by `schema` through
  `terr.All`.
- `PollRequest.Envelope` and `PollResult.Project` in `poll.go` implement
  `--fields`; `validateItemFields` rejects unknown names.

## 1. New file `ingest.go`

```go
type IngestRequest struct {
	Feed    string   `arg:"feed"`
	File    string   `flag:"file" usage:"read the document from FILE instead of standard input"`
	Create  bool     `flag:"create" usage:"create the feed as a local feed when it does not exist"`
	Alias   string   `flag:"alias" usage:"alias for a created feed"`
	Tags    []string `flag:"tag" values:"list" usage:"tag for a created feed (repeatable, or comma-separated)"`
	BaseURL string   `flag:"base-url" usage:"base URL for relative links in the document"`
	Fields  []string `flag:"fields" values:"list" usage:"project new items to a subset of item fields (repeatable, or comma-separated)"`
}

type IngestResult struct {
	Head
	FeedURL  string      `json:"feed_url"`
	Created  bool        `json:"created"`
	Fetched  int         `json:"fetched"`
	NewItems int         `json:"new_items"`
	Deduped  int         `json:"deduped"`
	Items    []core.Item `json:"items"`
}

func (a *App) Ingest(ctx context.Context, req IngestRequest, doc io.Reader) (IngestResult, error)
```

The `values:"list"` tags and the usage wording follow requirement 11 and
`fee-t1ek`; once that ticket has landed, a `[]string` flag field without the
tag panics when the command tree is built. There is no dependency edge: the
tag is inert before then.

`File` exists on the request only so the frontend's reflected flags include
it; `Ingest` never reads it (9.23).

Order of work, which matters for "store nothing on failure":

1. `req.Validate()`: unknown `Fields`, invalid `Tags`, and `Alias` or `Tags`
   given without `Create` are usage errors.
2. Resolve `req.Feed` with `Store.GetFeed` (URL or alias, 9.3).
   - Found and not local: usage error, exit 64 (9.6).
   - Not found, no `Create`: usage error, exit 64, with `Remedy` suggesting
     `--create` (9.5).
   - Not found, `Create`: the identifier must be an absolute URI of any
     scheme: `url.Parse` succeeds and `Scheme` is non-empty. Otherwise usage
     error, exit 64 (9.7, 9.8).
3. Read the whole stream, decode it with `fetch.DecodeBody(raw, "")`, and
   parse it with the shared `Parser`, passing `req.BaseURL` as the base URL.
   A parse failure returns an error wrapping the new `core.ErrDataInvalid`
   (9.18).
4. Only now, create the feed if needed: `AddFeed` with
   `Source: core.SourceLocal`, the alias, and the tags (9.4).
5. Set each item's dedup key, `UpsertItems`, and record a success so the
   feed's last error clears and its last-fetch time updates.

`fetched` is the parsed item count, `new_items` what the upsert returned,
`deduped` their difference, `items` the new items (9.15). `Envelope` and
`Project` mirror `PollRequest` so `--fields` behaves the same (9.16).

## 2. `--base-url` is a fallback

Decided with the plan owner on 2026-12-24: `--base-url` takes the position
the feed URL has in `poll`. It becomes an item's `base_url` only when neither
the item nor the document declares a link (9.21). That is exactly what
passing it as the parser's `baseURL` argument does, so no parser change is
needed. When it is empty, pass an empty string: **never** pass the local
feed's identifier in its place, since the identifier is opaque and may not be
a URL at all.

## 3. Supporting changes

- `core/errors.go`: `ErrDataInvalid = terr.New("invalid_feed_document", 65,
  ...)` with a hint that the document must be RSS, Atom, or JSON Feed.
- `internal/fetch/charset.go`: export `decodeBody` as `DecodeBody` and update
  its six call sites.

## What this ticket does NOT do

- No command, no file reading, no terminal detection, no exit-74 path
  (`fee-29lh`).
- No OPML (`fee-2zq2`).
- The identifier is stored and compared but never passed to a `Fetcher`.

## TDD plan

1. **(tracer)** Ingest a three-entry Atom fixture with `Create` into an empty
   store: `created` true, `fetched` 3, `new_items` 3, `deduped` 0, and the
   feed has `Source == core.SourceLocal`.
2. The same document again: `new_items` 0, `deduped` 3, `created` false, and
   the stored item set is unchanged (9.17).
3. Property 14 (`testing/quick`, `MaxCount: 200`, tagged
   `**Feature: 004-improvements, Property 14: ...**`): for documents drawn from
   the fixture corpus with randomly permuted and duplicated entries, a second
   ingest reports `new_items == 0` and `deduped == fetched`, and the stored
   set is equal. Run it against the in-memory SQLite store.
4. Each supported format parses: RSS 2.0, RSS 1.0, Atom, JSON Feed, and the
   Latin-1 and UTF-16 fixtures in `cmd/qafixtures/feeds/` (9.2).
5. Target by alias works; an unknown feed without `Create` exits 64 with a
   hint naming `--create`; a fetched feed exits 64 and stores nothing.
6. `Create` with `not a uri` exits 64; with `urn:example:feed` and with
   `file:///x` it succeeds and no fetch happens (inject a fetcher that fails
   the test if called).
7. An HTML document: error `errors.Is(err, core.ErrDataInvalid)`, no item
   stored, the feed's failure count unchanged, and, with `Create`, **no feed
   row created**.
8. `BaseURL` set and a document with no links: items carry it as `base_url`.
   A document that declares its own link: items carry the document's link.
9. `Fields: ["title"]` projects items as `poll --fields title` does; an
   unknown field is a usage error before anything is read.
10. On a local feed with ingested items, the library `Items`, `Tag`, `Tags`,
    `Disable`, `Enable`, `Prune`, and `Rm` use cases behave as for a fetched
    feed (9.14). A disabled local feed still accepts an ingest.

## Gotchas

- Parse before any write. With `Create`, the feed row is inserted only after
  a successful parse, or an unparseable first document leaves an empty
  subscription behind.
- A parse failure must not go through the failure lifecycle
  (`poll.RecordFailure`): the feed's failure count stays as it was.
- `terr.New` registers the sentinel globally, so
  `internal/command/testdata/schema/all.stdout` gains an `errors` entry.
  Regenerate that golden and note it.
- `Alias` and `Tags` apply only when this call creates the feed. On an
  existing local feed with `Create` set they are left unchanged; say so in the
  field docs.
- Both `ingest.go` and the OPML import (`fee-2zq2`) need an "absolute URI of
  any scheme" check. Whichever lands first adds one helper beside
  `isAbsoluteHTTPURL` in `add.go`; the other reuses it.

## Acceptance Criteria

- Re-run the evidence checks first; stop and add a note if the parser's base
  URL cascade or `decodeBody`'s call sites (1 production, 5 test) changed
  since 2026-12-24.
- `App.Ingest` accepts every format `poll` parses and applies the same
  decoding, normalization, and dedup key.
- It creates a local feed only with `Create`, only for an absolute URI, and
  only after the document parsed.
- It refuses a fetched feed and an unknown feed without `Create`, as usage
  errors that store nothing.
- An unparseable document fails with `core.ErrDataInvalid` (exit 65), stores
  nothing, and leaves the failure count unchanged.
- Ingesting the same document twice reports zero new items the second time.
- `--base-url` is used only when neither the item nor the document declares a
  link.
- Property 14 has one tagged `testing/quick` test running at least 100
  iterations.
- `make build` is green.
- Non-obvious decisions are appended to `docs/specs/learnings.md` under this
  ticket's heading.

## Notes

**2026-12-25T11:28:21Z**

Done. `App.Ingest` in `ingest.go`; `isAbsoluteURI` beside `isAbsoluteHTTPURL` in
`add.go`, for `fee-2zq2` to reuse; `core.ErrDataInvalid` (exit 65);
`fetch.DecodeBody` exported (1 production and 5 test call sites, as expected).

Usage errors are raised before the document is read. A leniently parsed document
(for example the truncated `malformed.xml` fixture) is accepted, as `poll` does.

For `fee-29lh`: a failing reader returns the read error wrapped with `%w` and no
sentinel, so the command must classify it as an I/O error itself.

Goldens changed: `schema/all.stdout` (new `errors` entry).

**2026-12-25T11:30:00Z**

Correction: no golden changed for this ticket. `schema/all.stdout` masks the `errors` inventory, so the new sentinel does not appear in it.
