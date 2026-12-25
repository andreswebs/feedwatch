---
id: fee-w4yo
status: closed
deps: []
links: []
created: 2026-12-24T21:43:15Z
type: task
priority: 1
assignee: Andre Silva
parent: fee-0jfd
tags: [store, improvements, implementation]
---
# store: rate-limit count, feed source, RecordRateLimited, and Defer

Add migration 0004 with the rate_limit_count and source columns, the core.Feed fields and FeedSource type, the two new store.Store methods, the RecordSuccess reset, the source-on-insert rule, and the fetched-only due selection, in both the SQLite store and the in-memory test store.

## Design

Part of epic `fee-0jfd`. No dependency on other tickets. It unblocks the
lifecycle (`fee-4hr9`), `list` (`fee-fm92`), local-feed selection
(`fee-dxzx`), `ingest` (`fee-biyl`), and OPML (`fee-2zq2`).

Spec: [docs/specs/004-improvements/technical-design.md](docs/specs/004-improvements/technical-design.md),
component "Store" and data model "Feed". Requirements 3.12, 3.13, 9.10, and
the store half of 9.11 in
[docs/specs/004-improvements/requirements.md](docs/specs/004-improvements/requirements.md).

Two design decisions land here:

- **Rate-limit outcomes use their own store write.** `RecordRateLimited`
  leaves `failure_count` and `status` alone, so auto-disable cannot fire by
  construction. Reusing `RecordFailure` with a flag was rejected: it keeps the
  two lifecycles one bug apart.
- **A local feed is a row, not a new entity.** A `source` column distinguishes
  it; every query, tag, alias, and item path keeps working.

Decided with the plan owner on 2026-12-24: adding two methods to the public
`store.Store` interface is an accepted compile-time break for external store
implementations, recorded in the changelog by `fee-ep6c`.

This is one ticket because the interface change breaks the build for every
implementer at once; the SQLite store and the in-memory test store must gain
the methods together.

## Evidence (verified 2026-12-24)

- Migrations present: `0001_init.sql`, `0002_feed_tags.sql`,
  `0003_summary_text.sql` in `internal/store/sqlite/migrations/`. The next
  version is 4. They are embedded with `//go:embed migrations/*.sql`.
- `store.Store` implementers in the tree: `internal/store/sqlite` (`*Store`)
  and `internal/testsupport` (`*InMemoryStore`). Test wrappers that embed one
  of them (`FailingUpsertStore`, `ctxCheckStore` in
  `internal/poll/run_interrupt_test.go`, `countingStore` in `app_test.go`)
  inherit new methods through embedding.
- `internal/store/sqlite/feeds.go:14` `feedColumns` is the shared column list
  read by `scanFeed`. `AddFeed` inserts `url, alias, interval_seconds, status,
  tags, created_at, updated_at` and its `ON CONFLICT(url) DO UPDATE SET`
  updates only `alias`, `interval_seconds`, `updated_at`.
- `DueFeeds` filters on `status = 'active'` and the due time, plus tags.
- `recordSuccessExec` resets `failure_count`, `last_error`, `last_error_at`.
- `core.ListFilter` has `Status`, `Tags`, `Match`.

## 1. Migration `0004_rate_limit_and_source.sql`

```sql
ALTER TABLE feeds ADD COLUMN rate_limit_count INTEGER NOT NULL DEFAULT 0;
ALTER TABLE feeds ADD COLUMN source TEXT NOT NULL DEFAULT 'http';
```

The store schema version goes from 3 to 4. The existing
`core.ErrSchemaTooNew` guard already makes an older binary exit 65 against a
migrated store; no new guard code. The output contract version
(`feedwatch.SchemaVersion`) stays 1: every envelope change in this epic is
additive.

## 2. `core`

```go
type FeedSource string

const (
	SourceHTTP  FeedSource = "http"
	SourceLocal FeedSource = "local"
)

type Feed struct {
	// existing fields unchanged
	Source         FeedSource // "http" unless created as a local feed
	RateLimitCount int        // consecutive rate-limit responses
}

type ListFilter struct {
	// existing fields unchanged
	Source FeedSource // "" matches any source
}
```

## 3. `store/store.go`

```go
// RecordRateLimited sets last_error, last_error_at and next_due_at, and
// increments the consecutive rate-limit count. It does not change
// failure_count or status. It returns the new count.
RecordRateLimited(ctx context.Context, url, msg string, at, nextDue time.Time) (count int, err error)

// Defer sets next_due_at and nothing else.
Defer(ctx context.Context, url string, nextDue time.Time) error
```

Contract changes to existing methods, to state in their doc comments:

- `RecordSuccess` also resets the rate-limit count to zero (3.13).
- `RecordFailure` leaves the rate-limit count alone. Only a success ends a run
  of rate-limit responses.
