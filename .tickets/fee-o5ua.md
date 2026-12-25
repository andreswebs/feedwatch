---
id: fee-o5ua
status: closed
deps: [fee-t1ek]
links: []
created: 2026-12-25T00:23:26Z
type: task
priority: 2
assignee: Andre Silva
parent: fee-0jfd
tags: [cmd, improvements, implementation]
---
# cmd: separator in the flag schema and help text per value kind, with a tree-wide guard

Report a separator field for list flags in the schema output, bring every repeatable flag usage string to one convention, and add a guard test over the whole command tree that fails when a repeatable flag, its help text, and its schema entry disagree.

## Design

Part of epic `fee-0jfd`. Depends on `fee-t1ek`, which supplies the two flag
types this ticket tells apart. `fee-qrsb` depends on this ticket so that the
header flags are born under the guard test.

Spec: [docs/specs/004-improvements/technical-design.md](docs/specs/004-improvements/technical-design.md),
component "Repeatable flag values" and data model "Flag schema entry".
Requirements 11.10 and 11.11 in
[docs/specs/004-improvements/requirements.md](docs/specs/004-improvements/requirements.md).

An agent reading `schema`, or a person reading `--help`, must be able to tell
whether a comma separates values without trying it.

## Evidence (verified 2026-12-24)

- `FlagSchema` in `internal/command/schema.go` has `Name`, `Aliases`, `Type`,
  `Default`, and `Usage`. `flagSchema` type-switches on the concrete flag
  type and reports `stringSlice` for `*cliv3.StringSliceFlag`.
- `fee-cd71` adds an `env` field to the same struct. The two tickets have no
  path between them and both regenerate the schema goldens: regenerate, do
  not merge by hand.
- Usage strings are inconsistent today. Of the 14 repeatable fields, 11 say
  `(repeatable)`, and three say nothing: `tag --set`, `poll --fields`, and
  `items --fields`. None mentions commas, although 13 of the 14 accept them.
- The `--fields` usage text of `poll` and `items` is replaced at runtime by
  `withUsage` in `internal/command/poll.go` and `internal/command/items.go`,
  so the struct tag is not what `--help` prints for those two.
- `docs/usage.md` says "repeatable, or comma-separated" for `--tag` in the
  lanes table and for `--fields`; that is the wording to reuse.
- Goldens: `internal/command/testdata/help/` and
  `internal/command/testdata/schema/` hold one file per command plus
  `help/root.stdout` and `schema/all.stdout`.

## `internal/command/schema.go`

```go
type FlagSchema struct {
	// existing fields unchanged
	Separator string `json:"separator,omitempty"`
}
```

`flagSchema` sets `Separator` to `","` for a `*cliv3.StringSliceFlag` and
leaves it empty for a `*verbatimFlag` and for every non-repeatable flag. Both
repeatable types report `Type: "stringSlice"`.

## Usage strings

One convention, in the struct tags and in the two `withUsage` call sites:

| Kind     | The usage text contains           | It must not contain |
| -------- | --------------------------------- | ------------------- |
| list     | `(repeatable, or comma-separated)` | nothing forbidden   |
| verbatim | `(repeatable)`                    | the word `comma`    |

For example, `list --tag` becomes "tag to filter by (repeatable, or
comma-separated); all feeds when omitted", and `items --feed` keeps "feed url
or alias to query (repeatable); all feeds when omitted".

## Guard test

One test builds the real command tree and walks the root and every
subcommand. For each flag whose value is a `[]string`:

- it is a `*cliv3.StringSliceFlag` or a `*verbatimFlag`, nothing else;
- its usage text satisfies the table above for its type;
- its schema entry has `separator` `,` exactly when it is a list flag.

It also asserts that no command in the tree sets
`DisableSliceFlagSeparator` or a non-empty `SliceFlagSeparator`, and that the
set of list flag names is exactly `tag`, `fields`, `add`, `remove`, `set`, so
a new list flag is a deliberate edit to this test.

## TDD plan

1. **(tracer)** `schema items` reports `separator: ","` for `--tag` and
   `--fields` and no `separator` key for `--feed`.
2. No non-repeatable flag of any command has a `separator` key.
3. The guard test, written before the usage strings are fixed, fails on the
   13 list flags; fix the strings until it passes.
4. `items --help` shows the new `--tag` and `--fields` text; `tag --help`
   shows it for `--add`, `--remove`, and `--set`.

## Golden fallout

Expect changes in `help/` for `add`, `check`, `export`, `items`, `list`,
`poll`, `prune`, `rm`, and `tag`, and in `schema/` for the same commands and
`all.stdout`. Record the changed files in the close note.

## Gotchas

- Keep `separator` out of entries where it would be empty; `omitempty` does
  it, and the guard test checks the key is absent, not merely empty.
- Do not report a different `type` for the two kinds. `type` describes the
  shape of the value; `separator` describes how to write it.
- The `--fields` enumeration of valid names in the `withUsage` text must
  survive the rewording.

## Acceptance Criteria

- Re-run the evidence checks first; record in the close note how many
  repeatable flags the tree holds and how many are list flags, since the
  counts above are from 2026-12-24 and `ingest` or the header flags may have
  landed since.
- `schema` reports `separator` as `,` for every list flag and omits it for
  every other flag.
- Every list flag's help text says it is repeatable or comma-separated; every
  verbatim flag's says repeatable and does not mention commas.
- The guard test fails if a repeatable flag is added with a third type, the
  wrong wording, or a mismatched schema entry.
- `make build` is green, goldens regenerated and reviewed.
- Non-obvious decisions are appended to `docs/specs/learnings.md` under this
  ticket's heading.

## Notes

**2026-12-25T11:15:31Z**

Done. The tree holds 14 repeatable flags today, 13 of them list flags (`tag`
on 8 commands, `fields` on 2, `add`/`remove`/`set` on `tag`) and one verbatim
(`items --feed`).

The guard is `TestRepeatableFlagsAgree` in
`internal/command/repeatable_guard_test.go`; `TestRepeatableFaultDetects`
proves it can fail for each kind of fault.

The `--fields` help now reads "... item fields (repeatable, or
comma-separated), from author, ...", since two adjacent parentheses read badly.

Goldens changed: `help/` and `schema/` for add, check, export, items, list,
poll, prune, rm, and tag, plus `schema/all.stdout`. `docs/usage.md` still has the
old short wording in places; that belongs to `fee-ep6c`.
