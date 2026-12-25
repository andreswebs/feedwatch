---
id: fee-cd71
status: closed
deps: []
links: []
created: 2026-12-24T21:43:15Z
type: task
priority: 2
assignee: Andre Silva
parent: fee-0jfd
tags: [cmd, improvements, implementation]
---
# cmd: politeness and lifecycle flags, their validation, and env in the flag schema

Expose per-host delay, retry attempts, failure threshold, and max backoff as global flags with environment variables, reject invalid values as configuration errors, and add an env field to every flag entry of the schema output.

## Design

Part of epic `fee-0jfd`. No dependency on other tickets.

Spec: [docs/specs/004-improvements/technical-design.md](docs/specs/004-improvements/technical-design.md),
component "Configuration and command frontend" and data model "Settings".
Requirements 4.1 to 4.6, 4.10, 4.11, and 10.10 in
[docs/specs/004-improvements/requirements.md](docs/specs/004-improvements/requirements.md).

The four settings already exist in the library configuration with the right
defaults. This ticket gives them a command-line surface, validates them, and
makes `schema` report environment variables at all.

## Evidence (verified 2026-12-24)

- `config.go` `Config` has `PerHostDelay`, `RetryAttempts`,
  `FailureThreshold`, and `MaxBackoff`; `Defaults()` sets them to 1 second, 3,
  10, and 24 hours.
- `internal/command/flags.go` `globalFlags` declares 13 flags and none of
  these four. `internal/command/root.go` `buildConfig` does not overlay them,
  so they always keep their defaults from the CLI.
- `Config.Validate` checks only `Concurrency`, `ConnectTimeout`, `Timeout`,
  and `Format`.
- `internal/command/schema.go` `FlagSchema` has `Name`, `Aliases`, `Type`,
  `Default`, `Usage`. It has no environment field, so `schema` reports no
  environment variable for any flag today. Root help does, through the
  framework (`[$FEEDWATCH_DB]` in `internal/command/testdata/help/root.stdout`).
- `internal/fetch/http.go` `New` silently clamps a retry count below 1 to 1.

## 1. Flags (`internal/command/flags.go`, `root.go`)

| Flag                  | Type     | Environment variable          | Config field       |
| --------------------- | -------- | ----------------------------- | ------------------ |
| `--per-host-delay`    | duration | `FEEDWATCH_PER_HOST_DELAY`    | `PerHostDelay`     |
| `--retry-attempts`    | int      | `FEEDWATCH_RETRY_ATTEMPTS`    | `RetryAttempts`    |
| `--failure-threshold` | int      | `FEEDWATCH_FAILURE_THRESHOLD` | `FailureThreshold` |
| `--max-backoff`       | duration | `FEEDWATCH_MAX_BACKOFF`       | `MaxBackoff`       |

Each takes its default from `feedwatch.Defaults()` (passed in as `base`) and
its environment layer from `cliv3.EnvVars(...)`, so the framework resolves
flag, then environment, then default (4.5) and no default changes (4.6).
`buildConfig` overlays the four values.

## 2. Validation (`config.go`)

`Config.Validate` additionally requires, each wrapping `core.ErrConfig`
(exit 78):

- `PerHostDelay >= 0`
- `RetryAttempts >= 1`
- `FailureThreshold >= 0`
- `MaxBackoff > 0`

It already runs in the root `Before` hook before any store or network access,
which is what 4.10 asks for.

## 3. `env` in the flag schema (`internal/command/schema.go`)

Decided with the plan owner on 2026-12-24: `FlagSchema` gains

```go
Env []string `json:"env,omitempty"`
```

filled for **every** flag that has an environment source, the existing ones
included (`--db`, `--format`, `--user-agent`, `--concurrency`). The framework
exposes the names through `cliv3.DocGenerationFlag.GetEnvVars()`. This is how
4.11's "environment variables through the `schema` command" is met.

## What this ticket does NOT do

- It does not change how the settings are used: zero per-host delay
  (`fee-ktbs`), single attempt (`fee-y4p5`), and zero threshold (`fee-4hr9`)
  are pinned by tests in those tickets.
- No header flags (`fee-qrsb`).
- No environment variable beyond these four (10.10).
- The user guide tables are `fee-ep6c`.

## TDD plan

1. **(tracer)** `--per-host-delay 0s --retry-attempts 1 --failure-threshold 0
   --max-backoff 1h` reaches the resolved `Config` (assert through
   `configFrom(ctx)`, as `internal/command/root_test.go` does for
   `Concurrency`).
2. Each environment variable sets its field; the flag wins over it; with
   neither, the `Defaults()` value holds.
3. Table test on `Config.Validate`: `-1s` delay, `0` attempts, `-1` threshold,
   `0s` and `-1h` backoff each fail with `errors.Is(err, core.ErrConfig)`; the
   boundary values `0s`, `1`, `0` pass.
4. Golden: an invalid value exits 78 with a `config_error` envelope (model it
   on `TestGoldenConfigError` in
   `internal/command/golden_scenarios_test.go`).
5. `schema` lists the four flags under `global_flags` with their `env`, and
   `--db` now reports `"env":["FEEDWATCH_DB"]`.
6. Root help lists the four flags with their environment variables.

## Golden fallout

Regenerate with the harness's `-update` flag and review the diff:

- `internal/command/testdata/help/root.stdout` (four new lines).
- `internal/command/testdata/schema/all.stdout` (`global_flags`: four new
  entries, and `env` on the existing ones).
- Any per-command `help/*.stdout` that prints global options.

Record in the close note which files changed.

## Gotchas

- A value that does not parse (`--per-host-delay abc`,
  `FEEDWATCH_RETRY_ATTEMPTS=abc`) is rejected by the framework as a usage
  error, exit 64, before `Validate` runs. 4.10's exit 78 covers the four
  semantic cases only. Pin whatever the environment-variable case does in a
  test and record it in the close note.
- A hand-built library `Config` that leaves `RetryAttempts` or `MaxBackoff` at
  zero now fails `Validate`. It already failed for a zero `Concurrency` or
  `Timeout`, so starting from `Defaults()` was always required; `fee-ep6c`
  records the stricter check in the changelog.
- `FlagSchema.Env` is additive, but it changes the golden schema of every
  command that shows global flags.

## Acceptance Criteria

- Re-run the evidence checks first; stop and add a note if `globalFlags` or
  `Config.Validate` changed since 2026-12-24.
- The four flags and their environment variables set the four `Config`
  fields with flag over environment over default.
- The defaults are unchanged: 1 second, 3, 10, 24 hours.
- The four invalid values fail with exit code 78 before any request or store
  access.
- `schema` reports the flags, and an `env` field for every flag that has one.
- Root help reports the flags and their environment variables.
- `make build` is green, goldens regenerated and reviewed.
- Non-obvious decisions are appended to `docs/specs/learnings.md` under this
  ticket's heading.

## Notes

**2026-12-25T11:12:00Z**

Added `--per-host-delay`, `--retry-attempts`, `--failure-threshold`, `--max-backoff` with their environment variables, range checks in `Config.Validate`, and `env` (an array) on every flag schema entry that has one. The design said `Env string`; corrected there to match this ticket.

Unparseable values: a flag exits 64; an environment variable exits 70 as `internal_error`. The second is existing framework behavior shared with `FEEDWATCH_CONCURRENCY`, pinned by `TestUnparseablePolitenessValue` and raised for the owner.

Goldens changed: all 17 `help/*.stdout` that print global options, `schema/all.stdout`, and four new `err/config_*` pairs.
