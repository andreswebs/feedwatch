---
id: fee-d6ob
status: closed
deps: []
links: []
created: 2026-12-25T12:05:39Z
type: task
priority: 2
assignee: Andre Silva
parent: fee-0jfd
tags: [cmd, improvements, implementation]
---
# cmd: refuse unexpected arguments

Positional arguments a command does not use are silently ignored, including flags written after the "-" that stands for standard input. Refuse them as a usage error on every command.

## Design

Part of epic `fee-0jfd`. No dependency on other tickets; blocks the QA gate
`fee-sqai`. Approved by the plan owner on 2026-12-25, after the first round of
implementation.

Spec: Requirements 12.1 to 12.3 in
[docs/specs/004-improvements/requirements.md](docs/specs/004-improvements/requirements.md);
"Configuration and command frontend" and "Unexpected argument" in
[docs/specs/004-improvements/technical-design.md](docs/specs/004-improvements/technical-design.md).
The specs are already amended.
The QA plan named below is
[docs/specs/004-improvements/manual-qa.md](docs/specs/004-improvements/manual-qa.md).

## Evidence (verified 2026-12-25)

Each of these exits 0 today and ignores the extra argument: `list extra`,
`migrate x`, `export x`, `items x`, `schema list extra`, `completion bash x`,
`help list x`. `import - --no-validate` still validates every feed, and
`import - --bogus` is accepted: the framework stops parsing flags at the bare
`-`.

- `internal/command/root.go` `rootAction` refuses leftovers, but only when no
  subcommand matched.
- `internal/command/tags.go` has its own check, with a message that points to
  `list --tag`. It runs after the store is opened.
- `internal/command/reflectflags.go` `argsFor` gives a variadic request field an
  unbounded `StringArgs`, which leaves nothing over.
- `cmd.Args()` holds what remains once a command's declared arguments are taken.

## How

One wrapper applied to the action of every subcommand, in or beside `commands()`
in `internal/command/root.go`, so a command added later is covered without doing
anything. It runs before the action, so nothing is opened, read, or requested.
It returns a `core.CatUsage` error wrapping `core.ErrUsage` that names the
command and the first leftover. When the leftover begins with `-`, the message
says to write flags before the `-` argument, as in `import --no-validate -`.

## Gotchas

- Keep the tailored message of `tags`; it teaches the right command. It must
  still win over the general one.
- `poll`, `check`, and the other commands with a variadic argument keep
  accepting any number of feeds. `poll - --force` already fails, because `-` is
  taken as a feed name; leave it.
- A missing argument keeps its own message (`add` with none, `import` with
  none).
- `completion` and `help` belong to the framework. Cover them when the wrapper
  can reach them; if the framework prevents it, say so in the close note instead
  of working around it.
- The argument is echoed in an error, so it must not be a header value: header
  entries are flag values and never land here, except when a caller forgets the
  flag name. Name only the argument, never the ones after it.

## TDD plan

1. **(tracer)** `list extra` exits 64 with a `usage_error` naming `extra`.
2. A test over the whole command tree: every command without a variadic argument
   refuses one more argument than it declares. This is the guard for commands
   added later.
3. `import - --no-validate` exits 64, says to put flags first, adds no feed, and
   sends no request; `import --no-validate -` still works.
4. `poll a b`, `check a b`, and `tags extra` keep their current behavior.

## Docs

- `docs/usage.md`: state the rule in the output and errors section, and the flag
  order for `import -`.
- `CHANGELOG.md`: a **Breaking** entry under "Changed"; scripts that carried a
  stray argument now fail.
- QA plan: a case for a stray argument and one for `import - --no-validate`.

## Acceptance Criteria

- Re-run the evidence checks first; stop and add a note if the cited code
  changed since 2026-12-25.
- Every subcommand refuses an argument it does not use with exit code 64, before
  any store access, input, or request.
- A leftover flag produces the advice about flag order.
- The user guide and the QA plan are updated as described above.
- `CHANGELOG.md` has the entry described above.
- `make build` is green, and any regenerated golden was reviewed.
- Non-obvious decisions are appended to `docs/specs/learnings.md` under this
  ticket's heading.

## Notes

**2026-12-25T12:11:33Z**

Done. `refuseExtraArgs` in `internal/command/extraargs.go` wraps the action of
every command in `newRoot`, so a new command is covered; `help` and `completion`
are covered too.

One correction to the evidence above: at a bare `-` the framework discards the
arguments after it instead of leaving them over, so a check of the leftovers
alone could not catch `import - --no-validate`. `keepArgsAfterDash` rewrites the
arguments so they survive.

The help command is created while the framework runs, so it is wrapped in the
`Before` hook, the first place that can see it. `list help x` and
`list --help x`, which exited 70, now exit 64.

A configuration error (78) or a refused header entry still wins over an
unexpected argument, because global settings are resolved first.
