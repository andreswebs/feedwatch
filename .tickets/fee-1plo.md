---
id: fee-1plo
status: closed
deps: []
links: []
created: 2026-12-25T12:05:40Z
type: task
priority: 2
assignee: Andre Silva
parent: fee-0jfd
tags: [opml, improvements, implementation]
---
# import: do not turn a feed's own address into its alias

export labels a feed without an alias with its address, because OPML requires a label, and import then stores that label as the alias. Create the feed without an alias when the label is its own address.

## Design

Part of epic `fee-0jfd`. No dependency on other tickets; blocks the QA gate
`fee-sqai`. Approved by the plan owner on 2026-12-25, after the first round of
implementation.

Spec: Requirement 9.28 in
[docs/specs/004-improvements/requirements.md](docs/specs/004-improvements/requirements.md);
"OPML outline" in
[docs/specs/004-improvements/technical-design.md](docs/specs/004-improvements/technical-design.md).
The specs are already amended.
The QA plan named below is
[docs/specs/004-improvements/manual-qa.md](docs/specs/004-improvements/manual-qa.md).

## Evidence (verified 2026-12-25)

- `export.go` `exportTitle` returns the alias, or the feed's URL when there is
  none. OPML requires the label, so `export` stays as it is.
- `import.go`, in the loop that adds the candidates, uses `c.title` as the alias
  whenever it is not empty and not taken.
- Local feeds take the same path, with the identifier in the same field.

## How

Leave the alias empty when `c.title` equals `c.url`. Compare the strings
exactly: `export` writes both from the same value.

## Gotchas

- Do not skip labels that merely look like a URL. A label that differs from the
  entry's address is a name somebody chose.
- Feeds restored by an earlier version keep the alias they were given; this does
  not migrate them.
- Existing goldens or tests may pin an alias equal to the address. Search
  before changing.

## TDD plan

1. **(tracer)** Export a feed without an alias, import into an empty store: the
   feed has no alias.
2. The same for a local feed.
3. A feed with an alias keeps it; a label that is a different URL becomes the
   alias.

## Docs

- `docs/usage.md`: the paragraph on how `import` picks an alias.
- `CHANGELOG.md`: an entry under "Fixed", or "Changed" when that section does
  not exist.
- QA plan: extend the export and import case.

## Acceptance Criteria

- Re-run the evidence checks first; stop and add a note if the cited code
  changed since 2026-12-25.
- A feed without an alias, fetched or local, is still without one after an
  export and an import.
- Every other label behaves as before.
- The user guide and the QA plan are updated as described above.
- `CHANGELOG.md` has the entry described above.
- `make build` is green, and any regenerated golden was reviewed.
- Non-obvious decisions are appended to `docs/specs/learnings.md` under this
  ticket's heading.

## Notes

**2026-12-25T12:13:19Z**

Done. The candidate loop in `import.go` leaves the alias empty when the outline's
label equals the entry's address. `export` is unchanged. The round-trip test is
now `TestSubscriptionsRoundTrip` and covers feeds of both kinds without an alias,
and an alias that is a different URL.

`CHANGELOG.md` has no "Fixed" section for this release, so the entry is under
"Changed".
