---
id: fee-q9nu
status: open
deps: [fee-sqai]
links: []
created: 2026-12-25T02:45:31Z
type: task
priority: 2
assignee: Andre Silva
parent: fee-0jfd
tags: [gate, improvements]
---
# gate: owner sign-off on scope and breaking changes of the 004 improvements

Owner gate, not for an unattended agent: review the finished diff against the scope boundaries, accept the breaking changes as recorded in the changelog, and release the epic for closing.

## Design

**Owner gate.** This ticket carries no `implementation` tag on purpose: it
records decisions only the project owner can make. Part of epic `fee-0jfd`;
the last ticket before the epic closes. Depends on `fee-sqai`, so the manual
QA report is in hand when the sign-off is given.

Spec: requirement 10 (Scope Boundaries) and Appendix A (Compatibility Notes)
of
[docs/specs/004-improvements/requirements.md](docs/specs/004-improvements/requirements.md).

## Scope review

Read the epic's full diff against requirements 10.1 to 10.5. Tests cannot
prove an absence, so this is a reading task:

- no site or publisher name in production code, and no branch keyed on one;
- no authentication flow (token acquisition or refresh);
- no call to a proprietary data API, and no non-feed format converted to
  items;
- no bridge or proxy bundled, launched, or managed;
- no credential written to the store, a file, or a log.

## Breaking changes to accept

Each is recorded in `CHANGELOG.md` by `fee-ep6c` or by the fix that made it. Confirm the entry exists,
reads correctly, and that you still want the change:

| Change                                                               | Who it breaks                                   |
| -------------------------------------------------------------------- | ----------------------------------------------- |
| `store.Store` gains `RecordRateLimited` and `Defer`                  | external store implementations                  |
| `feedwatch.DefaultUserAgent` becomes a function                      | library callers of the constant                 |
| default user agent string changes                                    | publishers that allow-list the old string       |
| `items --feed a,b` no longer selects two feeds                       | callers that joined feeds with a comma          |
| a 429 no longer counts toward auto-disable                           | consumers relying on auto-disable for throttling |
| `check` serializes per site                                          | callers timing `check` across one site          |
| an argument a command does not use exits 64                          | scripts with a stray argument or flags after `-` |
| an unusable environment value exits 78 instead of 70                 | callers that match on 70                        |
| no automatic `Referer` on a redirect                                 | publishers that require it                      |
| `import` no longer makes an address an alias                         | callers that select such feeds by that alias, which equals the URL and still works |

## Steps

1. Read the `fee-sqai` execution report.
2. Do the scope review above.
3. Walk the table against `CHANGELOG.md`.
4. Confirm the version number: v0.1.0, chosen by the plan owner on 2026-12-25.
5. Close this ticket; the epic's closing procedure can then run.

## Acceptance Criteria

- The scope review found nothing, or every finding has a ticket under
  `fee-0jfd` that this ticket depends on.
- Every row of the table has a matching changelog entry.
- The close note records the sign-off date and the chosen version number.
