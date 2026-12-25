---
id: fee-29lh
status: closed
deps: [fee-biyl]
links: []
created: 2026-12-24T21:43:15Z
type: task
priority: 2
assignee: Andre Silva
parent: fee-0jfd
tags: [cmd, improvements, implementation]
---
# ingest command: stdin or --file, exit codes 65 and 74, schema entry

Add the ingest command over the library use case: read the document from standard input or --file, refuse a terminal on standard input, map an unreadable file to exit 74, and register the command, its exit-code table, and its output schema.

## Design

Part of epic `fee-0jfd`. Depends on `fee-biyl` for `App.Ingest`,
`IngestRequest`, `IngestResult`, and `core.ErrDataInvalid`.

Spec: [docs/specs/004-improvements/technical-design.md](docs/specs/004-improvements/technical-design.md),
component "Ingest use case", error scenarios "Unreadable input file" and
"Standard input is a terminal". Requirements 9.1, 9.19, 9.20, and 9.22 in
[docs/specs/004-improvements/requirements.md](docs/specs/004-improvements/requirements.md).

```sh
curl -fsS "${SOURCE_URL}" | feedwatch ingest "${FEED_ID}" --create --alias "${ALIAS}"
feedwatch ingest "${ALIAS}" --file "${DOCUMENT}"
```

## Evidence (verified 2026-12-24)

- `internal/command/root.go` `commands()` lists 16 subcommands; `ingest` is
  not among them.
- Commands derive flags and arguments from the request struct
  (`flagsFor`, `argsFor`, `bind` in `internal/command/reflectflags.go`).
  `internal/command/poll.go` `pollFlags` shows how `--fields` gets a usage
  string that enumerates the field names (`withUsage`).
- `internal/command/import.go` is the closest existing command: it reads a
  file or stdin in the frontend (`d.In`, falling back to `os.Stdin`) and hands
  bytes to the library. It maps an unopenable file to a **usage** error,
  exit 64.
- `internal/command/schema_registry.go` `failureExitCodes` declares 64, 65,
  69, 70, 78. Its comment says there is no separate 74 class to declare, and
  its text for 65 is specific to a too-new store schema.
- `docs/adr/0001-exit-code-taxonomy.md` lists 65 and 74 in its taxonomy.
- `internal/command/exit_conformance_test.go`
  (`TestExitCodeTablesCoverExitCodeFor`) and `schema_test.go`
  (`TestSchemaExitCodesUnion`) tie the registry tables to the sentinels.
- Terminal detection precedent: `internal/output/color.go:51` uses
  `fi.Mode()&os.ModeCharDevice != 0`. No terminal library is a direct
  dependency.

## 1. New file `internal/command/ingest.go`

- Register `ingest` in `commands()`, with flags and the `feed` argument
  reflected from `feedwatch.IngestRequest`, and the `--fields` usage string
  built as `pollFlags` does.
- A missing `feed` argument is a usage error, exit 64.
- Input: when `--file` is given, open it; otherwise use `d.In`, falling back
  to `os.Stdin`.
  - `--file` that cannot be opened or read: an error wrapping the new
    `core.ErrIO`, exit 74 (9.19).
  - No `--file` and standard input is a terminal: usage error, exit 64,
    raised without reading, telling the caller to pipe a document or pass
    `--file` (9.20).
- Pass the stream to `app.Ingest` and render `req.Envelope(res)`.

## 2. `core/errors.go`

```go
ErrIO = terr.New("io_error", 74, "<hint>", "input/output error")
```

## 3. `internal/command/schema_registry.go`

Add an `ingest` entry with its own exit-code table and
`jsonschema.Reflect(feedwatch.IngestResult{})` (9.22):

| Code | Meaning for `ingest`                                             |
| ---- | ---------------------------------------------------------------- |
| 0    | document recorded                                                |
| 64   | usage error                                                      |
| 65   | data error: the document is not a feed, or the store is too new  |
| 69   | store unavailable                                                |
| 70   | internal error                                                   |
| 74   | input/output error: the file named by `--file` cannot be read    |
| 78   | configuration error                                              |

