---
id: fee-xxga
status: closed
deps: []
links: []
created: 2026-10-28T12:01:54Z
type: task
priority: 2
assignee: Andre Silva
tags: [user-feedback, docs, items]
---
# docs: items envelope and omitted_no_date are undocumented in the agent skill

## Context

User feedback (feedwatch v0.0.6, daily digest agent):

> `items` now returns an envelope `{schema_version, ok, omitted_no_date,
> items[]}`. The wrapper and `omitted_no_date` are not in the skill docs,
> which imply a bare list. The field is genuinely useful for spotting undated
> feeds; the skill should document the envelope.

## Investigation findings

- feedwatch's own docs are correct. `docs/usage.md` (Output contract section)
  documents the `schema_version` and `ok` head on every envelope, and the
  `items` section documents `omitted_no_date` (absent when zero) and the
  stderr info line. `schema items` exposes `omitted_no_date` as an integer
  property of the output schema.
- The gap is in the consumer's skill (outside this repository), which shows
  a bare `poll` body without the head and never shows an `items` envelope.
  That is handled by the handoff, not by this ticket.
- One feedwatch-side weakness remains: the `items` section's worked examples
  never show an envelope that carries `omitted_no_date`, so a reader who
  skims examples rather than prose never sees the field in context.

## Plan

- In `docs/usage.md`, `items` section, add one example invocation whose
  stdout shows `omitted_no_date` alongside `items`, and the matching stderr
  info line, next to the existing `--time-field fetched` example.
- Confirm `docs/library.md` describes `ItemsResult.OmittedNoDate` for
  embedders; add a sentence if it does not.
- No code change. No CHANGELOG entry (docs only).

## Acceptance Criteria

- `docs/usage.md` shows an `items` envelope carrying `omitted_no_date` with
  the stderr line that accompanies it.
- `docs/library.md` mentions `OmittedNoDate` on `ItemsResult`.
- `markdownlint-cli2` reports no errors on the touched files.
- `make build` passes.

## Notes

**2026-10-28T12:05:25Z**

Added an items example in docs/usage.md whose stdout carries omitted_no_date and whose stderr shows the info line with its hint; docs/library.md now names ItemsResult.OmittedNoDate, its JSON key, and that projection preserves it. The skill-side fix is in the handoff.
