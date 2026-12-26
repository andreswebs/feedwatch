# feedwatch

feedwatch is an agent-first command-line tool for watching RSS and Atom feeds.
Its primary user is an AI agent, not a human at a terminal, so every command
emits structured JSON on stdout, reports failures as structured objects on
stderr, and returns meaningful exit codes.

feedwatch is pure, deterministic plumbing: it fetches, parses, normalizes,
stores, deduplicates, and queries feed items. It makes no LLM calls and needs no
API keys or credentials of its own. All content intelligence (summarizing, ranking, triage)
is left to the calling agent, which reasons over the clean JSON feedwatch
returns.

## Execution model

feedwatch is stateful and one-shot. There is no daemon and no blocking loop.
Each command is a short-lived invocation that reads and writes persistent state,
then exits. "Watch" describes the purpose (subscription state persists across
invocations), not a running process: an agent, cron, or a systemd timer decides
when to poll.

Because state persists between calls, `poll` reports only what is new since the
previous poll and handles deduplication and conditional-GET bookkeeping
internally.

```sh
feedwatch add https://blog.example/feed.xml
feedwatch poll        # reports new items, marks them seen
feedwatch poll        # immediately again: nothing new
```

## Install

feedwatch is a self-contained binary with no runtime dependencies. Build it from
source with Go 1.27 or newer:

```sh
make build            # produces bin/feedwatch-<os>-<arch> for the host platform
make build-all        # cross-compiles every supported platform into bin/
```

`make build` runs the full quality gate (format check, vet, lint, test) before
compiling. To install directly with the Go toolchain instead:

```sh
cd src && go install ./cmd/feedwatch
```

Put the resulting binary on your `PATH` as `feedwatch`. The examples below assume
that.

## Quickstart

```sh
# Subscribe to a feed, optionally giving it a short alias.
feedwatch add https://blog.go.dev/feed.atom --alias godev

# Poll due feeds; new items are returned and marked seen.
feedwatch poll
# {"schema_version":1,"ok":true,"polled":1,"skipped":0,"new_items":3,"items":[...]}

# Re-query stored history at any time, with filters.
feedwatch items --feed godev --since 7d --limit 50

# Everything that arrived in the last day, including items with no
# publication date: window on the fetch time, which is never null.
feedwatch items --since 24h --time-field fetched

# List subscriptions and their health.
feedwatch list
```

Feeds can be grouped into **lanes** by tag, so one interest group can be polled,
queried, or exported on its own without splitting state across databases (which
would break global deduplication):

```sh
feedwatch add https://blog.go.dev/feed.atom --alias godev --tag go --tag lang
feedwatch tag godev --add release        # or --remove, --set, --clear
feedwatch tags                           # the vocabulary, with feed counts

feedwatch poll --tag go                  # only due feeds in the lane
feedwatch items --tag go --since 24h
feedwatch export --tag go -o go-lane.opml
```

`--tag` is repeatable (or comma-separated) and `--match all|any` chooses the
multi-tag semantics. It is accepted by `list`, `poll`, `check`, `items`,
`prune`, `rm`, and `export`.

A feed that needs a token can get one through a header sent to its host only. Set
it in the environment, since command-line arguments are visible to other
processes:

```sh
export FEEDWATCH_HOST_HEADERS="feeds.example.org=Authorization: Bearer ${FEED_TOKEN}"
feedwatch add https://feeds.example.org/private.xml
```

When feedwatch cannot fetch a source, supply the feed document yourself. The items
are deduplicated and stored like any others, and nothing is requested:

```sh
curl --silent --fail "${SOURCE_URL}" | feedwatch ingest https://example.org/source --create --alias source
feedwatch items --feed source
```

To turn a site homepage into a feed URL, call `discover` first (it never
guesses over the network during `add`):

```sh
feedwatch discover https://example.com
# {"candidates":[{"title":"Blog","url":".../feed.xml","source":"autodiscovery"}]}
feedwatch add https://example.com/feed.xml
```

## Use as a library

The CLI is one frontend over an importable Go library: everything the binary does,
it does by calling `App` methods and rendering the result types they return.

```go
import "github.com/andreswebs/feedwatch"

app, err := feedwatch.New(feedwatch.Defaults())
if err != nil {
	return err
}
defer func() { _ = app.Close() }()

res, err := app.Poll(ctx, feedwatch.PollRequest{})
if err != nil && res.Polled == 0 {
	return err
}
for _, item := range res.Items {
	fmt.Printf("%s\t%s\n", item.Title, item.Link)
}
```

Four packages are public: `feedwatch` (the `App`, its options, and the request and
result types), `feedwatch/core` (domain types and the error taxonomy),
`feedwatch/store` (the backend interface), and `feedwatch/daemon` (an embeddable
poll scheduler). The stability commitment they carry is stated in the `feedwatch`
package documentation.

See [docs/library.md](docs/library.md) for the use-case table, the error model,
implementing a custom store, and embedding the daemon.

## The agent contract

feedwatch is built to be driven by a program:

- stdout carries pure result JSON in a consistent envelope. Piping stdout into
  `jq` never chokes on a diagnostic. `--format text` switches to human-friendly
  tables for the occasional interactive use.
- stderr carries structured JSON log lines and structured error objects,
  including per-feed failures with a category (`network`, `http`, `parse`,
  `timeout`) and message.
- Exit codes let an agent branch without parsing output, following the
  family-wide taxonomy in [ADR 0001](docs/adr/0001-exit-code-taxonomy.md): `0`
  success; `2` all targeted feeds failed and `3` partial success are poll result
  sub-codes (the command completed); whole-invocation failures use the BSD
  `sysexits.h` range: `64` usage, `65` too-new stored data or an ingested
  document that is not a feed, `69` store unavailable, `70` internal, `74` an
  unreadable input document, `78` configuration.
- `feedwatch schema` emits a machine-readable description of every command (its
  arguments, flags, exit codes, and an output JSON Schema) so an agent can
  discover the full contract without guessing.

See [docs/usage.md](docs/usage.md) for the complete command and flag reference,
exit codes, environment variables, and the cron and systemd scheduling recipes.

## Documentation

- [docs/usage.md](docs/usage.md) - command reference, global flags, exit codes,
  environment variables, and scheduling recipes.
- [docs/library.md](docs/library.md) - embedding feedwatch as a Go library: the
  public packages, the use-case table, the error model, and the daemon.
- [docs/cli-design.md](docs/cli-design.md) - the design rationale and the
  agent-first principles behind the tool.

## Authors

**Andre Silva** - [@andreswebs](https://github.com/andreswebs)

## License

This project is licensed under the [GPL-3.0-or-later](LICENSE).
