---
id: fee-t1ek
status: closed
deps: []
links: []
created: 2026-12-25T00:23:26Z
type: task
priority: 2
assignee: Andre Silva
parent: fee-0jfd
tags: [cmd, improvements, implementation]
---
# cmd: verbatim repeatable flag type and a declared value kind for every repeatable flag

Add a frontend flag type whose value is never split on commas, require every repeatable request field to declare itself a list flag or a verbatim flag, classify the existing flags, and make items --feed take each value whole.

## Design

Part of epic `fee-0jfd`. No dependencies: it changes only the command
frontend and the tags on existing request structs. `fee-qrsb` (the header
flags) depends on it, because those flags must be verbatim, and `fee-o5ua`
builds the schema and help-text half on top of it.

Spec: [docs/specs/004-improvements/technical-design.md](docs/specs/004-improvements/technical-design.md),
key decision "Comma handling is a property of each repeatable flag", component
"Repeatable flag values", error scenarios "Empty value in a list flag" and
"Repeatable flag without a declared kind", Properties 15 and 16. Requirements
11.1 to 11.9, 11.13, and 11.14 in
[docs/specs/004-improvements/requirements.md](docs/specs/004-improvements/requirements.md).

The rule: a **list flag** holds values that can never contain a comma, so one
occurrence may carry several, comma-separated. A **verbatim flag** takes each
occurrence as exactly one value, commas included. Every repeatable flag is
one or the other by declaration. Decided with the plan owner on 2026-12-24:
`items --feed` becomes verbatim, which is a breaking change for
`--feed a,b`.

## Evidence (verified 2026-12-24)

- `go.mod` pins `github.com/urfave/cli/v3` v3.10.1. Its `SliceBase.Set`
  splits every slice-flag value on `,`. The only switch,
  `DisableSliceFlagSeparator`, is a field of the **command**, so it cannot
  keep `--tag a,b` splitting beside a flag that must not split.
- The framework accepts custom flag types through
  `cli.FlagBase[T, C, VC]` with a caller-supplied `ValueCreator`. A prototype
  with `FlagBase[[]string, cli.NoConfig, verbatimValue]` on the root command
  delivered `"A: 1, 2"` whole with the flag written before and after the
  subcommand name, while a `StringSliceFlag` on the subcommand still split
  `a,b`. The value is read with `cmd.Value(name)`, which returns the
  `[]string`; `cmd.StringSlice(name)` returns nothing for the custom type.
- `internal/command/reflectflags.go` maps a request field to a flag through
  `flagKinds`, a map keyed by `reflect.Type`. `[]string` maps to
  `StringSliceFlag` and binds with `cmd.StringSlice`. Two kinds for one Go
  type therefore need the struct tag, not only the type.
- `withUsage` in the same file type-switches on `*cliv3.StringFlag` and
  `*cliv3.StringSliceFlag` and panics on anything else.
- The repeatable request fields today (root package): `Tags` on `add`,
  `list`, `rm`, `export`, `prune`, `poll`, `check`, `items`; `Fields` on
  `poll` and `items`; `Add`, `Remove`, `Set` on `tag`; `Feeds` on `items`.
  That is 14 fields in 9 request structs, 13 lists and 1 verbatim.
