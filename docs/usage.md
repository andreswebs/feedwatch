# feedwatch usage reference

This document covers every command, the global flags, exit codes, environment
variables, and the scheduling recipes. For the design rationale behind these
choices, see [cli-design.md](cli-design.md).

`feedwatch <command> --help` prints the same information for a single command,
and `feedwatch schema` emits it as machine-readable JSON.

## Synopsis

```text
feedwatch [global options] <command> [command options] [arguments]
```

feedwatch exposes a flat set of verb subcommands with no nesting:

| Command            | Purpose                                                                  |
| ------------------ | ------------------------------------------------------------------------ |
| `add <url>`        | Subscribe to an explicit feed URL after validating it parses as a feed.  |
| `rm [<url\|alias>]` | Unsubscribe a feed, or a whole lane with `--tag`, removing stored items. |
| `list`             | List subscriptions with status, alias, tags, failure count, last error. |
| `poll [feed...]`   | Poll due feeds (or the named feeds), report new items, update state.     |
| `check [feed...]`  | Validate reachability and parseability without storing or updating state. |
| `ingest <feed>`    | Record a feed document the caller supplies, without any request.         |
| `items`            | Query stored item history with filters, ordering, and pagination.        |
| `prune`            | Trim stored item history by age and/or per-feed count, preserving dedup. |
| `discover <url>`   | Read-only: list candidate feeds autodiscovered or probed from a URL.     |
| `enable <feed>`    | Re-enable a disabled feed and reset its failure lifecycle.               |
| `disable <feed>`   | Disable a feed so `poll` skips it until re-enabled.                       |
| `tag <feed>`       | Read or edit the tags on one subscription.                              |
| `tags`             | List every tag in use with the number of feeds carrying it.             |
| `import <file\|->` | Add subscriptions from an OPML outline read from a file or stdin.        |
| `export`           | Export subscriptions as OPML 2.0 to a file or stdout.                    |
| `migrate`          | Apply or inspect schema migrations (`--status`).                         |
| `schema [command]` | Emit the machine-readable interface contract.                            |

### Lanes

A **lane** is a set of feeds sharing a tag. Tags are assigned with `add --tag` or
the `tag` command, and every selecting command (`list`, `poll`, `check`, `items`,
`prune`, `rm`, `export`) narrows to a lane with a repeatable `--tag` plus a
`--match`:

| Flag              | Meaning                                                                     |
| ----------------- | --------------------------------------------------------------------------- |
| `--tag <name>`    | Tag to select (repeatable, or comma-separated); all feeds when omitted.     |
| `--match <mode>`  | `all` (default): the feed carries every named tag. `any`: at least one.     |

`--tag` accepts both the repeated and the comma-separated spelling, and the two
parse to identical values, so `--tag ai --tag agents` and `--tag ai,agents` are
the same selection. **`--match` is the only carrier of AND/OR semantics**; the
spelling of `--tag` carries none.

Tags are canonicalized on every write: trimmed, lowercased, deduplicated, and
stored sorted, so `--tag AI` and `--tag ai` name the same lane. A tag that is
empty, or that contains a comma or whitespace, is a usage error (exit 64):
commas would collide with the comma-separated flag spelling, and whitespace
makes a tag unquotable in cron scripts.

A feed carrying no tags is matched by no `--tag` selection and is included in
every command run without `--tag`. A `--tag` naming a tag no feed carries is an
empty result and exit 0, not an error.

```sh
feedwatch list --tag ai --tag agents        # feeds carrying both tags
feedwatch list --tag ai,agents              # identical to the line above
feedwatch list --tag ai,agents --match any  # feeds carrying either tag
```

### Repeatable flags

A flag that can be given more than once is one of two kinds. Help output and the
command reference below mark each one.

| Kind     | Marked as                         | A comma                | Flags                                                                 |
| -------- | --------------------------------- | ---------------------- | --------------------------------------------------------------------- |
| List     | "repeatable, or comma-separated"  | separates two values   | `--tag`, `--fields`, and `--add`, `--remove`, `--set` on `tag`        |
| Verbatim | "repeatable"                      | is part of the value   | `--feed` on `items`, and the global `--header` and `--host-header`    |

A verbatim flag takes each occurrence whole, so a feed URL or a header value that
contains a comma works as written, and two feeds need two flags:

```sh
feedwatch items --feed qarss --feed qaatom    # items of both feeds
feedwatch items --feed qarss,qaatom           # one feed named "qarss,qaatom"
```

An empty value between commas in a list flag, as in `--tag ai,,news`, is a usage
error (exit 64).

## Output contract

- stdout carries exactly one newline-terminated result envelope per invocation,
  and nothing else: never a log line, a warning, or a human-facing banner. Every
  result envelope opens with the same head: `schema_version` (the output-contract
  version, an integer bumped on breaking shape changes) and `ok` (a boolean),
  followed by the command-specific payload. Collections in the payload never
  serialize as `null`: an absent list is always `[]`. `--format text` switches to
  terminal-friendly tables (which omit the head, and an empty list when the result
  has other content); `--format json` is the default and may be stated explicitly.
- stderr carries three distinguishable kinds of JSON object, and a consumer tells
  them apart by which key is present, without inspecting a value:
  - the **error envelope** (`ok: false` plus an `error` object), emitted at most
    once, for a whole-invocation failure;
  - **NDJSON warning lines** (`level: "warning"`), one JSON object per line, for
    non-fatal advisories;
  - **slog diagnostic records**, the ordinary logs.

  The rule is: an `ok` key present means the error envelope; a `level` key
  present means a warning; neither present means a log record. Keeping results on
  stdout and everything else on stderr means piping stdout into `jq` never trips
  over a diagnostic.
- A hard, whole-invocation failure (bad arguments, unreachable store) writes a
  single JSON error object to stderr and nothing to stdout. An exception is a
  `poll` that fails partway through persisting fetched feeds: the envelope for
  the feeds already persisted is still written to stdout (see `poll` below),
  since that work is durable and would otherwise never be reported.
- Per-feed failures during a poll are result data, carried on stdout only. The
  stdout envelope carries `succeeded` and `failed` counts and a `failures` list
  whose entries hold the feed URL, an error `category` (`network`, `http`,
  `parse`, `timeout`), a `message` with the underlying error detail (always
  present), an HTTP `status` (present only for `http` failures, omitted
  otherwise), and a `hint` naming the setting to change (present only when the
  failure has a specific remedy: HTTP 401, 403, and 429), so a partial failure is
  fully triageable from stdout alone.
  `timeout` is its own `category`, so an agent need not inspect `message` to
  distinguish a timeout from other network errors. stderr carries no per-feed
  batch object; it is reserved for whole-invocation error envelopes and logs.
- A whole-invocation error envelope on stderr is a single JSON object of the
  form `{"schema_version", "ok": false, "error": {"code", "message", "hint"?,
  "details"?}}`. `code` is the stable machine code (for example `usage_error`,
  `config_error`, `store_unavailable`, `schema_too_new`,
  `invalid_feed_document`, `io_error`, `internal_error`, and
  the feed-scoped `http_error`, `feed_unreachable`, `parse_error`,
  `timeout_error`); `hint` is a remediation string, present only when the code
  carries one; and `details` carries per-instance structure such as a feed
  failure's `feed_url` and `status`, present only when populated. An
  unclassified error renders `code` as `internal_error`.
