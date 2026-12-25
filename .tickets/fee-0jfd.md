---
id: fee-0jfd
status: closed
deps: [fee-1y4n, fee-y4p5, fee-3mmh, fee-nkfh, fee-cd71, fee-qrsb, fee-balv, fee-w4yo, fee-ktbs, fee-4hr9, fee-xhf5, fee-9ayl, fee-fm92, fee-dxzx, fee-biyl, fee-29lh, fee-2zq2, fee-t1ek, fee-o5ua, fee-tdf9, fee-ep6c, fee-sqai, fee-p843, fee-d6ob, fee-h5f4, fee-vkex, fee-eauz, fee-0c00, fee-1plo]
links: []
created: 2026-12-24T21:42:50Z
type: epic
priority: 1
assignee: Andre Silva
tags: [feature, improvements]
---
# epic: rate-limit awareness, request headers, and local feed ingestion

Dependency gate for the 004 improvements: rate-limit recognition and per-site cooldowns, a non-penalizing lifecycle for throttled feeds, politeness settings on the command line, site grouping, an identifying default user agent, remediation hints, custom request headers, and local feed ingestion with an OPML round trip. Spec: docs/specs/004-improvements/requirements.md and technical-design.md.

## Design

This epic is a **dependency gate, not a code ticket**, in the pattern of
`fee-zs6b`. Its scope is delivered by its children; closing it requires
verifying they integrate, not writing new code.

Requirements (approved 2026-12-24):
[docs/specs/004-improvements/requirements.md](docs/specs/004-improvements/requirements.md).
Technical design:
[docs/specs/004-improvements/technical-design.md](docs/specs/004-improvements/technical-design.md).

## Feature summary

The work came out of investigating a large site that limits clients to one
request per minute, signals the limit without a `Retry-After` header, and
later withdrew its public feeds. Three gaps followed, none specific to that
site, and a fourth surfaced while designing the header flags:

- feedwatch recognizes one rate-limit signal and has no memory of a limit
  within a run, so it retries into a closed window, keeps requesting the site
  that just refused it, and finally disables healthy feeds for having been
  throttled;
- the politeness and lifecycle settings exist in the library configuration
  but not on the command line, and no request header can be set;
- a source with no feed over HTTP cannot be watched at all;
- every repeatable flag splits its value on commas, which breaks header
  values and makes a feed with a comma in its URL, alias, or identifier
  unselectable with `--feed`.

## Decisions already settled (do not relitigate)

- Every repeatable flag is declared a list flag (comma-separated values
  allowed: `--tag`, `--fields`, and `tag --add`, `--remove`, `--set`) or a
  verbatim flag (each occurrence is one whole value: `--feed`, `--header`,
  `--host-header`). `items --feed a,b` no longer selects two feeds; decided
  with the plan owner on 2026-12-24 (requirement 11).
- Rate-limit information travels on the existing fetch contract
  (`core.FetchResult.RateLimit`, `core.FeedError.RetryAfter`), so a
  caller-supplied `Fetcher` can take part.
- A cooldown is lane-local and lasts one invocation. Nothing about it is
  persisted beyond each affected feed's next-due time. `--force` overrides a
  schedule, never a cooldown.
- Sites are grouped by host with case, one leading `www.` label, and the port
  folded. Other subdomains stay separate.
- A 429 never increments the failure count and never disables a feed. A
  separate consecutive count is kept, shown as `rate_limited`, and warned
  about once at the failure threshold.
- Headers are applied in an `http.RoundTripper` wrapper, matched to the exact
  request authority. `Authorization`, `Cookie`, and `Proxy-Authorization` are
  rejected as global headers.
- Header values live in `core.Secret`, which never renders.
- A local feed is a `feeds` row with `source = 'local'`, identified by a
  caller-chosen absolute URI that is never requested. A feed's kind never
  changes after creation.
- Naming a local feed in `poll` or `check` is a usage error (exit 64).
- Local feeds are exported as `feedwatch-local` outlines with `feedwatchId`
  and no `xmlUrl`, and `import` recreates them.
- `ingest --base-url` is a fallback base, consulted after the item's and the
  document's own links (decided 2026-12-24).
- The flag schema gains an `env` field for every flag (decided 2026-12-24).
- Library breaks accepted before 1.0 and recorded in the changelog:
  `store.Store` gains two methods; `feedwatch.DefaultUserAgent` becomes a
  function.
