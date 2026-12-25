---
id: fee-h5f4
status: closed
deps: []
links: []
created: 2026-12-25T12:05:40Z
type: task
priority: 2
assignee: Andre Silva
parent: fee-0jfd
tags: [cmd, improvements, implementation]
---
# cmd: an unusable environment value is a configuration error

FEEDWATCH_RETRY_ATTEMPTS=abc exits 70 as an internal error, as if feedwatch had a bug. Report an unusable environment value as a configuration error, exit 78, naming the variable.

## Design

Part of epic `fee-0jfd`. No dependency on other tickets; blocks the QA gate
`fee-sqai`. Approved by the plan owner on 2026-12-25, after the first round of
implementation.

Spec: Requirement 4.13 in
[docs/specs/004-improvements/requirements.md](docs/specs/004-improvements/requirements.md);
"Configuration and command frontend" and "Unusable environment value" in
[docs/specs/004-improvements/technical-design.md](docs/specs/004-improvements/technical-design.md).
The specs are already amended.
The QA plan named below is
[docs/specs/004-improvements/manual-qa.md](docs/specs/004-improvements/manual-qa.md).

## Evidence (verified 2026-12-25)

- `FEEDWATCH_CONCURRENCY=abc feedwatch list` exits 70 with code
  `internal_error` and the framework's text: `could not parse "abc" as int value
  from environment variable "FEEDWATCH_CONCURRENCY" for flag concurrency: ...`.
- `FEEDWATCH_FORMAT=abc` does the same: a value refused by a flag's `Validator`
  takes the same path as one that does not parse.
- The affected variables are those with a typed flag or a validator:
  `FEEDWATCH_CONCURRENCY`, `FEEDWATCH_PER_HOST_DELAY`,
  `FEEDWATCH_RETRY_ATTEMPTS`, `FEEDWATCH_FAILURE_THRESHOLD`,
  `FEEDWATCH_MAX_BACKOFF`, and `FEEDWATCH_FORMAT`.
- The framework returns this error without calling `OnUsageError`
  (`internal/command/root.go` `onUsageError`), so the boundary sees an untyped
  error. The text is built in `flag_impl.go` of `urfave/cli/v3` v3.10.1.
- `TestUnparseablePolitenessValue` in `internal/command/settings_test.go` pins
  70. It must change to 78.

## How

Turn that error into one wrapping `core.ErrConfig`, with a message that names
the variable and the value's problem. Prefer a test of the variables themselves
to matching the framework's wording. If matching the text turns out to be the
only way, isolate it in one function and pin the wording with a test, as
`onUsageError` does.

## Gotchas

- The flag spelling (`--retry-attempts abc`) stays a usage error, exit 64.
- With `FEEDWATCH_FORMAT=abc` the error itself still has to be rendered:
  `errRenderer` reads `--format`. Check that it falls back to JSON.
- `FEEDWATCH_HEADERS` and `FEEDWATCH_HOST_HEADERS` are read elsewhere and stay
  usage errors (requirements 8.9 and 8.10). Their values must not be printed.
- Other variables, such as `FEEDWATCH_TIMEOUT`, do not exist and stay ignored
  (requirement 10.10).
- A flag that overrides a bad variable: pin what the framework does.

## TDD plan

1. **(tracer)** Change the existing test to expect 78 and `config_error`, with
   the variable's name in the message.
2. A table over the six variables above.
3. The flag spellings still exit 64.

## Docs

- `docs/usage.md`: the exit code table and the paragraph on out-of-range
  settings.
- `CHANGELOG.md`: an entry under "Changed", 70 to 78.
- QA plan: a case in the settings module.

## Acceptance Criteria

- Re-run the evidence checks first; stop and add a note if the cited code
  changed since 2026-12-25.
- Each of the six variables with an unusable value exits 78 with a
  `config_error` that names it, before any store access or request.
- The flag spelling still exits 64.
- The user guide and the QA plan are updated as described above.
- `CHANGELOG.md` has the entry described above.
- `make build` is green, and any regenerated golden was reviewed.
- Non-obvious decisions are appended to `docs/specs/learnings.md` under this
  ticket's heading.

## Notes

**2026-12-25T12:12:24Z**

Done. `classifyEnvError` in `internal/command/root.go` recognizes the framework's
error by reading the variables again and comparing, not by its text. The six
variables exit 78 before the store is opened; the flag spelling still exits 64.

A flag that overrides a bad variable wins: the framework never reads the
variable. With `FEEDWATCH_FORMAT` unusable, the error is rendered as JSON.
`--version` with an unusable variable also exits 78 now (it was 70), because the
framework reads the environment before the version is printed; `--help` still
works.