- Non-fatal advisories that do not change the exit code are written to stderr as
  NDJSON warning objects, one per line, distinct from both logs and the error
  envelope. A warning is a single JSON object of the form `{"schema_version",
  "level": "warning", "code", "message", "hint"?, "details"?}`; it carries
  `"level": "warning"` instead of an `ok` field, so a consumer can tell it apart
  from the error envelope unambiguously. Warnings are contract output, not logs,
  so `--quiet` does not suppress them. The advisories are:

  | Code                 | Raised when                                                                                             |
  | -------------------- | ------------------------------------------------------------------------------------------------------- |
  | `feed_auto_disabled` | `poll` disabled a feed that kept failing (see `enable` and `disable`).                                  |
  | `site_cooldown`      | `poll` or `check` left feeds of a site unrequested because it declared a rate limit (see [Rate limits](#rate-limits)). |
  | `feed_rate_limited`  | a feed was refused by rate limiting many times in a row (see [Rate limits](#rate-limits)).              |
  | `feed_is_local`      | `add` named a feed that is local, and left it unchanged (see `ingest`).                                 |

```sh
feedwatch poll 2>err.json; echo "exit=$?"
# stdout: {"schema_version":1,"ok":true,"polled":3,"succeeded":1,"failed":2,"skipped":1,"fetched":2,"new_items":2,"deduped":0,
#          "items":[...],
#          "failures":[{"feed_url":"http://127.0.0.1:8099/status/404","category":"http","status":404,"message":"server returned HTTP 404"},
#                      {"feed_url":"http://127.0.0.1:9/feed.xml","category":"network",
#                       "message":"Get \"http://127.0.0.1:9/feed.xml\": dial tcp 127.0.0.1:9: connect: connection refused"}],
#          "renamed":[],"deferred":0,"deferrals":[]}
# err.json: empty (a partial poll is not a whole-invocation failure; the
#           per-feed detail is on stdout in the failures array)
# exit=3
```

Color appears only under `--format text`, only on a stream that is a terminal,
and never as the sole carrier of meaning. It is disabled by `--no-color`, by the
`NO_COLOR` environment variable, or when `TERM=dumb`.

## Exit codes

Distinct exit codes let an agent branch on the outcome without parsing output.
They follow the taxonomy in
[ADR 0001](adr/0001-exit-code-taxonomy.md): whole-invocation failures use the
BSD `sysexits.h` range, while codes 2 and 3 are result sub-codes (the command
completed and the code summarizes the poll outcome), not failures.

| Code | Meaning                                                          |
| ---- | ---------------------------------------------------------------- |
| 0    | Full success.                                                    |
| 2    | Result: all targeted feeds failed (command completed).           |
| 3    | Result: some feeds failed and some succeeded (command completed). |
| 64   | Usage error: the CLI surface was misused (`EX_USAGE`).           |
| 65   | Data error: the stored schema is newer than this binary supports, or the document given to `ingest` is not a feed (`EX_DATAERR`). |
| 69   | Store unavailable: the store could not be opened or reached (`EX_UNAVAILABLE`). |
| 70   | Internal error, a bug (`EX_SOFTWARE`).                           |
| 74   | Input/output error: the document given to `ingest` could not be read (`EX_IOERR`). |
| 78   | Configuration error: an out-of-range setting, or an environment variable that cannot be read (`EX_CONFIG`). |
| 130  | Interrupted by `SIGINT`.                                         |
| 143  | Terminated by `SIGTERM`.                                         |

Codes 2 and 3 are produced only by commands that target feeds (notably `poll`
and `check`). Commands without a per-feed outcome use 0 for success and a
`sysexits.h` failure code otherwise. No whole-invocation failure exits 1; exit 1
and the 2-63 range are reserved for result classes.

Settings are checked before any request is sent. An out-of-range setting, such as
`--retry-attempts 0` or a negative `--per-host-delay`, is a configuration error
(exit 78). So is an environment variable whose value cannot be read, such as
`FEEDWATCH_RETRY_ATTEMPTS=abc` or `FEEDWATCH_FORMAT=yaml`, and the message names the
variable; the same value given with the flag is a usage error (exit 64). A header
entry that is malformed, or that feedwatch refuses to send, is
a usage error (exit 64; see [Request headers](#request-headers)).

An argument that a command does not use is also a usage error, raised before the
store is opened or anything is read: `feedwatch list extra` fails instead of
ignoring `extra`. Write flags **before** a `-` that stands for standard input:
`feedwatch import --no-validate -` works, and `feedwatch import - --no-validate`
is refused, because everything after the `-` counts as an argument.

Lane selection adds no new codes; its misuses are ordinary usage errors (exit
64), raised before any work is done:

- A tag that is empty, or that contains a comma or whitespace.
- A `--match` value other than `all` or `any`.
- `--tag` combined with positional feed refs on `poll`, `check`, or `rm`.
  Naming feeds and naming a lane are two different selections, so neither side
  is silently ignored.
- Conflicting write flags on `tag`: `--set`, `--clear`, and the
  `--add`/`--remove` pair are mutually exclusive.
- `rm` with neither a feed ref nor `--tag`.

Selecting a lane that matches no feed is not an error: the command completes
with an empty result and exits 0.

A failing `poll` can carry a partial envelope on stdout: when a store write
fails partway through persisting fetched feeds, the feeds already persisted
before the failure are still reported (`new_items`/`items` cover exactly that
subset), and the process still exits with a failure code (70, an internal
error, for the unclassified write failure). An early hard failure (unreachable
store, unknown named feed) leaves stdout empty, as before. A consumer of `poll`
should process stdout even on a failure exit, since it is not necessarily
empty.

## Global flags

Global flags are defined on the root command and inherited by every subcommand.
Configuration precedence is flags, then environment variables, then compiled-in
defaults.

| Flag                | Argument   | Env                     | Default      | Purpose                                                  |
| ------------------- | ---------- | ----------------------- | ------------ | -------------------------------------------------------- |
| `--db`              | `PATH`     | `FEEDWATCH_DB`          | XDG path     | Store location: a filesystem path or a `postgres://` DSN. |
| `--format`          | `FORMAT`   | `FEEDWATCH_FORMAT`      | `json`       | Output format: `json` or `text`.                         |
| `--log-level`       | `LEVEL`    |                         | `info`       | Log level: `error`, `warn`, `info`, or `debug`.          |
| `--quiet`           |            |                         | `false`      | Raise the log floor to errors only.                      |
| `--no-color`        |            |                         | `false`      | Disable color in text output.                            |
| `--user-agent`      | `string`   | `FEEDWATCH_USER_AGENT`  | see below    | HTTP `User-Agent` header.                                |
| `--concurrency`     | `int`      | `FEEDWATCH_CONCURRENCY` | `8`          | Worker pool size for concurrent polling.                 |
| `--connect-timeout` | `duration` |                         | `5s`         | Dial deadline per feed.                                  |
| `--timeout`         | `duration` |                         | `30s`        | Overall deadline per feed.                               |
| `--per-host-delay`  | `duration` | `FEEDWATCH_PER_HOST_DELAY` | `1s`      | Delay between requests to the same site; `0` disables it. |
| `--retry-attempts`  | `int`      | `FEEDWATCH_RETRY_ATTEMPTS` | `3`       | Attempts per feed within one invocation; `1` disables retries. |
| `--failure-threshold` | `int`    | `FEEDWATCH_FAILURE_THRESHOLD` | `10`   | Consecutive failures before a feed is disabled; `0` never disables. |
| `--max-backoff`     | `duration` | `FEEDWATCH_MAX_BACKOFF` | `24h`        | Longest wait before a failing or rate-limited feed is due again. |
| `--header`          | `string`   | `FEEDWATCH_HEADERS`     |              | Header sent to every host, as `Name: Value` (repeatable). |
| `--host-header`     | `string`   | `FEEDWATCH_HOST_HEADERS` |             | Header sent to one host, as `host=Name: Value` (repeatable). |
| `--proxy`           | `URL`      |                         |              | Outbound HTTP proxy URL.                                 |
| `--ca-bundle`       | `FILE`     |                         |              | Path to a custom CA bundle.                              |
| `--min-tls`         | `VERSION`  |                         | `1.2`        | Minimum TLS version: `1.2` or `1.3`.                     |
| `--allow-private`   |            |                         | `false`      | Allow redirects into private address space.              |
| `--help`, `-h`      |            |                         |              | Show help (unaffected by `--format`).                    |
| `--version`, `-v`   |            |                         |              | Print version information as JSON.                       |

The default store location is `$XDG_STATE_HOME/feedwatch/feedwatch.db`, falling
back to `~/.local/state/feedwatch/feedwatch.db` when `XDG_STATE_HOME` is unset.

The default user agent is
`feedwatch/<version> (+https://github.com/andreswebs/feedwatch)`, where
`<version>` is what `--version` reports. A configured value is sent exactly as
given.

## Environment variables

| Variable                                  | Effect                                                                   |
| ----------------------------------------- | ------------------------------------------------------------------------ |
| `FEEDWATCH_DB`                            | Default store location (overridden by `--db`).                           |
| `FEEDWATCH_FORMAT`                        | Default output format (overridden by `--format`).                        |
| `FEEDWATCH_USER_AGENT`                    | Default HTTP `User-Agent` (overridden by `--user-agent`).                |
| `FEEDWATCH_CONCURRENCY`                   | Default worker pool size (overridden by `--concurrency`).                |
| `FEEDWATCH_PER_HOST_DELAY`                | Default delay between requests to one site, `1s` when unset (overridden by `--per-host-delay`). |
| `FEEDWATCH_RETRY_ATTEMPTS`                | Default attempts per feed, `3` when unset (overridden by `--retry-attempts`). |
| `FEEDWATCH_FAILURE_THRESHOLD`             | Default failures before auto-disable, `10` when unset (overridden by `--failure-threshold`). |
| `FEEDWATCH_MAX_BACKOFF`                   | Default longest wait before a retry, `24h` when unset (overridden by `--max-backoff`). |
| `FEEDWATCH_HEADERS`                       | Headers for every host, one `Name: Value` per line; none when unset. `--header` replaces an entry of the same name. |
| `FEEDWATCH_HOST_HEADERS`                  | Headers for one host each, one `host=Name: Value` per line; none when unset. `--host-header` replaces an entry of the same host and name. |
| `XDG_STATE_HOME`                          | Base directory for the default store path.                               |
| `HTTP_PROXY`, `HTTPS_PROXY`, `NO_PROXY`   | Standard outbound proxy configuration, honored when `--proxy` is unset.  |
| `NO_COLOR`                                | When present (any value), disables color in text output.                 |
| `TERM`                                    | A value of `dumb` disables color in text output.                         |

## Request headers

Some feeds need a token, a cookie, or a particular `Accept-Language`. Two settings
add headers to every request that `add`, `poll`, `check`, `discover`, and `import`
send:

- `--header 'Name: Value'` goes to **every** host.
- `--host-header 'host=Name: Value'` goes to **one** host only, and replaces a
  global header of the same name there.

```sh
feedwatch poll --header 'Accept-Language: en, pt'

export FEEDWATCH_HOST_HEADERS="feeds.example.org=Authorization: Bearer ${FEED_TOKEN}"
feedwatch add https://feeds.example.org/private.xml
```

**Put credentials in the environment variables, not in the flags.** Command-line
arguments are visible to other processes on the machine, for example through
`ps`. Each variable holds one entry per line:

```sh
export FEEDWATCH_HOST_HEADERS="feeds.example.org=Authorization: Bearer ${FEED_TOKEN}
127.0.0.1:8099=X-Token: ${OTHER_TOKEN}"
```

Quote an entry as one shell word. Without quotes, `--header X-Token: abc` passes
`abc` as a separate argument, and feedwatch reports an unknown command `abc`.

The rules:

- **The host must match exactly**, apart from letter case. A subdomain, or the
  same name with `www.`, is a different host. A port that is part of the feed URL
  is part of the host: write `127.0.0.1:8099=...` for
  `http://127.0.0.1:8099/feed.xml`.
- **Credentials cannot be global.** `Authorization`, `Cookie`, and
  `Proxy-Authorization` are refused by `--header`, because every publisher would
  receive them.
- **Some names are refused in both forms**, because feedwatch manages them:
  `Host`, `Content-Length`, `Transfer-Encoding`, `Connection`, `Accept-Encoding`,
  `If-None-Match`, and `If-Modified-Since`. Responses are already requested
  compressed.
- **A redirect to another host drops the first host's headers.** The new host
  receives the global headers and its own.
- **A redirect carries no `Referer`**, because the previous address may hold a
  token. To send one, configure it like any other header.
- **A `User-Agent` header replaces `--user-agent`** wherever that header applies.

A refused or malformed entry is a usage error (exit 64), raised before any request
is sent. The message identifies the entry by its header name or its position, as in
`entry 2 of FEEDWATCH_HEADERS`, and never repeats its value. Header values appear in no
output, log, or error, and are not saved in the store, so supply them on every
run.

## Rate limits

A server that limits requests usually says how long to wait. feedwatch reads the
wait from `Retry-After`, `RateLimit-Reset`, or `X-RateLimit-Reset`, in that order
of preference, and acts on it within the run and in the schedule.

**Politeness is applied per site.** A site is a host name without regard to letter
case, a leading `www.`, or the port; any other subdomain is a different site.
Feeds of one site are requested one at a time, `--per-host-delay` apart, while
different sites are requested concurrently.

**A rate limit stops the run for that site only.** This happens when a feed ends
in HTTP 429 or in the HTTP 403 described below, or when a successful response reports that no requests remain
(`RateLimit-Remaining` or `X-RateLimit-Remaining` is zero) and says when the limit
resets. The site's remaining feeds are not requested. They are **deferred**:
counted in `deferred`, listed in `deferrals`, and left out of `polled`, `failed`,
`skipped`, and the exit code. Other sites carry on. A `site_cooldown` warning on
stderr names the site, when at least one of its feeds was deferred:

```json
{"schema_version":1,"level":"warning","code":"site_cooldown","message":"127.0.0.1 is rate limiting requests, feeds left unrequested: 1","hint":"poll again after the wait, less often, or with fewer feeds of this site at a time","details":{"deferred":1,"site":"127.0.0.1","wait_seconds":60}}
```

`wait_seconds` is absent when the server did not say how long to wait.

**A short wait is waited out.** When a 429 names a wait that fits in what is left
of `--timeout`, feedwatch waits and tries again, up to `--retry-attempts`. When it
does not fit, the feed fails at once instead of using up the timeout.

**The next poll is scheduled for the end of the wait**, for the refused feed and
the deferred ones, but never later than `--max-backoff`. Without a stated wait
they are due again after their normal interval. `--force` ignores that schedule,
so a forced poll requests the site again.

**An HTTP 403 can be a rate limit too.** Some servers answer 403 once a request
budget is spent. When the response says that no requests remain **and** names a
wait, feedwatch treats the refusal like a 429, except that it never waits and
retries within the run. The reported `status` stays 403. Any other 403, including
one with only a `Retry-After`, is an ordinary failure.

**A rate limit never disables a feed.** The refused feed is reported in `failures`, with
`retry_after` giving the seconds until it is due, but its failure count does not
change. A separate count, `rate_limited` in `list`, tracks refusals in a row and
returns to zero on the next success. When it reaches `--failure-threshold`, a
`feed_rate_limited` warning is raised once:

```json
{"schema_version":1,"level":"warning","code":"feed_rate_limited","message":"feed refused by rate limiting 10 times in a row","hint":"poll this feed less often, or authenticate with --host-header if its site grants a larger budget","details":{"feed_url":"http://127.0.0.1:8099/throttled/feed.xml","rate_limited":10}}
```

## Commands

### `add <url>`

Subscribe to an explicit feed URL. The URL is validated by actually parsing it
as a feed; HTML pages are rejected with a pointer to `discover`.

Options:

- `--alias <name>` - a short, unique name to reference the feed.
- `--interval <duration>` - minimum poll interval; `0` uses the configured
  default.
- `--tag <name>` - tag to assign (repeatable, or comma-separated). On the
  idempotent re-add path an omitted `--tag` preserves the feed's existing tags and a given `--tag`
  replaces the whole set, so a routine re-add never silently drops a feed out of
  its lanes. Use `tag --clear` to remove every tag.

```sh
feedwatch add http://127.0.0.1:8099/feeds/rss20.xml --alias qarss --interval 30m --tag ai --tag agents
# {"schema_version":1,"ok":true,"url":"http://127.0.0.1:8099/feeds/rss20.xml","alias":"qarss","interval":"30m0s","tags":["agents","ai"],"created":true}
```

A URL that already names a local feed (see `ingest`) is not requested. The feed is
reported with `"created":false`, left unchanged, and a `feed_is_local` warning on
stderr explains how to change its kind:

```sh
feedwatch add https://example.org/source
# {"schema_version":1,"ok":true,"url":"https://example.org/source","alias":"source","tags":["news"],"created":false}
# stderr: {"schema_version":1,"level":"warning","code":"feed_is_local","message":"the feed is local and was left unchanged",
#          "hint":"to fetch it instead, remove it with 'feedwatch rm' and add it again; its stored items are removed too",
#          "details":{"feed_url":"https://example.org/source"}}
```

### `rm [<url|alias>]`

Unsubscribe a feed by URL or unique alias, or every feed in a lane with
`--tag`, removing their stored items. A ref and `--tag` together, and neither of
them, are both usage errors (exit 64).

`removed` is an array of canonical URLs on every path, including a single-ref
`rm`, so a caller never parses two shapes for one command. It is `[]` when a
lane matched no feed.

Options:

- `--tag <name>` - unsubscribe every feed carrying this tag (repeatable, or
  comma-separated).
- `--match <all|any>` - multi-tag semantics; `all` by default.

```sh
feedwatch rm qarss
# {"schema_version":1,"ok":true,"removed":["http://127.0.0.1:8099/feeds/rss20.xml"]}
feedwatch rm --tag security
# {"schema_version":1,"ok":true,"removed":["http://127.0.0.1:8099/feeds/atom.xml"]}
```

### `list`

List subscriptions with their health. Every feed view carries a `tags` array,
always present and `[]` when the feed is untagged, and these health fields:

- `source` - `http` for a feed that is fetched, `local` for one whose documents
  are supplied through `ingest`.
- `status` - `active` or `disabled`.
- `failures` - consecutive failures; reaching `--failure-threshold` disables the
  feed.
- `rate_limited` - consecutive refusals by rate limiting, counted separately (see
  [Rate limits](#rate-limits)).
- `last_error` - the most recent error, omitted when there is none.

Options:

- `--tag <name>` - tag to filter by (repeatable, or comma-separated); all feeds
  when omitted.
- `--match <all|any>` - multi-tag semantics; `all` by default.

```sh
feedwatch list
# {"schema_version":1,"ok":true,"feeds":[{"url":"http://127.0.0.1:8099/feeds/atom.xml","alias":"qaatom","tags":["security"],"source":"http","status":"active","failures":0,"rate_limited":0},
#           {"url":"http://127.0.0.1:8099/feeds/jsonfeed.json","alias":"qajson","tags":[],"source":"http","status":"active","failures":0,"rate_limited":0},
#           {"url":"http://127.0.0.1:8099/feeds/rss20.xml","alias":"qarss","interval":"30m0s","tags":["agents","ai"],"source":"http","status":"active","failures":0,"rate_limited":0}]}
feedwatch list --tag ai
# {"schema_version":1,"ok":true,"feeds":[{"url":"http://127.0.0.1:8099/feeds/rss20.xml","alias":"qarss","interval":"30m0s","tags":["agents","ai"],"source":"http","status":"active","failures":0,"rate_limited":0}]}
```

### `poll [feed...]`

Poll feeds and report new items. With no arguments, only feeds whose interval
has elapsed are polled (respecting a feed's declared `<ttl>`); named feeds (by
URL or alias) restrict the run to those feeds. Local feeds are never polled, and
naming one is a usage error (exit 64) that sends no request.

An item is new when its `(feed_url, dedup_key)` identity has not been recorded
before; new items are returned and marked seen as part of a successful poll. A
second immediate poll returns an empty set. Conditional GET (`If-None-Match` and
`If-Modified-Since`) is always sent, and parsing is skipped on `304 Not
Modified`.

The envelope reports the per-feed outcome: `polled` feeds attempted (with the
invariant `polled == succeeded + failed`), `skipped` feeds left unpolled because
they were not due, `fetched` items parsed across all successful 200 responses
(304 Not Modified responses contribute 0), `new_items` items stored for the
first time, `deduped` items already known (`deduped = fetched - new_items`), the
`items` themselves, and a `failures` list (always present, empty when no feed
failed) with one `{feed_url, category, message, status?, hint?, retry_after?}`
entry per failed feed.
`message` carries the underlying error detail and is always present. `status` is
only present for `http` failures. `timeout` is a distinct `category`; no
`message` parsing is needed to distinguish a timeout from other network errors.
`hint` names the setting to change and is present for HTTP 401, 403, and 429.
`retry_after` is present for a feed refused by [rate limiting](#rate-limits): the
seconds until the feed is next due.

`deferred` counts the feeds that were due but not requested because their site
declared a rate limit, and `deferrals` lists them with the time each is `next_due`.
A deferred feed is in no other count and does not affect the exit code (see
[Rate limits](#rate-limits)).

Options:

- `--force`, `--all` - poll every active feed, ignoring the schedule.
- `--tag <name>` - poll only feeds carrying this tag (repeatable, or
  comma-separated). Alone it narrows the scheduled selection, so a lane runs on its own cadence; with
  `--force` it narrows the forced selection to that lane's active feeds. It
  cannot be combined with named feeds (exit 64).
- `--match <all|any>` - multi-tag semantics; `all` by default.
- `--fields <list>` - project the reported new items to a subset of item fields
  (repeatable, or comma-separated), with the same names and rules as `items
  --fields`. Every other envelope key (the counts, `failures`, `renamed`, and
  `deferrals`) is unchanged. Projection shapes output only: every new item is still stored and
  marked seen in full, so a later `items` query can read its content. An unknown
  field name is a usage error (exit 64) raised before any feed is fetched. Use
  it to keep scheduled runs small, since full items carry `content_html` and
  `content_text`.

A hard failure while persisting a fetched feed (a store write error) aborts the
run and exits with a failure code (70, an internal error, for the unclassified
write failure), but the envelope for feeds already persisted before the failure
is still written to stdout, since that work is durable; a retry reports the
remaining feeds as new. An early hard failure (before any feed is fetched, such
as an unreachable store, exit 69, or an unknown named feed, a usage error, exit
64) leaves stdout empty.

```sh
feedwatch poll --fields title          # only due feeds, titles only
# {"schema_version":1,"ok":true,"polled":3,"succeeded":3,"failed":0,"skipped":0,"fetched":7,"new_items":7,"deduped":0,
#   "items":[{"feed_url":"http://127.0.0.1:8099/feeds/atom.xml","title":"Atom entry one"},...],
#   "failures":[],"renamed":[],"deferred":0,"deferrals":[]}
feedwatch poll                         # immediately again
# {"schema_version":1,"ok":true,"polled":0,"succeeded":0,"failed":0,"skipped":3,"fetched":0,"new_items":0,"deduped":0,"items":[],"failures":[],"renamed":[],"deferred":0,"deferrals":[]}
feedwatch poll --force --tag ai,security --match any
# {"schema_version":1,"ok":true,"polled":2,"succeeded":2,"failed":0,"skipped":0,"fetched":0,"new_items":0,"deduped":0,"items":[],"failures":[],"renamed":[],"deferred":0,"deferrals":[]}
```

In the next store three feeds share one site. The first succeeds, the second is
refused, and the third is deferred. The exit code is 3, from the first two:

```sh
feedwatch poll --fields title
# {"schema_version":1,"ok":true,"polled":2,"succeeded":1,"failed":1,"skipped":0,"fetched":3,"new_items":3,"deduped":0,
#   "items":[{"feed_url":"http://127.0.0.1:8099/feeds/rss20.xml","title":"First post"},...],
#   "failures":[{"feed_url":"http://127.0.0.1:8099/throttled/feed.xml","category":"http","status":429,"message":"server returned HTTP 429",
#                "hint":"the host is rate limiting requests; the feed is next due at 2026-12-25T11:37:02Z; raise --per-host-delay to space requests to one host further apart","retry_after":60}],
#   "renamed":[],"deferred":1,
#   "deferrals":[{"feed_url":"http://127.0.0.1:8099/throttled/other.xml","next_due":"2026-12-25T11:37:02.639468Z"}]}
```

`skipped` counts feeds that were in the selection but not due, so under `--tag`
it counts against the lane rather than against the whole subscription list.

### `check [feed...]`

Validate feed reachability and parseability without storing items or updating
any state. With no arguments every active feed is checked; named feeds (by URL
or alias) restrict the run to those feeds. Disabled feeds can be checked when
named explicitly. Local feeds are never checked, and naming one is a usage error
(exit 64).

Each feed is fetched with an unconditional GET (no `If-None-Match` or
`If-Modified-Since` validators; a 304 would prove nothing about parseability)
and the response body is parsed with the shared parser. No items are stored, no
ETags or schedule timestamps are written, and the failure-lifecycle counters are
not updated. The command is read-only from the store's perspective.

The envelope reports `checked` feeds attempted, `passed` feeds that fetched and
parsed cleanly, `failed` feeds that did not, and a `failures` list (always
present, empty when no feed failed) with one `{feed_url, category, message,
status?, hint?}` entry per failed feed, the same shape as the poll failures list
without `retry_after`, since `check` schedules nothing.

Feeds of one site are checked one at a time, `--per-host-delay` apart, so checking
many feeds of one site takes correspondingly long. When a site declares a rate
limit its remaining feeds are not requested: they are counted in `deferred` and
listed in `deferrals` by `feed_url` alone, and affect neither the other counts nor
the exit code. A check that is interrupted reports only the feeds it reached.

Exit codes mirror `poll`:

- 0: all checked feeds passed (or nothing to check)
- 2: all checked feeds failed (a result sub-code, the command completed)
- 3: partial: some feeds passed and some failed (a result sub-code)
- 64/65/69/70/78: whole-invocation failures (usage, too-new data, store
  unavailable, internal, config) per the exit-code taxonomy above

Options:

- `--tag <name>` - check only feeds carrying this tag (repeatable, or
  comma-separated). The same selection rules as `poll --tag`, including that it cannot be combined with
  named feeds (exit 64).
- `--match <all|any>` - multi-tag semantics; `all` by default.

```sh
feedwatch check
# {"schema_version":1,"ok":true,"checked":3,"passed":3,"failed":0,"failures":[],"deferred":0,"deferrals":[]}
feedwatch check --tag ai
# {"schema_version":1,"ok":true,"checked":1,"passed":1,"failed":0,"failures":[],"deferred":0,"deferrals":[]}
feedwatch check http://127.0.0.1:9/feed.xml
# {"schema_version":1,"ok":true,"checked":1,"passed":0,"failed":1,
#   "failures":[{"feed_url":"http://127.0.0.1:9/feed.xml","category":"network","message":"Get \"http://127.0.0.1:9/feed.xml\": dial tcp 127.0.0.1:9: connect: connection refused"}],
#   "deferred":0,"deferrals":[]}
```

Typical use as a cron health check after `import --no-validate`:

```sh
*/60 * * * * feedwatch check >> ~/check-results.jsonl 2>> ~/feedwatch.log
```

### `ingest <feed>`

Record a feed document that the caller obtained itself. Use it for a source that
feedwatch cannot fetch: the document gets the same normalization, deduplication,
storage, and history queries as a polled feed, and nothing is requested.

The document is read from standard input, or from `--file`. Every format `poll`
parses is accepted.

The target is a **local feed**, created by `ingest --create` or by importing a
`feedwatch-local` outline. Its identifier is an absolute URI of any scheme that
the caller chooses, such as `https://example.org/source` or
`urn:example:notes`. It is only a name: `poll` and `check` skip local feeds and
refuse to name one. Every other command treats a local feed like any other. A feed
stays local, or fetched, for its whole life.

Options:

- `--file <file>` - read the document from this file instead of standard input.
- `--create` - create the feed as a local feed when it does not exist. Without it,
  an unknown feed is a usage error (exit 64). It has no effect on a feed that
  exists, so a scheduled job can always pass it.
- `--alias <name>` - alias for a created feed. Needs `--create`.
- `--tag <name>` - tag for a created feed (repeatable, or comma-separated). Needs
  `--create`.
- `--base-url <url>` - base URL for relative links. It is a fallback, used only
  when neither the item nor the document declares a link of its own.
- `--fields <list>` - project the reported new items to a subset of item fields
  (repeatable, or comma-separated), as in `poll`.

```sh
curl --silent --fail "${SOURCE_URL}" | feedwatch ingest https://example.org/source --create --alias source --tag news --fields title
# {"schema_version":1,"ok":true,"feed_url":"https://example.org/source","created":true,"fetched":2,"new_items":2,"deduped":0,
#   "items":[{"feed_url":"https://example.org/source","title":"Atom entry one"},{"feed_url":"https://example.org/source","title":"Atom entry two"}]}
feedwatch ingest source --file atom.xml       # the same document again
# {"schema_version":1,"ok":true,"feed_url":"https://example.org/source","created":false,"fetched":2,"new_items":0,"deduped":2,"items":[]}
```

`fetched`, `new_items`, and `deduped` mean what they mean in `poll`. A failure
stores nothing, creates no feed, and does not count against the feed:

- **64**: the feed does not exist and `--create` was not given, the feed is a
  fetched one, the identifier is not an absolute URI, or no document was supplied
  (standard input is a terminal or the null device, and there is no `--file`).
- **65**: the document is not a feed.
- **74**: the document could not be read.

```sh
feedwatch ingest source --file page.html; echo "exit=$?"
# stderr: {"schema_version":1,"ok":false,"error":{"code":"invalid_feed_document","message":"invalid feed document: Failed to detect feed type",
#          "hint":"supply a complete RSS, Atom, or JSON Feed document"}}
# exit=65
```

### `items`

Re-query stored item history. By default the full normalized item is returned;
`--fields` narrows the projection to keep large triage queries cheap.

Options:

- `--feed <url|alias>` - feed to query (repeatable); all feeds when omitted. Each
  value is one feed, commas included, so name two feeds with two flags.
- `--tag <name>` - restrict to items from feeds carrying this tag (repeatable, or
  comma-separated); all feeds when omitted. The output shape is unchanged, just filtered.
- `--match <all|any>` - multi-tag semantics; `all` by default.
- `--since <when>`, `--until <when>` - time bounds, RFC3339 or relative such as
  `24h` or `7d`.
- `--time-field <published|fetched>` - which time the `--since`/`--until` window
  filters on (default `published`). A digest or any "what is new" query should
  use `--time-field fetched`: it is the only axis that covers every item that
  newly arrived, since `fetched_at` is never null, while a publication window
  drops items whose feed declares no date and items that carry an old date but
  were only fetched now (new subscriptions, backfills, feeds that were down).
  `published` filters on the publication time, excluding items whose
  `published_at` is null (the fetch time is never substituted); `fetched`
  filters on the always-present fetch time. Independent of `--order`: you can
  window on one axis and sort by the other.
- `--limit <int>` - maximum items to return; `0` returns all.
- `--offset <int>` - items to skip before returning results.
- `--order <spec>` - sort: `published|fetched` and `asc|desc` (default
  `published desc`).
- `--contains <text>` - substring matched over title and content.
- `--fields <list>` - project to a subset of item fields (repeatable, or
  comma-separated). Valid fields: `id`, `title`, `link`, `summary`,
  `summary_text`, `content_html`, `content_text`, `content_mime_type`, `base_url`, `author`,
  `categories`, `enclosures`, `published_at`, `updated_at`, `fetched_at`. The
  result carries exactly the requested fields plus the always-on `feed_url`
  identity field. Naming `feed_url` itself is accepted as a no-op, since it is
  emitted regardless. An unknown field name is a usage error (exit 64) that
  returns no partial results; the error message lists all valid field names, and
  when the unknown name closely resembles a valid field, the error also includes
  a did-you-mean suggestion. `published_at` and `updated_at` are nullable
  (`null` when unparseable); `fetched_at` is always present.

Window versus sort: `--time-field` picks which time the `--since`/`--until`
window matches, and `--order` picks which time the results are sorted by. There
is no separate fetch-time bound flag; `--since 24h --time-field fetched` is the
fetch-time window, and it combines freely with a publication-time sort:

```sh
feedwatch items --since 24h --time-field fetched --order published desc
```

```sh
feedwatch items --feed qarss --since 7d --limit 50
feedwatch items --contains release --order published desc
feedwatch items --since 7d --time-field fetched --order fetched desc
feedwatch items --since 7d --fields title 2>items.log
# {"schema_version":1,"ok":true,"items":[{"feed_url":"http://127.0.0.1:8099/feeds/rss20.xml","title":"Dated post"}],"omitted_no_date":2}
# items.log: {"time":"...","level":"INFO","msg":"excluded items with no publication date","count":2,"axis":"published","hint":"use --time-field fetched to window on fetch time, which is never null"}
feedwatch items --feed qarss --fields title,link,published_at,fetched_at
feedwatch items --tag ai --fields title
# {"schema_version":1,"ok":true,"items":[{"feed_url":"http://127.0.0.1:8099/feeds/rss20.xml","title":"Third post"},
#   {"feed_url":"http://127.0.0.1:8099/feeds/rss20.xml","title":"Second post"},
#   {"feed_url":"http://127.0.0.1:8099/feeds/rss20.xml","title":"First post"}]}
```

Each normalized item has this shape (optional fields are omitted when empty):

```json
{
  "id": "...",
  "feed_url": "...",
  "title": "...",
  "link": "...",
  "summary": "short description, as the feed sent it",
  "summary_text": "short description as plain text",
  "content_html": "<p>full <a href=\"...\">...</a></p>",
  "content_text": "full readable text",
  "content_mime_type": "text/html",
  "base_url": "https://blog.example/",
  "author": "...",
  "categories": ["go"],
  "enclosures": [{ "url": "...", "type": "audio/mpeg", "length": 5768960 }],
  "published_at": "2026-06-27T10:00:00Z",
  "updated_at": "2026-06-27T10:00:00Z",
  "fetched_at": "2026-06-27T10:05:00Z"
}
```

`summary` is the feed's description verbatim and may carry HTML tags and
entities. `summary_text` is the same description rendered to plain text by the
rules `content_text` uses: entities decoded, tags and image alt text dropped,
block elements separated by newlines. Items stored before `summary_text`
existed gain it the next time a poll sees them in their feed; an item that has
already left its feed keeps an empty `summary_text`, so fall back to `summary`.

All dates are normalized to RFC3339 UTC. The publication time `published_at` is
what the feed declares; a date that cannot be parsed is stored as null and is
never fabricated. On the publication axis a null `published_at` is excluded from
`--since`/`--until` windows (it is not coalesced to the fetch time), and it is
ordered last under `desc` and first under `asc`. When such a window drops one or
more dateless items, the result envelope reports the count as `omitted_no_date`
(absent when zero) and an informational line is logged to stderr, with a `hint`
naming `--time-field fetched`. The fetch time `fetched_at` is the moment
feedwatch first recorded the item; it is always present (never null) and is the
reliable freshness signal selected by `--time-field fetched`, which this
exclusion never affects. Window a digest on the fetch time; window on the
publication time only when the question is "what was published then", and
expect undated items to be absent from the answer.

### `prune`

Trim stored item history. Pruning deletes item rows but preserves each item's
dedup fingerprint, so a pruned item that a feed still advertises is never
re-emitted as new. There is no automatic pruning.

Options:

- `--keep-days <int>` - tombstone items older than this many days.
- `--max-items <int>` - keep at most this many items per feed, tombstoning the
  rest.
- `--tag <name>` - prune only the history of feeds carrying this tag (repeatable,
  or comma-separated); all feeds when omitted. `--tag` narrows a prune rather than
  authorizing one, so a bare `prune --tag ai` with neither `--keep-days` nor
  `--max-items` is still a usage error (exit 64).
- `--match <all|any>` - multi-tag semantics; `all` by default.

```sh
feedwatch prune --keep-days 90
feedwatch prune --max-items 500
feedwatch prune --tag ai --keep-days 30
# {"schema_version":1,"ok":true,"pruned":3}
```

### `discover <url>`

Read-only lister of candidate feeds. It performs `<link rel="alternate">`
autodiscovery, then a bounded probe of common feed paths, validating every
candidate by actually parsing it. Each candidate is tagged with a `source` of
`autodiscovery` or `probe`.

```sh
feedwatch discover https://example.com
# {"schema_version":1,"ok":true,"candidates":[{"title":"Blog","url":".../feed.xml",
#   "type":"application/atom+xml","source":"autodiscovery"}]}
```

### `enable <url|alias>` and `disable <url|alias>`

`disable` marks a feed so `poll` skips it; `enable` re-enables a disabled feed
and resets its failure lifecycle so it is due again. A feed that hits the
consecutive-failure threshold (`--failure-threshold`, default 10) is auto-disabled and surfaced in
`list`; `enable` resumes it. The poll that crosses the threshold also emits a
`feed_auto_disabled` NDJSON warning on stderr, so an agent learns of the disable
from the invocation that caused it rather than by later noticing the feed gone
quiet:

```json
{"schema_version":1,"level":"warning","code":"feed_auto_disabled","message":"feed disabled after 10 consecutive failures","hint":"re-enable with: feedwatch enable <feed>","details":{"feed_url":"https://flaky.example/feed.xml","failures":10}}
```

A refusal by rate limiting does not count toward the threshold, so a throttled feed is never
disabled for it (see [Rate limits](#rate-limits)).

The warning does not change the poll exit code (a poll where every targeted feed
failed still exits 2), and it is emitted even under `--quiet`.

```sh
feedwatch disable https://flaky.example/feed.xml
feedwatch enable https://flaky.example/feed.xml
```

### `tag <url|alias>`

Read or edit the tags on one subscription, identified by URL or unique alias.
With no write flag the command is a read. Tags are canonicalized on write
(trimmed, lowercased, deduplicated, stored sorted), so the reported set is the
stored set rather than what was asked for.

Options:

- `--add <name>` - tag to add (repeatable, or comma-separated); adding a tag the feed already
  carries is a no-op, not a duplicate.
- `--remove <name>` - tag to remove (repeatable, or comma-separated); removing an
  absent tag is a no-op, not an error.
- `--set <name>` - replace the feed's tags with exactly these (repeatable, or
  comma-separated).
- `--clear` - remove every tag from the feed.

`--set`, `--clear`, and the `--add`/`--remove` pair are mutually exclusive;
combining them is a usage error (exit 64).

The result carries the resulting `tags` plus the `added` and `removed` delta, so
a caller sees what actually changed rather than what it requested. All three are
always present, and `added`/`removed` are `[]` on a read or an idempotent write.

```sh
feedwatch tag qarss
# {"schema_version":1,"ok":true,"url":"http://127.0.0.1:8099/feeds/rss20.xml","tags":["agents","ai"],"added":[],"removed":[]}
feedwatch tag qarss --add research
# {"schema_version":1,"ok":true,"url":"http://127.0.0.1:8099/feeds/rss20.xml","tags":["agents","ai","research"],"added":["research"],"removed":[]}
feedwatch tag qarss --remove agents
# {"schema_version":1,"ok":true,"url":"http://127.0.0.1:8099/feeds/rss20.xml","tags":["ai","research"],"added":[],"removed":["agents"]}
feedwatch tag qarss --set ai,agents,research
# {"schema_version":1,"ok":true,"url":"http://127.0.0.1:8099/feeds/rss20.xml","tags":["agents","ai","research"],"added":["agents"],"removed":[]}
```

### `tags`

List every tag in use with the number of subscriptions carrying it, sorted by
tag name and counting feeds of any status, so a disabled feed still contributes
to its lane's count. It takes no flags.

```sh
feedwatch tags
# {"schema_version":1,"ok":true,"tags":[{"tag":"agents","feeds":1},{"tag":"ai","feeds":1},{"tag":"research","feeds":1},{"tag":"security","feeds":1}]}
```

### `import <file|->` and `export`

`import` reads an OPML outline from a file or stdin (`-`), walks it recursively,
adds each feed, uses `text` or `title` as the alias when one is free, and reports
per-entry results without failing the whole import on one bad entry. By default
it validates each feed the way `add` does, fetching and parsing it before
subscribing, so a reported `added` count means those feeds actually resolve and
parse; validation runs concurrently under `--concurrency` with the same
transient-retry policy as other fetches, and a feed that fails to fetch or parse
is recorded in `failed` rather than subscribed. `export` writes the current
subscriptions and aliases as valid OPML 2.0.

A feed without an alias stays without one: `export` labels it with its address,
because OPML requires a label, and `import` does not take a feed's own address as
its alias.

Tags round-trip through the OPML `category` attribute, per the OPML 2.0
convention: `export` writes each feed's tags comma-separated (and omits the
attribute entirely for an untagged feed), and `import` reads `category` back
into the feed's tags, canonicalizing each entry by the same rules as `--tag`. An
empty or unparseable `category` is ignored rather than failing the outline.
Commas are illegal inside a tag name, so the encoding is unambiguous.

A local feed is exported as an outline of type `feedwatch-local`, with its
identifier in `feedwatchId` and no `xmlUrl`, because there is no address another
reader could subscribe to. Other readers, and feedwatch versions that predate
local feeds, ignore such an outline without reporting it. `import` creates the
local feed from it, with its alias and tags, and never requests it. Items are not
part of the export, so an imported local feed starts empty. A `feedwatch-local`
outline is a `failed` entry when its identifier is missing, is not an absolute
URI, or already names a fetched feed.

Options:

- `--no-validate` - subscribe every syntactically valid feed without fetching
  it (fast bulk-add). A successful import then does not imply the feeds are
  reachable. When reading stdin, write it before the `-`.
- `export --tag <name>` - export only feeds carrying this tag (repeatable, or
  comma-separated), so one lane becomes one OPML document.
- `export --match <all|any>` - multi-tag semantics; `all` by default.
- `export -o <file>` - write OPML to this file instead of stdout.

```sh
feedwatch import subs.opml
# {"schema_version":1,"ok":true,"added":0,"skipped":1,"failed":[{"xmlUrl":"http://127.0.0.1:9/feed2.xml","reason":"usage http://127.0.0.1:9/feed2.xml: could not fetch http://127.0.0.1:9/feed2.xml to validate it as a feed"}]}
feedwatch import --no-validate subs.opml   # fast bulk-add, no reachability check
feedwatch export -o backup.opml
feedwatch export | curl ...
feedwatch export --tag security
```

```xml
<?xml version="1.0" encoding="UTF-8"?>
<opml version="2.0">
  <head>
    <title>feedwatch subscriptions</title>
  </head>
  <body>
    <outline type="rss" text="qaatom" title="qaatom" xmlUrl="http://127.0.0.1:8099/feeds/atom.xml" category="security"></outline>
  </body>
</opml>
```

The outline of a local feed, from `feedwatch export --tag news`:

```xml
<outline type="feedwatch-local" text="source" title="source" category="news" feedwatchId="https://example.org/source"></outline>
```

### `migrate`

Versioned migrations are embedded in the binary and applied idempotently inside
a transaction. A fresh machine needs no manual setup; any command ensures the
schema on startup. `migrate` makes that step explicit.

Options:

- `--status` - report schema version, pending count, and backend without
  applying.

```sh
feedwatch migrate
# {"schema_version":1,"ok":true,"applied":4,"store_schema_version":4}
feedwatch migrate --status
# {"schema_version":1,"ok":true,"store_schema_version":4,"pending":0,"backend":"sqlite"}
```

`store_schema_version` is the database schema version and is independent of the
envelope head's `schema_version`, which versions the JSON output contract. A
store migrated by a newer binary is refused by an older one, which exits 65
rather than risk corrupting data written by a future version.

### `schema [command]`

Emit the machine-readable interface contract. Bare `feedwatch schema` describes
the whole tool: `tool` and `version`, a `commands` array, a tool-level
`exit_codes` (the sorted union of every command's declared codes), an `errors`
inventory, and the inherited `global_flags`. Each entry in `errors` is a
`{code, exit_code, hint}` triple projected from the error registry, so the
documented error surface cannot drift from the real one. For each command, its
arguments and flags (name, type, default, and the same `usage` text `--help`
prints, so what a flag governs is readable from the contract; plus `env`, the
environment variables that set the flag, and `separator`, the character that
separates several values in one occurrence, each only when it applies), its per-command
`exit_codes` map, and a JSON Schema for its output envelope are reported. `feedwatch schema <command>`
narrows to that one command.

```sh
feedwatch schema
# {"schema_version":1,"ok":true,"tool":"feedwatch","version":"1.0.0","commands":[...],
#  "exit_codes":[0,2,3,64,65,69,70,74,78],
#  "errors":[{"code":"usage_error","exit_code":64,"hint":"check the command arguments and flags; run the command with --help"}, ...],
#  "global_flags":[...]}

feedwatch schema poll
# {"schema_version":1,"ok":true,"command":"poll","args":[{"name":"feed","variadic":true}],
#  "flags":[{"name":"--force","aliases":["--all"],"type":"bool","usage":"poll every active feed, ignoring the schedule"},
#           {"name":"--tag","type":"stringSlice","usage":"poll only feeds carrying this tag (repeatable, or comma-separated); cannot be combined with named feeds","separator":","}, ...],
#  "exit_codes":{"0":"all targeted feeds succeeded", ...},
#  "output_schema":{ ... JSON Schema ... }}
```

## Scheduling

feedwatch never loops on its own. Cadence is driven externally by an agent,
cron, or a systemd timer that invokes `poll` repeatedly. Because each run is a
one-shot whose stdout is clean JSON and whose diagnostics go to stderr, output
appends cleanly to a JSONL log while errors collect separately. Window a digest
on the fetch time (`items --since 24h --time-field fetched`): it is the only axis
that covers every item that newly arrived, including items whose feed declares
no publication date and items that were backfilled with an old one.

### cron

```sh
# crontab: poll every 30 minutes, append new items, log errors.
*/30 * * * * feedwatch poll >> "${HOME}/feed-items.jsonl" 2>> "${HOME}/feedwatch.log"
# Same cadence, counts and titles only: the full item is still stored, and
# the JSONL stays small when the content is read back later with `items`.
*/30 * * * * feedwatch poll --fields title >> "${HOME}/feed-polls.jsonl" 2>> "${HOME}/feedwatch.log"
```

### One cron entry per lane

A per-lane digest is one script per lane against **one** database. Splitting
lanes across separate databases would break global deduplication: an item
carried by two feeds in two databases is stored, and reported as new, twice.
`--tag` is the mechanism precisely so a lane can be scheduled independently
without splitting state.

```sh
#!/usr/bin/env bash
# ~/bin/feedwatch-lane-ai
set -o errexit -o nounset -o pipefail
export FEEDWATCH_DB="${FEEDWATCH_DB:-${HOME}/.local/state/feedwatch/feedwatch.db}"

feedwatch poll --force --tag ai --timeout 20s --concurrency 12 \
  --fields title --fields feed_url

feedwatch items --tag ai --since 24h --time-field fetched \
  --fields title --fields feed_url --fields link --fields summary_text \
  --limit 0
```

The query windows on the fetch time so the digest covers everything the poll
stored in the last day; a publication-time window would drop undated items
(reported as `omitted_no_date`) and anything fetched now but published earlier.
The default `published desc` sort still applies, which reads naturally and
places undated items last.

The poll step is projected because the `items` query that follows is the
digest's source of content; without `--fields`, the poll envelope carries the
full `content_html` and `content_text` of every new item (one reported daily
run emitted 3.7 MB), all of it repeated by the query. Every item is still
stored in full.

```sh
# crontab: each lane on its own cadence, all against the same store.
0  */2 * * * "${HOME}/bin/feedwatch-lane-ai"    >> "${HOME}/lane-ai.jsonl"    2>> "${HOME}/feedwatch.log"
15 */6 * * * "${HOME}/bin/feedwatch-lane-infra" >> "${HOME}/lane-infra.jsonl" 2>> "${HOME}/feedwatch.log"
```

Dropping `--force` makes each run honor the per-feed schedule and backoff within
the lane, which is the politer default when the cron cadence is tighter than the
feeds' intervals.

### systemd timer

A service unit that runs a single poll:

```ini
# ~/.config/systemd/user/feedwatch.service
[Unit]
Description=feedwatch poll

[Service]
Type=oneshot
Environment=FEEDWATCH_DB=%h/.local/state/feedwatch/feedwatch.db
ExecStart=/usr/local/bin/feedwatch poll
StandardOutput=append:%h/feed-items.jsonl
StandardError=append:%h/feedwatch.log
```

A timer that drives it every 30 minutes:

```ini
# ~/.config/systemd/user/feedwatch.timer
[Unit]
Description=Run feedwatch poll every 30 minutes

[Timer]
OnBootSec=5min
OnUnitActiveSec=30min
Persistent=true

[Install]
WantedBy=timers.target
```

Enable it with:

```sh
systemctl --user enable --now feedwatch.timer
```

The agent or operator decides cadence; feedwatch itself stays a simple,
externally-driven sensor.
