---
id: fee-vkex
status: closed
deps: []
links: []
created: 2026-12-25T12:05:40Z
type: task
priority: 2
assignee: Andre Silva
parent: fee-0jfd
tags: [core, improvements, implementation]
---
# core: refuse Accept-Encoding as a configured header

A configured Accept-Encoding switches off the HTTP client's own decompression, so the parser receives compressed bytes. Refuse it like the other headers the client manages.

## Design

Part of epic `fee-0jfd`. No dependency on other tickets; blocks the QA gate
`fee-sqai`. Approved by the plan owner on 2026-12-25, after the first round of
implementation.

Spec: Requirement 8.10 in
[docs/specs/004-improvements/requirements.md](docs/specs/004-improvements/requirements.md);
"Header entries" in
[docs/specs/004-improvements/technical-design.md](docs/specs/004-improvements/technical-design.md).
The specs are already amended.
The QA plan named below is
[docs/specs/004-improvements/manual-qa.md](docs/specs/004-improvements/manual-qa.md).

## Evidence (verified 2026-12-25)

- `net/http` decompresses a response only when it set `Accept-Encoding` itself.
- `core/headers.go` `managedHeaders` lists six names and not this one, so
  `--host-header 'example.org=Accept-Encoding: gzip'` is accepted and the feed
  then fails to parse.
- The comment above the list says these are the names "the HTTP client or the
  conditional-GET logic owns", which already describes this one.

## How

Add the name to `managedHeaders`. It is then refused at both scopes, whatever
its letter case, with exit 64, from flags and from environment variables.

## Gotchas

- Design Property 12 covers every forbidden name: check that its generator reads
  `managedHeaders` or gains the name.
- Search the docs and the QA plan for places that list the forbidden names.

## TDD plan

1. **(tracer)** `Validate` rejects `Accept-Encoding` globally and per host.
2. The command exits 64 for the flag and for the environment variable.

## Docs

- `docs/usage.md` and `docs/library.md`: wherever the refused names are listed.
- `CHANGELOG.md`: the header entry is still unreleased, so no separate entry is
  needed; amend it if it lists the names.
- QA plan: add the name to the case that tries refused headers.

## Acceptance Criteria

- Re-run the evidence checks first; stop and add a note if the cited code
  changed since 2026-12-25.
- `Accept-Encoding` is refused at both scopes with exit code 64.
- The user guide and the QA plan are updated as described above.
- `make build` is green, and any regenerated golden was reviewed.
- Non-obvious decisions are appended to `docs/specs/learnings.md` under this
  ticket's heading.

## Notes

**2026-12-25T12:12:49Z**

Done. `Accept-Encoding` is in `managedHeaders` in `core/headers.go`, so it is
refused at both scopes, in any letter case, from flags and the environment. The
generator of design Property 12 keeps its own list of names and gained this one.
`docs/library.md` and `CHANGELOG.md` do not list the refused names, so neither
changed.
