---
id: fee-p843
status: closed
deps: []
links: []
created: 2026-12-25T12:05:39Z
type: task
priority: 2
assignee: Andre Silva
parent: fee-0jfd
tags: [fetch, improvements, implementation]
---
# fetch: send no automatic Referer on a redirect

The HTTP client copies the previous URL into a Referer header when it follows a redirect, which discloses a token held in a feed URL to the redirect target. Remove it on every redirect; a configured Referer is still sent.

## Design

Part of epic `fee-0jfd`. No dependency on other tickets; blocks the QA gate
`fee-sqai`. Approved by the plan owner on 2026-12-25, after the first round of
implementation.

Spec: Requirement 8.16 in
[docs/specs/004-improvements/requirements.md](docs/specs/004-improvements/requirements.md);
"Fetch client" in
[docs/specs/004-improvements/technical-design.md](docs/specs/004-improvements/technical-design.md).
The specs are already amended.
The QA plan named below is
[docs/specs/004-improvements/manual-qa.md](docs/specs/004-improvements/manual-qa.md).

## Evidence (verified 2026-12-25)

- `net/http` sets `Referer` on the redirected request and then calls
  `CheckRedirect` with that request, so the hook can delete it.
- `internal/fetch/ssrf.go` `ssrfGuard.checkRedirect` is that hook. It returns
  early when `allowPrivate` is set and when the origin is private.
- `internal/fetch/headers.go` `headerTransport` adds the configured headers
  below the hook, on a clone of each request, so a configured `Referer`
  survives the deletion.
- Nothing in the code or the user guide mentions `Referer` today.

## How

Delete `Referer` from `req.Header` at the top of `checkRedirect`, before any
early return. Decided with the plan owner on 2026-12-25: on every redirect, the
same host included, with no setting to restore it.

## Gotchas

- Tests run over loopback, where the origin is private: a deletion placed after
  the origin check passes for `--allow-private` only by accident. Cover both.
- `WithCheckRedirect` replaces the whole hook. A caller of that internal option
  owns its own policy; do not wrap it.

## TDD plan

1. **(tracer)** A server redirects `/a?token=x` to a second server; the second
   records no `Referer`.
2. The same with private redirects allowed, for a same-host redirect, and over a
   chain of two redirects.
3. A `Referer` configured globally, and one scoped to the second host, reach the
   second host.

## Docs

- `docs/usage.md`, "Request headers": say that a redirect carries no `Referer`
  unless one is configured.
- `CHANGELOG.md`: an entry under "Changed".
- QA plan: extend a redirect case of the headers module to check the fixture
  server's log for the absence of `Referer`, if the server logs it; add that to
  the log line if not.

## Acceptance Criteria

- Re-run the evidence checks first; stop and add a note if the cited code
  changed since 2026-12-25.
- No redirected request carries a `Referer` that feedwatch did not configure.
- A configured `Referer` is sent at its scope.
- The user guide and the QA plan are updated as described above.
- `CHANGELOG.md` has the entry described above.
- `make build` is green, and any regenerated golden was reviewed.
- Non-obvious decisions are appended to `docs/specs/learnings.md` under this
  ticket's heading.

## Notes

**2026-12-25T12:09:04Z**

Done. `checkRedirect` in `internal/fetch/ssrf.go` deletes `Referer` before any
early return, so it covers `--allow-private`, a private origin, the same host,
and every hop of a chain. A `Referer` configured globally or for the target host
is still sent, because `headerTransport` runs below the hook.

`TestHeadersAreResolvedPerRedirectHop` used to exempt `Referer` from its
credential check; the exemption is gone. The fixture server already logs every
header, so TC-HEADERS-003 only needed a new expectation.
