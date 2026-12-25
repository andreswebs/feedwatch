---
id: fee-tdf9
status: closed
deps: [fee-y4p5, fee-t1ek, fee-o5ua, fee-qrsb, fee-balv, fee-xhf5, fee-9ayl, fee-fm92, fee-dxzx, fee-29lh, fee-2zq2]
links: []
created: 2026-12-24T21:43:15Z
type: task
priority: 2
assignee: Andre Silva
parent: fee-0jfd
tags: [test, improvements, implementation]
---
# acceptance scenarios and scope tests for the 004 improvements

Turn the five end-to-end scenarios of the requirements into in-process golden-harness scenarios against httptest servers, and add the scope tests that pin what this release must not do.

## Design

Part of epic `fee-0jfd`. This is the integration ticket: it adds no
production behavior and exists to prove the features work together through
the command boundary. It depends on every ticket that completes a
user-visible behavior: `fee-y4p5` (rate-limit headers), `fee-t1ek` and
`fee-o5ua` (repeatable flag values), `fee-qrsb` (header flags), `fee-balv` (user agent), `fee-xhf5` (`poll` envelope), `fee-9ayl`
(`check`), `fee-fm92` (`list`), `fee-dxzx` (local feed selection), `fee-29lh`
(`ingest` command), and `fee-2zq2` (OPML).

Spec: the "Acceptance Tests" section of
[docs/specs/004-improvements/requirements.md](docs/specs/004-improvements/requirements.md),
and "Integration testing" in
[docs/specs/004-improvements/technical-design.md](docs/specs/004-improvements/technical-design.md).
Scope requirements 10.1 to 10.10.

If a scenario fails because of a defect in an earlier ticket's code, fix it
here when the fix is small and say so in the close note; otherwise reopen
that ticket.

## Evidence (verified 2026-12-24)

- Per [docs/adr/0006-cli-testing.md](docs/adr/0006-cli-testing.md), every
  stream-contract scenario lives in the in-process golden harness in
  `internal/command` (`golden_scenarios_test.go`, goldens under
  `internal/command/testdata/<scenario>/`), which drives `Run(args, deps)`
  with buffer streams. The exec-based suite in `internal/e2e` is reserved for
  signal handling and carries no goldens. **Do not add these scenarios to
  `internal/e2e`.**
- `command.Deps` has a `Clock` seam, so a scenario can advance time between
  invocations.
- `TestGoldenAutoDisableWarns` and `TestGoldenLifecycle` are the closest
  models: several invocations against one store, asserting on stdout, stderr,
  and the exit code.

## Scenarios

Each is one test over real `httptest` servers and a temporary SQLite file.
Use goldens where the output is deterministic; where it holds ports or
timestamps the harness does not already normalize, assert structurally on the
decoded envelope instead.

### 1. Throttled site with a non-standard reset header

Three feeds on site A. The server answers its first request with a feed and
every later request with 429, `X-RateLimit-Reset: 60`, and no `Retry-After`.
A fourth feed is on site B, which always succeeds. All four are due.

- One `poll` with the default 30 second timeout returns in well under 30
  seconds (use a small `--per-host-delay` to keep the test fast).
- Site A received exactly two requests.
- Envelope: `polled` 3, `succeeded` 2, `failed` 1, `deferred` 1. The failure
  has status 429, `retry_after` near 60, and a hint. The deferral has a
  `next_due` about 60 seconds ahead. Exit code 3.
- `list`: the refused feed is `active`, `failures` 0, `last_error` set.
- An immediate second `poll` sends nothing to site A and counts both of its
  unfinished feeds in `skipped`.
- Advance the clock past the due time and repeat the refusal for twelve
  consecutive due polls: the feed is still `active`, `list` shows
  `rate_limited` 12, and `feed_rate_limited` appears on stderr exactly once,
  on the tenth.

### 2. Budget exhausted on a successful response

Every response is a normal feed with `X-RateLimit-Remaining: 0` and
`X-RateLimit-Reset: 45`. Two feeds on that site are due. `poll` requests the
first, stores its items, and defers the second without requesting it:
`succeeded` 1, `failed` 0, `deferred` 1, exit code 0.

### 3. Host-scoped credential and redirect

Server A answers 401 unless the request carries
`Authorization: Bearer t0ken`, and redirects one path to server B.

- With `FEEDWATCH_HOST_HEADERS` set to `<A authority>=Authorization: Bearer
  t0ken`, `add` and `poll` succeed against A, and B records no
  `Authorization` header on the redirected request.