Update the `failureExitCodes` comment: 74 now exists, for `ingest` only.
Store I/O still routes through 69.

## What this ticket does NOT do

- It does not change `import`'s file handling. `import` reports an unopenable
  file as a usage error (64) and `ingest` reports it as an I/O error (74).
  The difference is deliberate: 9.19 specifies 74 for `ingest`, and `import`'s
  behavior is an existing contract.

## TDD plan

Use the in-process harness (`Run(args, deps)` with buffer streams), as the
other command tests do.

1. **(tracer)** A document on `Deps.In`, `ingest <id> --create`: exit 0 and an
   envelope with `fetched`, `new_items`, `deduped`, `items`, `created`.
2. `--file <fixture>` gives the same result with nothing on stdin.
3. `--file` naming a missing path: exit 74, stderr code `io_error`.
4. An HTML document: exit 65, stderr code `invalid_feed_document`, empty
   stdout.
5. No feed argument: exit 64.
6. The terminal check, unit-tested as a small function over `os.FileInfo`
   or an `*os.File`, so it needs no pseudo-terminal.
7. `--fields title,link` projects the items.
8. `schema ingest` reports the argument, the six flags, the exit-code table
   above, and an output schema; `schema` (all) lists `ingest` and includes 74
   in the exit-code union.
9. `ingest --help` golden.

## Golden fallout

New: `internal/command/testdata/help/ingest.stdout` and
`internal/command/testdata/schema/ingest.stdout`. Changed:
`help/root.stdout` (command list) and `schema/all.stdout` (the command, the
`io_error` entry in `errors`, and 74 in `exit_codes`). Record the changed
files in the close note.

## Gotchas

- Apply the terminal check only when the reader really is an `*os.File`. A
  test buffer on `Deps.In` is never a terminal.
- `os.ModeCharDevice` is also true for the null device, so
  `feedwatch ingest <id> < /dev/null` reports the "pipe a document or pass
  `--file`" usage error (64), not a parse failure (65). That follows the house
  precedent and is acceptable; word the message so it is true in both cases,
  and record the edge in the close note.
- An error while **reading** an opened file is also 74; an error reading
  stdin mid-stream is not covered by the requirements, so treat it as 74 as
  well and note it.
- `TestExitCodeTablesCoverExitCodeFor` will fail until the `ingest` table
  declares 65 and 74. That is the conformance test doing its job.
- Every other command keeps the shared 65 text from `failureExitCodes`; only
  the `ingest` table widens it.

## Acceptance Criteria

- Re-run the evidence checks first; stop and add a note if the registry
  tables or the subcommand list (16) changed since 2026-12-24.
- `feedwatch ingest <feed>` records a document from standard input or from
  `--file`, with `--create`, `--alias`, `--tag`, `--base-url`, and `--fields`.
- An unparseable document exits 65; an unreadable `--file` exits 74; a
  terminal on standard input without `--file` exits 64 without reading.
- `schema` reports the command, its flags, its exit-code table including 65
  and 74, and its result envelope.
- The exit-code conformance tests pass.
- `make build` is green, goldens regenerated and reviewed.
- Non-obvious decisions are appended to `docs/specs/learnings.md` under this
  ticket's heading.

## Notes

**2026-12-25T11:30:06Z**

Done. `internal/command/ingest.go`, `core.ErrIO` (exit 74), and an `ingest`
exit-code table.

Edges: the null device on standard input counts as a terminal and exits 64; a
read error from standard input mid-stream exits 74, as a file's does; a directory
given to `--file` exits 74. The request is validated before the source is opened.

`import` still reports an unopenable file as a usage error, on purpose.

Goldens: new `help/ingest`, `schema/ingest`, `ingest/{create,again,list}`,
`err/ingest_not_a_feed`, `err/ingest_missing_file`; changed `help/root` and
`schema/all`.
