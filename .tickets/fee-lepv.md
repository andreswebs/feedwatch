---
id: fee-lepv
status: closed
deps: []
links: []
created: 2026-12-03T13:02:05Z
type: feature
priority: 2
assignee: Andre Silva
tags: [user-feedback, items, schema]
---
# items: add summary_text, a plain-text rendering of summary

## Context

User feedback (feedwatch v0.0.7, daily digest agent):

> The summary field contains raw HTML entities (`&#8217;`, `&#8230;`), and a
> few summaries carry HTML tags or image alt text. To use it as plain text,
> the digest has to strip and decode it. A plain-text version of summary
> (like `content_text` for the body) would make it usable without that step.

`summary` is copied raw from the item description (iTunes summary fallback)
in `Normalize`. `content_text` is already rendered by `htmlToText`, which
decodes entities, strips tags, and keeps block breaks.

## Design

Decisions (agreed with the user):

1. Additive field `summary_text`; `summary` stays raw, mirroring
   `content_html`/`content_text`.
2. Stored column, computed once in `Normalize`. Migration
   `0003_summary_text.sql` adds `summary_text TEXT NOT NULL DEFAULT ''`.
3. No backfill. `refreshItem` rewrites every re-seen item, so items still in
   their feed fill in on the next poll; items gone from their feed stay empty
   and callers fall back to `summary`.
4. Rendering is `htmlToText` unchanged: same semantics as `content_text`
   (entities decoded, tags and `img` alt dropped, blocks become newlines).
5. Emitted by default (`omitempty`), projectable via `--fields`
   (`core.ValidItemFields`, `ProjectItem`, testsupport mirror, store column
   map), blanked by prune on tombstone, not added to `--search`.

## Acceptance Criteria

- `Normalize` test: entities decoded, tags and alt text dropped, iTunes
  fallback rendered, empty summary gives empty `summary_text`.
- Store round-trip persists `summary_text` on insert and refresh; prune
  blanks it.
- Migration applies on a v2 database; `--fields summary_text` projects it.
- `docs/usage.md` (item shape, field list, cron digest uses
  `summary_text`), `docs/library.md`, requirements, and `CHANGELOG.md`
  Unreleased (Added) updated.
- `make build` passes; `markdownlint-cli2` clean.

## Notes

**2026-12-03T13:04:17Z**

Implemented per the design. Migration 0003 adds summary_text; Normalize fills it via htmlToText; store insert/refresh/scan/projection, prune blanking, testsupport mirror, core.ValidItemFields and ProjectItem updated. Tests: TestNormalizeSummaryText (table), refresh and projection assertions in sqlite_test, TestMigrateAddsSummaryTextToExistingItems. Command goldens regenerated with -update; diff is only summary_text insertions and the schema version bump. docs/usage.md, requirements, CHANGELOG, learnings updated. make build passes; smoke test against a local feed shows summary_text decoded and stripped.

**2026-12-03T13:04:24Z**

docs/library.md left unchanged: it does not enumerate item fields, and core.Item godoc carries the new field.

**2026-12-03T13:22:04Z**

Coverage gaps closed with /tdd: TestItemsFieldsSummaryText (CLI --fields summary_text over the in-memory store; fails separately when ValidItemFields, ProjectItem, or the testsupport projection drops the field) and TestPruneBlanksSummaryText (white-box, both prune statements). Earlier tests re-verified to fail on a behavioral break, not only on compile.