- Without the variable, the `poll` failure entry has status 401 and a hint
  naming `--host-header`.
- With `--log-level debug`, the string `t0ken` appears in neither stream.
- The SQLite file's bytes do not contain `t0ken` (8.13).
- The same header through `--header` exits 64.

### 4. Ingesting a document twice, and the OPML round trip

- A three-entry Atom document piped to
  `ingest https://example.org/source --create --alias source`: `fetched` 3,
  `new_items` 3; `list` shows `source` `local`.
- The same document again: `new_items` 0, `deduped` 3.
- `poll --force` sends no request for the local feed.
- `items --feed source` returns the three items.
- An HTML page piped to the same command exits 65 and the three items remain.
- `poll source <fetched feed>` exits 64 and sends no request at all.
- `export` writes a `feedwatch-local` outline with `feedwatchId` and no
  `xmlUrl`; importing that file into an empty store recreates the local feed
  with its alias and no items, and sends no request for it.

### 5. Values that contain commas

One `httptest` server serves a feed at `/a,b.xml` and records request
headers. Add it with `--alias one --tag ai,news`, and add a second feed with
`--alias two`.

1. `add` with `--header 'Accept-Language: en, pt'` before the command name:
   the server sees one `Accept-Language` header with value `en, pt`. The same
   with the flag after the command name (11.6, 11.7).
2. `items --feed` with the full URL containing the comma returns that feed's
   items (11.5).
3. `items --feed one,two` returns no items, while `--feed one --feed two`
   returns the items of both (11.2, 11.4).
4. `list --tag ai,news` and `list --tag ai --tag news` produce identical
   stdout (11.3). `list --tag ai,,news` exits 64 (11.8).
5. `schema items`: `separator` is `,` for `--tag` and `--fields` and absent
   for `--feed` (11.10).

## Scope tests

- `add file:///x`, `discover file:///x`, and an OPML outline with
  `xmlUrl="file:///x"` are each rejected (10.6).
- A forced `poll` right after a run that cooled a site down requests that
  site again (2.12, 10.8).
- After twelve 429 polls no feed is disabled (10.7), covered by scenario 1.
- The only `FEEDWATCH_` environment variables the binary reads are the
  pre-existing four plus the six added by this epic (10.10): assert on the
  `env` values collected from `schema` output.

Requirements 10.1 to 10.5 (no site-specific behavior, no authentication
flow, no proprietary API, no bridge, no credential storage) have no runtime
behavior to assert. They are checked by review at the epic gate `fee-0jfd`.

## Gotchas

- **Two `httptest` servers are one site.** Both listen on `127.0.0.1`, and
  the site key ignores the port, so they share a lane and a cooldown. For
  "site A" and "site B" use two different host names that both reach the
  loopback interface, for example `127.0.0.1` and `localhost`.
- Header scoping is the opposite: it matches the authority **with** its port,
  so scenario 3's entry must name server A's `host:port`.
- A redirect between loopback servers needs `--allow-private`.
- Twelve polls need twelve clock advances; never sleep. With a 60 second
  hint, advance by more than 60 seconds each round.
- `Deps.In` carries the piped document for `ingest`; no real pipe is needed.

## Acceptance Criteria

- Re-read the Acceptance Tests section of the requirements first; if it
  changed since 2026-12-24, the scenarios above follow the requirements, and
  the difference is recorded in a note.
- The five scenarios pass through `Run(args, deps)` in `internal/command`,
  with every numbered outcome above asserted.
- The scope tests pass.
- Nothing was added to `internal/e2e`.
- No test sleeps to wait out a rate limit or a schedule.
- `make build` is green.
- The close note lists any defect found in an earlier ticket's code and where
  it was fixed.
- Non-obvious decisions are appended to `docs/specs/learnings.md` under this
  ticket's heading.

## Notes

**2026-12-25T11:34:10Z**

Done in `internal/command/acceptance_test.go`: the five scenarios and the scope
tests, all through `Run`. Nothing was added to `internal/e2e`, no golden was
added, and nothing sleeps. The Acceptance Tests section still matches the ticket.

No defect was found in the code of the earlier tickets.

Differences from the ticket text:

- Every scenario asserts on decoded envelopes, since ports and due times vary.
- The local feed in scenario 4 is named after a live test server address instead
  of `https://example.org/source`, so that a request for it would be recorded.
- `items --feed <url with comma>` runs after a forced `poll`, since `add` stores no
  items.

Found on the way, older than this epic and not fixed: flags after a bare `-` are
silently ignored, so `import - --no-validate` still validates. See the learnings.
