---
id: fee-qrsb
status: closed
deps: [fee-3mmh, fee-nkfh, fee-cd71, fee-t1ek, fee-o5ua]
links: []
created: 2026-12-24T21:43:15Z
type: task
priority: 2
assignee: Andre Silva
parent: fee-0jfd
tags: [cmd, improvements, implementation]
---
# cmd: --header and --host-header flags and their environment variables

Add the repeatable --header and --host-header global flags and the line-separated FEEDWATCH_HEADERS and FEEDWATCH_HOST_HEADERS variables, merged flag over environment per header name, with malformed or forbidden entries rejected as usage errors and no value ever printed.

## Design

Part of epic `fee-0jfd`. Depends on `fee-3mmh` (the parser, validator, and
merge it calls), `fee-nkfh` (`Config.Headers` and the transport that sends
them), `fee-cd71` (the `env` field of the flag schema, and the same edits
to `globalFlags` and `buildConfig`), `fee-t1ek` (the verbatim flag type both
flags are declared with), and `fee-o5ua` (the guard test and help-text
convention the two flags must satisfy).

Spec: [docs/specs/004-improvements/technical-design.md](docs/specs/004-improvements/technical-design.md),
component "Configuration and command frontend", error scenario "Rejected
header configuration", and "Security Considerations". Requirements 8.1 to 8.4,
8.9, 8.10, 8.12, 10.10, 11.6, and 11.7 in
[docs/specs/004-improvements/requirements.md](docs/specs/004-improvements/requirements.md).

## Surface

| Flag (repeatable)                    | Environment variable     | Config field     |
| ------------------------------------ | ------------------------ | ---------------- |
| `--header "<Name>: <Value>"`         | `FEEDWATCH_HEADERS`      | `Headers.Global` |
| `--host-header "<host>=<Name>: <V>"` | `FEEDWATCH_HOST_HEADERS` | `Headers.Host`   |

Each environment variable holds one entry per line; blank lines are ignored
(8.3). The frontend reads the two variables **itself**, not through the
flag's `Sources`, because the framework's rule is "a set flag replaces the
environment value entirely", while 8.4 needs a per-header-name merge:
`core.MergeHeaders(flagSet, envSet)`.

Flow in the root `Before` hook: parse the flag entries and the environment
entries with `core.ParseHeader` and `core.ParseHostHeader`, merge, assign to
`cfg.Headers`, then the existing `cfg.Validate()` call applies
`HeaderSet.Validate`. A parse or validation failure is a usage-category error,
exit 64, raised before any request (8.9, 8.10).

## Evidence (verified 2026-12-24)

- `internal/command/root.go` `buildConfig` returns a `Config` with no error
  path; header parsing needs one (return an error, or parse in `before()`).
- `urfave/cli/v3` v3.10.1 splits slice-flag values on `,`, and its only
  switch belongs to the command, not the flag. `fee-t1ek` records the
  analysis and the prototype; this ticket only uses its result.
- `FlagBase.GetDefaultText` in v3.10.1 returns only the static `DefaultText`.
- The framework renders `[$NAME]` in help only for flags with `Sources`.

## Comma-safe values

A header value routinely contains commas (`Accept: a, b`,
`Cookie: a=1, b=2`), and the framework splits a slice flag's value on them.
`fee-t1ek` solved this for the whole frontend: declare both flags as
`verbatimFlag` in `globalFlags` and read them with `verbatimValues`. Do not
use `StringSliceFlag`, and set no separator option on any command. The flags
must receive each occurrence whole, wherever it is written (11.6, 11.7):

```sh
feedwatch --header 'Accept-Language: en, pt' poll
feedwatch poll --header 'Accept-Language: en, pt'
```

The usage text of each flag says `(repeatable)` and does not mention commas,
and neither schema entry has a `separator`; the guard test from `fee-o5ua`
enforces both.

## Schema and help

