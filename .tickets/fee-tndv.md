---
id: fee-tndv
status: closed
deps: [fee-uvfz]
links: []
created: 2026-10-28T12:01:55Z
type: feature
priority: 2
assignee: Andre Silva
tags: [user-feedback, schema, cli]
---
# schema: flag entries carry no usage text

## Context

Found while investigating `fee-uvfz`. The consumer's skill says
`feedwatch schema` is the authoritative interface contract and that an agent
should consult it before relying on any flag. Yet `schema items` describes
`--time-field` as:

```json
{"name":"--time-field","type":"string","default":"published"}
```

Nothing says it is the axis for `--since`/`--until`. The agent read that,
assumed it was a sort option, and filed a feature request for a flag that
already exists. Every flag's usage text already exists in the request-struct
tags (`usage:"..."`) and in `--help`; `schema` just does not emit it.

## Design

Add `Usage string` to `FlagSchema` (`internal/command/schema.go`), with
`json:"usage,omitempty"`. `flagSchema` fills it from
`cliv3.DocGenerationFlag.GetUsage()`, which every concrete flag type in
`urfave/cli/v3` implements, so no per-type case is needed. The reflected
flags built by `reflectflags.go` already carry the struct-tag usage, and
`withUsage` appends enumerations (field names) where the tag cannot, so the
`schema` text is the same text `--help` prints.

Additive: `schema_version` stays 1. Global flags get the same field for
free if they go through `flagSchema`; verify they do.

## Acceptance Criteria

- `schema items` emits `"usage"` on every flag entry, matching the
  `--help` text; `--time-field` reads "axis for --since/--until: 'published'
  or 'fetched'".
- A flag with empty usage omits the key.
- Golden or unit tests for `schema` updated; `schema` output for every
  command still validates against its own meta-schema if one exists.
- `docs/usage.md` `schema` section and `CHANGELOG.md` Unreleased (Added)
  mention the field.
- `make build` passes.

## Notes

**2026-10-28T12:07:36Z**

Implemented. FlagSchema.Usage (json usage, omitempty) filled from cliv3.DocGenerationFlag.GetUsage in flagSchema, so command and global flags both carry it. TestSchemaFlagUsage pins --time-field text, every items flag non-empty, and global --db. Schema goldens regenerated; diff is only the added usage keys. docs/usage.md schema section and CHANGELOG Unreleased/Added updated. make build passes.