- The store schema goes from 3 to 4. The output contract version
  (`feedwatch.SchemaVersion`) stays 1: every envelope change is additive.
- Acceptance scenarios run in the in-process golden harness, per
  [docs/adr/0006-cli-testing.md](docs/adr/0006-cli-testing.md); the exec suite
  stays reserved for signals.

- Settled with the plan owner on 2026-12-25, after the first round of
  implementation; the seven fixes ship in this release, before manual QA:
  - no automatic `Referer` on any redirect; a configured one is sent;
  - an argument a command does not use is a usage error (64) on every command;
  - `Accept-Encoding` is refused as a configured header;
  - an unusable environment value is a configuration error (78);
  - a 403 with no requests left and a wait is a rate-limit response, not retried
    within the run and with the rate-limit hint;
  - `site_cooldown` is raised only when feeds were deferred;
  - on import, a label equal to the entry's address yields no alias;
  - kept as built: non-ASCII header values are accepted, a final 429 reports
    only its own hint, and the two documented limits of `core.Secret`;
  - the release is v0.1.0.

## Policies for every child

- Each correctness property of the design is one `testing/quick` test with at
  least 100 iterations, tagged in its doc comment
  `**Feature: 004-improvements, Property N: <property text>**`. No new module
  dependency.
- No behavior may depend on the identity of a particular site or publisher.
- No header value may reach stdout, stderr, a log line, an error message,
  `schema` output, or the store.
- Goldens are regenerated with the harness's `-update` flag and the diff is
  reviewed, never accepted blind.
- Decisions made while implementing go into `docs/specs/learnings.md` under
  the ticket's heading and into the ticket's close note.

## Children

| Ticket     | Scope                                                           | Depends on                                    |
| ---------- | --------------------------------------------------------------- | --------------------------------------------- |
| `fee-1y4n` | `core`: rate-limit hint, remediation hint, `FeedError` fields   | none                                          |
| `fee-y4p5` | fetch: rate-limit headers and the retry decision                | `fee-1y4n`                                    |
| `fee-3mmh` | `core`: `HeaderSet` and `Secret`                                | none                                          |
| `fee-nkfh` | fetch: header transport, `Accept`, `Config.Headers`             | `fee-3mmh`                                    |
| `fee-cd71` | cmd: four settings flags, validation, `env` in the flag schema  | none                                          |
| `fee-t1ek` | cmd: verbatim flag type, declared value kinds, `--feed` whole   | none                                          |
| `fee-o5ua` | cmd: `separator` in the schema, help text, tree-wide guard      | `fee-t1ek`                                    |
| `fee-qrsb` | cmd: `--header` and `--host-header`                             | `fee-3mmh`, `fee-nkfh`, `fee-cd71`, both above |
| `fee-balv` | `DefaultUserAgent()` function                                   | none                                          |
| `fee-w4yo` | store: migration 0004, `RecordRateLimited`, `Defer`, `source`   | none                                          |
| `fee-ktbs` | poll: site key and lane runner                                  | `fee-1y4n`                                    |
| `fee-4hr9` | poll: rate-limited and deferred lifecycle                       | `fee-w4yo`, `fee-ktbs`                        |
| `fee-xhf5` | `poll` envelope: deferrals, hint, `retry_after`                 | `fee-4hr9`                                    |
| `fee-9ayl` | `check` on the lane runner                                      | `fee-ktbs`                                    |
| `fee-fm92` | `list`: `source` and `rate_limited`                             | `fee-w4yo`                                    |
| `fee-dxzx` | local feeds never fetched; `add` of a local feed                | `fee-w4yo`, `fee-xhf5`, `fee-9ayl`            |
| `fee-biyl` | `ingest` use case                                               | `fee-w4yo`, `fee-1y4n`                        |
| `fee-29lh` | `ingest` command                                                | `fee-biyl`                                    |
| `fee-2zq2` | OPML local outlines                                             | `fee-w4yo`                                    |
| `fee-tdf9` | acceptance scenarios and scope tests                            | every behavior-completing ticket              |
| `fee-ep6c` | docs, changelog, manual QA                                      | `fee-tdf9`                                    |
| `fee-p843` | fetch: no automatic `Referer` on a redirect                     | none                                          |
| `fee-d6ob` | cmd: refuse unexpected arguments                                | none                                          |
| `fee-h5f4` | cmd: unusable environment value exits 78                        | none                                          |
| `fee-vkex` | `core`: refuse `Accept-Encoding`                                | none                                          |
| `fee-eauz` | poll: 403 with a spent budget is a rate limit                   | none                                          |
| `fee-0c00` | poll: `site_cooldown` only when feeds were deferred             | none                                          |
| `fee-1plo` | import: an address is not an alias                              | none                                          |
| `fee-sqai` | **owner gate:** execute the manual QA plan                      | `fee-ep6c` and the seven fixes above          |

