---
id: fee-balv
status: closed
deps: []
links: []
created: 2026-12-24T21:43:15Z
type: task
priority: 2
assignee: Andre Silva
parent: fee-0jfd
tags: [core, improvements, implementation]
---
# DefaultUserAgent becomes a versioned, identifying function

Replace the DefaultUserAgent constant with a function returning `feedwatch/<version> (+<project URL>)`, use it in Defaults and to fill an empty Config.UserAgent in New, and update the help and schema goldens that print the default.

## Design

Part of epic `fee-0jfd`. No dependency on other tickets.

Spec: [docs/specs/004-improvements/technical-design.md](docs/specs/004-improvements/technical-design.md),
component "Configuration and command frontend". Requirements 6.1, 6.2, and
6.4 in
[docs/specs/004-improvements/requirements.md](docs/specs/004-improvements/requirements.md).

A publisher who sees `feedwatch` in a log cannot tell which version it is or
whom to contact, and a bare token is what anonymous scrapers send. The default
becomes `feedwatch/<version> (+https://github.com/andreswebs/feedwatch)`.

Decided with the plan owner on 2026-12-24: the exported constant is replaced
by a function of the same name. This is an accepted compile-time break for
callers of the constant, recorded in the changelog by `fee-ep6c`.

## Evidence (verified 2026-12-24)

- `config.go:41` is `const DefaultUserAgent = "feedwatch"`; its only user in
  the tree is `Defaults()` in the same file.
- `internal/fetch/http.go` has its own unexported `defaultUserAgent =
  "feedwatch"`, used when `fetch.New` gets no `WithUserAgent`.
- `app.go` `resolveFetcher` always passes
  `fetch.WithUserAgent(a.cfg.UserAgent)`, with no fallback when the field is
  empty.
- `internal/version/version.go` `Current()` resolves the build version: the
  link-time override, then the module version from build info, then `dev`.
  `cmd/feedwatch/main.go` passes `version.Current()` as the value `--version`
  reports, so the two agree in a real binary (6.1).
- `internal/command/testdata/help/root.stdout` prints
  `--user-agent string ... (default: "feedwatch")`.
- The `Makefile` passes `-ldflags` to `go build` and `go run`, not to
  `go test`, so `Current()` is `dev` under test.

## Changes

`config.go`:

```go
// DefaultUserAgent returns the user agent sent when none is configured.
func DefaultUserAgent() string // "feedwatch/<version> (+https://github.com/andreswebs/feedwatch)"
```

- `Defaults()` sets `UserAgent: DefaultUserAgent()`.
- `New` fills an empty `Config.UserAgent` with `DefaultUserAgent()`, so an
  embedding program that builds its own `Config` gets the same default (6.4).
- A configured value is sent verbatim, with nothing appended (6.2). That is
  already how `buildConfig` and `resolveFetcher` behave; pin it with a test.

Leave `internal/fetch`'s unexported `defaultUserAgent` alone. That package is
a deliberate low-level leaf that does not import the version package, and the
`App` always passes a user agent, so the leaf default is reachable only from
that package's own tests.

## TDD plan

1. **(tracer)** `DefaultUserAgent()` matches
   `^feedwatch/\S+ \(\+https://github\.com/andreswebs/feedwatch\)$` and
   contains `version.Current()`.
2. `Defaults().UserAgent == DefaultUserAgent()`.
3. `New(cfg)` with `cfg.UserAgent == ""` sends the default: assert on the
   `User-Agent` an `httptest` server receives, through a real fetch.
4. `--user-agent custom/1.0` and `FEEDWATCH_USER_AGENT=custom/1.0` are sent
   verbatim.
5. `--user-agent feedwatch` restores the old string exactly.

## Golden fallout

- `internal/command/testdata/help/root.stdout`: the `--user-agent` default.
- `internal/command/testdata/schema/all.stdout`: the `global_flags` default.

Both will embed `feedwatch/dev (...)`, because tests run without the link-time
version. If the goldens ever need to be stable across a versioned test run,
that is a harness concern to raise in the close note, not something to solve
here by hiding the default.

## Gotchas

- `docs/specs/learnings.md` mentions the constant in two places. Those are
  history; do not rewrite them. Add a new entry under this ticket's heading.
- The user guide's default column and the changelog entry are `fee-ep6c`.
- Do not add a contact email or any other personal detail to the string; the
  project URL is the contact point.

## Acceptance Criteria

- Re-run the evidence checks first; stop and add a note if another user of
  the constant appeared since 2026-12-24.
- `feedwatch.DefaultUserAgent` is a function; no constant of that name
  remains.
- With no user agent configured, the CLI and a library `App` both send
  `feedwatch/<version> (+https://github.com/andreswebs/feedwatch)`.
- A configured user agent is sent verbatim.
- `make build` is green, goldens regenerated and reviewed.
- Non-obvious decisions are appended to `docs/specs/learnings.md` under this
  ticket's heading.

## Notes

**2026-12-25T11:11:01Z**

`feedwatch.DefaultUserAgent()` returns `feedwatch/<version> (+https://github.com/andreswebs/feedwatch)`; `Defaults()` uses it and `New` fills an empty `Config.UserAgent`. Configured values are sent verbatim, tested through a real fetch and through the CLI flag and environment variable.

Golden fallout was wider than the evidence listed: every `help/*.stdout` that prints global options changed, not only the root help, plus `schema/all.stdout`. The diffs are the default string only. `fetch`'s own leaf default is unchanged. Changelog and user guide are `fee-ep6c`.
