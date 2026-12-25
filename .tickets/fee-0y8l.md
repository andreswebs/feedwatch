---
id: fee-0y8l
status: open
deps: []
links: []
created: 2026-12-25T19:44:51Z
type: bug
priority: 3
assignee: Andre Silva
tags: [output, cli, implementation]
---
# output: render nested values readably under --format text

Under `--format text`, seven commands print nested values as raw Go structs and maps, such as `failures: [{http://host/feed http 404 server returned HTTP 404}]`. Give them readable text. JSON output is not affected.

## Design

Standalone: not part of epic `fee-0jfd`, and it does not block that release.
Found on 2026-12-25 while running the 004 QA plan (`fee-sqai`). It is older than
the 004 improvements: release `v0.0.8` prints `failures` the same way.

[docs/usage.md](docs/usage.md) and [docs/cli-design.md](docs/cli-design.md)
promise that `--format text` gives "terminal-friendly tables".

## Evidence (verified 2026-12-25)

- `internal/output/renderer.go`: `Renderer.Result` calls `RenderText` on values
  that implement `TextRenderer`. All others go to `renderText`, which prints each
  field with `%v`.
- `ListResult`, `TagsResult`, `TagResult`, `DiscoverResult`, `PruneResult`,
  `ItemsResult`, and `ProjectedItemsResult` implement `RenderText` and read well.
- These do not, and carry nested values:

  | Command             | Fields printed raw                             |
  | ------------------- | ---------------------------------------------- |
  | `poll`              | `items`, `failures`, `renamed`, `deferrals`    |
  | `check`             | `failures`, `deferrals`                        |
  | `ingest`            | `items`, as structs, or maps with `--fields`   |
  | `import`            | `failed`                                       |
  | `enable`, `disable` | `feed`                                         |
  | `schema`            | `exit_codes`, and any populated list of fields |

- Fields lose their names, absent values leave only a gap, and times print in Go's
  default format instead of RFC 3339.

## How

Prefer `RenderText` methods on the result types over a cleverer reflective
fallback, as `list.go` and `items.go` do, and reuse their table helpers.

- Print the counts first, as now, then one table for each list that is not empty,
  with the JSON field names as headings and `-` for an absent value.
- `ingest` and `poll` print their items as `items` does.
- `enable` and `disable` print the feed as a one-row `list` table.
- Print times as RFC 3339 in UTC, as in JSON.

## Gotchas

- `poll` and `ingest` render an envelope built by `req.Envelope(res)`, whose type
  depends on `--fields`. Cover both shapes.
- `RenderText` is a method on exported library types, so it is public API.
- Do not change the generic fallback for flat results: `migrate` and `rm` read
  well with it.
- Hints and messages can be long; do not truncate them, since they say what to do.

## TDD plan

1. **(tracer)** `poll --format text` with one failed feed prints a table with the
   feed URL, status, and hint, and no `[{`.
2. `poll` with deferrals, renames, and items, with and without `--fields`.
3. `ingest`, `check`, `import`, `enable`, `disable`, and `schema`.
4. JSON output of every command is byte for byte what it was.

## Docs

- `docs/usage.md`: correct any example of text output that changes.
- `CHANGELOG.md`: an entry under "Changed", or "Fixed" when that section exists.

## Acceptance Criteria

- Re-run the evidence checks first; stop and add a note if the cited code changed
  since 2026-12-25.
- No command prints a raw Go struct, map, or default time format under
  `--format text`.
- JSON output is unchanged.
- `CHANGELOG.md` has the entry described above.
- `make build` is green, and any regenerated golden was reviewed.
- Non-obvious decisions are appended to `docs/specs/learnings.md` under this
  ticket's heading.