Tags group the children by who can do them. The 28 tickets tagged
`implementation` can be worked by an unattended agent from start to close;
`tk ready -T implementation` is that queue. The ticket tagged `gate`
needs the project owner, carries no `implementation` tag, and sits at the end of
the chain: nothing tagged `implementation` depends on it, so an unattended run
never waits on a person until all 28 are closed. A defect found at the gate
becomes a new `implementation` ticket that the gate depends on.

Entry points: `fee-1y4n`, `fee-3mmh`, `fee-cd71`, `fee-balv`, `fee-w4yo`, and
`fee-t1ek` are independent of one another and can be worked in any order or in
parallel. Every edge in the table names a real constraint (a type, a
function, or a file region the later ticket builds on); none is there for
ordering style. Tickets with no path between them may still touch the same
golden files (`help/root.stdout`, `schema/all.stdout`): regenerate, do not
merge by hand.

## Out of scope for this release

These stay as prose because nobody is scheduled to do them (requirements
10.1 to 10.10):

- any site-specific behavior, any site's authentication flow (OAuth token
  acquisition or refresh), any proprietary data API;
- bundling, launching, or managing a feed bridge or proxy;
- storing, encrypting, or managing credentials;
- `file://` or other non-HTTP URLs as fetched feeds;
- a rate-limit budget or cooldown persisted across invocations;
- proactive pacing against a declared quota;
- reading the combined `RateLimit` structured header.

## Closing procedure

No new code. On a binary from `make build`, against the fixture server:

```sh
DB="$(mktemp -d)/fw.db"
feedwatch --db "${DB}" migrate --status                  # store_schema_version 4, pending 0
feedwatch --db "${DB}" add "${FEED}"
feedwatch --db "${DB}" list                              # source "http", rate_limited 0
feedwatch --db "${DB}" --per-host-delay 2s --retry-attempts 1 poll --force
feedwatch --db "${DB}" --max-backoff 0s list             # exit 78
feedwatch --db "${DB}" --header 'Authorization: x' list  # exit 64
feedwatch --db "${DB}" ingest "${LOCAL_ID}" --create --alias local < "${DOCUMENT}"
feedwatch --db "${DB}" ingest local < "${DOCUMENT}"      # new_items 0
feedwatch --db "${DB}" poll local                        # exit 64
feedwatch --db "${DB}" export                            # a feedwatch-local outline
feedwatch --db "${DB}" schema ingest
```

Then:

- confirm a request's `User-Agent` reads `feedwatch/<version> (+<project
  URL>)`;
- confirm the owner gate `fee-sqai` is closed: the manual QA plan was executed
  and its report is clean.

## Acceptance Criteria

- Every child ticket is closed.
- `make build` is green (`fmt-check`, `vet`, `lint`, `test`, then compile).
- The smoke sequence above runs end to end on a native binary with the
  documented outcomes.
- Every one of the 139 acceptance criteria in the requirements is covered by
  a child ticket's tests or, for the documentation criteria (4.12, 6.5,
  8.14, 11.12), by `fee-ep6c`.
- All 16 correctness properties have a tagged property test.
- A store created before this epic migrates to schema 4 with every feed
  reporting `source` `http` and `rate_limited` 0, and a pre-migration binary
  exits 65 against it.
- `feedwatch.SchemaVersion` is still 1.
- `CHANGELOG.md` records both library breaks and the changed default user
  agent.

## Notes

**2026-12-25T19:51:11Z**

Closed at the owner's request on 2026-12-25. The owner removed the separate
sign-off gate as not needed, and its references here were removed with it.

The closing procedure was run on `v0.0.8-34-g6d983c3`, whose code is that commit:
`make build` is green; every command of the smoke sequence gave its documented
outcome; the `User-Agent` names the tool, its version, and the project; a store
made by `v0.0.8` migrated to schema 4 with `source` `http` and `rate_limited` 0,
and that release then refused it with exit 65. All children are closed, all 16
correctness properties have a tagged test, `SchemaVersion` is 1, and the changelog
records both library breaks and the new default user agent.