- `AddFeed` writes `Source` on insert, treating `""` as `SourceHTTP`, and
  never changes it on conflict, so a feed's kind is fixed at creation (9.10).
- `DueFeeds` returns only `SourceHTTP` feeds (9.11).
- `ListFeeds` honors `ListFilter.Source`.

## 4. Both implementations

SQLite (`internal/store/sqlite/feeds.go`): add the two columns to
`feedColumns` and `scanFeed`; add `source` to the `INSERT` and keep it out of
`DO UPDATE SET`; add `source = 'http'` to `DueFeeds`; honor `filter.Source` in
`ListFeeds`; reset `rate_limit_count` in `recordSuccessExec`; implement the
two methods (`UPDATE ... RETURNING rate_limit_count` is available in the
bundled SQLite).

In-memory (`internal/testsupport/store.go`): the same behavior, rule for rule.
The library tests run against it, so a parity gap hides real bugs.

## What this ticket does NOT do

- No caller uses the new methods yet (`fee-4hr9`).
- No envelope reports the new fields yet (`fee-fm92`).
- No selection passes `ListFilter.Source` yet (`fee-dxzx`).

## TDD plan

Write each behavior test for both implementations with identical assertions:
the SQLite tests live in `internal/store/sqlite`, the in-memory ones in
`internal/testsupport/store_test.go`.

1. **(tracer)** Migrate a database populated at version 3: every existing feed
   reads back `Source == SourceHTTP` and `RateLimitCount == 0`, and
   `SchemaVersion` is 4.
2. `RecordRateLimited` three times returns 1, 2, 3; `FailureCount` and
   `Status` are unchanged; `LastError`, `LastErrorAt`, and `NextDueAt` are
   set.
3. `RecordSuccess` after that resets `RateLimitCount` to 0.
4. `RecordFailure` after rate limits leaves `RateLimitCount` unchanged and
   increments `FailureCount`.
5. `Defer` changes `NextDueAt` and nothing else: compare the whole feed before
   and after, field by field.
6. `AddFeed` with `SourceLocal` stores it; a second `AddFeed` of the same URL
   with `SourceHTTP` leaves it local, and the reverse.
7. `DueFeeds` omits a due local feed. `ListFeeds` with `Source: SourceHTTP`
   omits it, with `Source: ""` includes it.
8. `RecordRateLimited` and `Defer` on an unknown URL fail the way
   `RecordFailure` does today.

## Golden and test fallout

The schema version appears in `internal/command/testdata/migrate_status.stdout`
and in tests that assert version 3. Find them all:

```sh
grep -rn 'store_schema_version' --include='*.go' --include='*.stdout' .
```

Record in the close note how many files changed. Documentation examples that
show the version are `fee-ep6c`.

## Gotchas

- `feedColumns` and `scanFeed` must change together; a mismatch fails at scan
  time on every read.
- Keep `source` out of `DO UPDATE SET`. That one omission is what makes the
  kind immutable, the same trick `tags` uses for "omitted preserves".
- An empty `Feed.Source` passed to `AddFeed` means fetched. Every existing
  caller relies on this; do not make it an error.
- `ctxCheckStore` in `internal/poll/run_interrupt_test.go` overrides store
  methods to assert on the context. It inherits the two new methods unchecked,
  which is fine here; `fee-4hr9` decides whether to check them.

## Acceptance Criteria

- Re-run the evidence checks first; stop and add a note if a migration
  numbered 0004 already exists or a third `store.Store` implementer appeared
  since 2026-12-24.
- Migration 0004 applies on a populated version 3 database; existing feeds are
  fetched feeds with a zero rate-limit count.
- `store.Store` has `RecordRateLimited` and `Defer`; both implementations
  satisfy the documented contracts, proven by the same tests.
- `RecordSuccess` resets the rate-limit count; `RecordRateLimited` and `Defer`
  never touch the failure count or status.
- A feed's `Source` cannot change after creation through `AddFeed`.
- `DueFeeds` never returns a local feed; `ListFeeds` filters by `Source`.
- `feedwatch.SchemaVersion` is still 1.
- `make build` is green.
- Non-obvious decisions are appended to `docs/specs/learnings.md` under this
  ticket's heading.

## Notes

**2026-12-25T11:07:57Z**

Migration 0004, `core.FeedSource`, `Feed.Source`, `Feed.RateLimitCount`, `ListFilter.Source`, and the two new `store.Store` methods, in the SQLite store and the in-memory double. Shared rules are proven by one contract function run against both, `testsupport.CheckRateLimitAndSourceContract`.

Drift from the evidence: a third implementer exists, the compile-only `fakeStore` in `store/store_test.go`. It holds no behavior, so work continued and it gained two stubs. Version fallout was 3 files: `migrate_status.stdout`, `err/schema_too_new.stderr`, and `migrate_internal_test.go`. An unknown URL is a silent no-op in both new methods, as in `RecordFailure`.