- `feedwatch list --tag 'a,,b'` and `--tag ''` exit 64 ("tag must not be
  empty"); `items --fields 'title,,link'` and `--fields ''` exit 64 ("unknown
  field"); `--fields 'title, link'` exits 64 (unknown field `" link"`);
  `list --tag ' a , b '` exits 64 (whitespace). None of this may change.
- Aliases are not validated against commas, and a local feed identifier is any
  absolute URI, so a comma in a `--feed` value is a real case.

## `internal/command/reflectflags.go`

Add the type and its reader:

```go
type verbatimValue struct {
	dst *[]string
	set bool
}

type verbatimFlag = cliv3.FlagBase[[]string, cliv3.NoConfig, verbatimValue]

func verbatimValues(cmd *cliv3.Command, name string) []string
```

- `Create` copies the default into the destination and returns a pointer
  value. `Set` drops the default on its first call, then appends its argument
  unchanged: no split, no trim. `Get` returns the slice. `String` and
  `ToString` return `""`, so the framework has no default text to print.
- Do not give the type a `setMultiValueParsingConfig` method; the absence is
  what makes it independent of every command's separator setting.
- A `[]string` flag field must carry `values:"list"` or `values:"verbatim"`.
  `list` projects to `StringSliceFlag` exactly as today; `verbatim` projects
  to `verbatimFlag` and binds through `verbatimValues`. A missing or unknown
  value panics at projection, in the style of the existing "unmapped type" and
  "untagged field" panics. A `values` tag on a field of any other type also
  panics.
- Teach `withUsage` the new flag type.

## Request structs (root package)

Tag the 14 fields. For example:

```go
Feeds []string `flag:"feed" values:"verbatim" usage:"..."`
Tags  []string `flag:"tag" values:"list" usage:"..."`
```

Leave the usage strings alone here; `fee-o5ua` rewrites them. Set no
`DisableSliceFlagSeparator` and no `SliceFlagSeparator` anywhere.

`flagSchema` in `internal/command/schema.go` needs one new case so a
`verbatimFlag` reports type `stringSlice` rather than falling to the
framework's type name. The `separator` field is `fee-o5ua`.

## TDD plan

1. **(tracer)** `items --feed 'https://example.com/a,b.xml'` binds
   `ItemsRequest.Feeds` to exactly one element. Fails today with two.
2. A `[]string` flag field with no `values` tag panics at `flagsFor`; so does
   `values:"other"`.
3. `--tag a,b` and `--tag a --tag b` bind to equal slices on every command
   that has `--tag`; the same for `--fields` and for `tag --add`, `--remove`,
   `--set`.
4. A verbatim value keeps leading and trailing spaces, an `=` sign, and
   several commas; three occurrences arrive in order.
5. A verbatim flag declared on the root command yields the same value written
   before and after a subcommand name (use a small test tree; the real global
   verbatim flags arrive with `fee-qrsb`).
6. Property 15 (`testing/quick`, `MaxCount: 200`): for all strings `v` that do
   not start with `-` and hold no NUL, `--flag=v` yields `[v]`.
7. Property 16: for all non-empty lists of non-empty comma-free strings, the
   joined spelling equals the repeated spelling.
8. The empty-element and whitespace cases listed under Evidence still exit 64
   with the same messages.

Tag each property test's doc comment as the design's Testing Strategy
requires.

## Golden fallout

`internal/command/testdata/help/items.stdout` may change if the framework
renders a custom flag's value placeholder differently from a string slice.
Schema goldens should not change in this ticket. Record what did change in
the close note.

## Gotchas

- `TestRequestSurfaceCoverage` and `TestRequestSurfaceMapping` in
  `reflectflags_test.go` enumerate the request surface; update them rather
  than working around them.
- If `fee-biyl` (the `ingest` use case) has already landed, its
  `IngestRequest.Tags` and `Fields` need `values:"list"` too; the projection
  panic will say so.
- `core/tags.go` rejects a tag containing a comma "because a slice flag splits
  on them". Keep that rule: it is what makes `--tag` safe to split.
- The library takes `[]string` and must not start splitting anything (11.13).
  No file outside `internal/command` changes except the struct tags.
- Resolving a `--feed` value that names no feed keeps its current behavior
  (an empty result); only the splitting changes.

## Acceptance Criteria

- Re-run the evidence checks first, in particular the framework version in
  `go.mod` and the list of `[]string` flag fields; add a note if either moved
  since 2026-12-24, with the new field count.
- Every `[]string` flag field declares `values`, and an undeclared one panics
  when the command tree is built.
- `items --feed` with a comma in the value selects the one feed with that
  whole URL, alias, or identifier; `--feed a,b` no longer selects two feeds.
- `--tag`, `--fields`, and `tag --add`, `--remove`, `--set` behave exactly as
  before, including every rejected spelling under Evidence.
- No command sets a slice separator option.
- Properties 15 and 16 pass.
- `make build` is green, goldens regenerated and reviewed.
- Non-obvious decisions are appended to `docs/specs/learnings.md` under this
  ticket's heading.

## Notes

**2026-12-25T11:14:39Z**

Done. `[]string` flag fields: 14 (13 `list`, 1 `verbatim`: `items --feed`), as
in the evidence. `internal/command/verbatimflag.go` holds `verbatimFlag`; read
it with `cmd.StringSlice`, no separate reader exists because the framework only
asserts `[]string`.

Unplanned: the framework trims a joined `--flag=value`, so
`separateVerbatimValues` in `runCustom` turns the joined spelling of verbatim
flags into two arguments. The design assumption on Properties 15 and 16 was
updated. Goldens: none changed.

Next (`fee-qrsb`): declare the header flags as `verbatimFlag` on the root; they
are picked up by `collectVerbatimNames` without further wiring.