- `schema` lists both flags under `global_flags` with type `stringSlice`, no
  `default`, no `separator`, and `env` filled from a small explicit table (they have no
  `Sources` to introspect).
- Each flag's usage text names its environment variable, since the framework
  will not append `[$FEEDWATCH_HEADERS]` for a flag without `Sources`.
- No code path prints a configured value: not help, not `schema`, not an
  error, not a log line at any level (8.12).

## TDD plan

1. **(tracer)** `--header 'X-Probe: 1'` against an `httptest` feed: the server
   sees `X-Probe: 1` on `add`.
2. A value with a comma arrives as one header, with the flag written before
   and after the subcommand name.
3. `poll --tag a,b` still selects two tags, with a header flag on the same
   command line.
4. `FEEDWATCH_HEADERS` with two lines and a blank line yields two headers.
5. The same name in `--header` and `FEEDWATCH_HEADERS`: the flag value is
   sent. A different name in each: both are sent.
6. `FEEDWATCH_HOST_HEADERS` scoped to the test server's authority is sent to
   it and overrides a global header of the same name.
7. `--header 'Authorization: Bearer t0ken'` exits 64; the stderr envelope
   names `Authorization` and `--host-header` and does not contain `t0ken`.
8. `--header 'no colon here'`, `--header ': v'`, `--header 'Host: x'`, and a
   value containing a line break (through the environment variable) each exit
   64, and the stderr text contains none of the supplied entry.
9. `feedwatch --header 'X-Token: s3cret' --help` and
   `feedwatch --header 'X-Token: s3cret' schema` print no `s3cret`.
10. A successful `poll` at `--log-level debug` with a host-scoped credential
    prints the credential on neither stream.

## Golden fallout

`internal/command/testdata/help/root.stdout` and
`internal/command/testdata/schema/all.stdout` gain the two flags. Record the
changed files in the close note.

## Gotchas

- Do not echo a malformed entry in its error message: say which flag or
  variable and which position ("entry 2 of `FEEDWATCH_HEADERS`").
- Split environment values on `\n` and trim a trailing `\r`, so a file written
  on Windows works.
- These two are the only environment variables this ticket adds (10.10).
- Tests that set the variables must use `t.Setenv`, which also prevents them
  from running in parallel.

## Acceptance Criteria

- Re-run the evidence checks first, and confirm `verbatimFlag` exists as
  `fee-t1ek` describes; stop and add a note if it does not.
- Both flags and both variables reach `Config.Headers`, merged flag over
  environment per header name and scope.
- A header value containing a comma is delivered as one header from either
  flag position, and `--tag a,b` still yields two tags.
- A global credential header, a malformed entry, an empty name, a line break,
  and a forbidden name each exit 64 before any request.
- No configured header value appears in stdout, stderr, help, or `schema`
  output at any log level.
- `make build` is green, goldens regenerated and reviewed.
- Both flags are `verbatimFlag`, and the tree-wide guard test passes with
  them present.
- Non-obvious decisions are appended to `docs/specs/learnings.md` under this
  ticket's heading.

## Notes

**2026-12-25T11:16:41Z**

Done. `internal/command/headers.go` declares both flags as `verbatimFlag`, reads
the two variables itself, and merges with `core.MergeHeaders`. Read with
`cmd.StringSlice` (`verbatimValues` was never needed, see `fee-t1ek`). Parsing
happens in the root `Before` hook, before `Config.Validate`, so every rejection
exits 64 before the store opens.

Tests use the production fetcher and store against a loopback server, and check
all output streams for the secret at debug level, including on usage errors.

Goldens changed: every `help/*.stdout`, since each prints the global options and
the column widened, plus `schema/all.stdout`.

Entries with a well-formed header name but an unquoted value
(`--header X-Token: abc`) leave `abc` as a positional argument, which the
unknown-command error prints. The shell split it, so it is not a header value to
feedwatch; the docs ticket should show the quoting.
