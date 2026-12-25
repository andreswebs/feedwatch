# Test Plan: feedwatch Rate Limits, Headers, and Local Feeds

Manual testing plan for the 004 improvements, derived from
[requirements.md](requirements.md) and
[technical-design.md](technical-design.md). For the documented behavior behind
each case see [usage.md](../../usage.md) and [library.md](../../library.md).

This plan is additive to the full-surface plan at
[001-initial-implementation/manual-qa.md](../001-initial-implementation/manual-qa.md),
whose environment and capture conventions it reuses rather than restates. Run that
plan for the whole surface, and this one for the behavior added here.

## Executive Summary

- **Under test:** how `feedwatch` treats sites that throttle it, the settings and
  headers that change how it makes requests, the hints on refused feeds, comma
  handling in repeatable flags, local feeds and `ingest`, and the migration to
  store schema 4.
- **Objective:** confirm that a throttled site is left alone and its feeds are
  never disabled for it, that a credential reaches one host and no output, and that
  a document supplied by the caller is stored and deduplicated without any request.
- **Key risks:** a credential sent to the wrong host or printed in a log; a
  throttled site requested again within a run; a local feed requested; a backup
  that loses local feeds; a value split at a comma.
- **Test type:** manual, black-box, one-shot CLI invocations, asserting on
  stdout, stderr, exit codes, and the requests logged by the fixture server.

## Test Scope

**In Scope:**

- Rate-limit headers, cooldown, deferral, rescheduling, and the two rate-limit
  warnings.
- `--per-host-delay`, `--retry-attempts`, `--failure-threshold`, `--max-backoff`,
  `--header`, `--host-header`, and their environment variables.
- The default user agent, and hints for HTTP 401, 403, and 429.
- List flags and verbatim flags.
- `ingest`, local feeds in every other command, and their OPML form.
- The migration from store schema 3 to 4.

**Out of Scope:**

- Everything covered by the earlier plans and not changed here.
- Any particular publisher's real rate limits. The fixture server reproduces the
  signals.
- Requirements 10.1 to 10.5, which state what the release does not contain and are
  checked by review.

## Test Environment

As in the full-surface plan: a binary from `make build` aliased to `feedwatch`, a
fresh `FEEDWATCH_DB` per case, `jq`, and the fixture server from `make qa-server`
on `127.0.0.1:8099`. The cases also use:

```sh
export FIX=http://127.0.0.1:8099      # the first site
export ALT=http://localhost:8099      # the same server, as a second site
export FEEDWATCH_PER_HOST_DELAY=0s    # no pauses, unless a case sets one
```

Two loopback servers on different ports are **one** site to feedwatch, since the
port is ignored. That is why the second site uses another host name.

`add` sends a request, which spoils a case that counts them. This helper
subscribes without one, so every feed is due and the server has seen nothing:

```sh
subscribe() {
  {
    printf '<opml version="2.0"><body>'
    for url in "$@"; do
      printf '<outline type="rss" text="" xmlUrl="%s"/>' "$(printf '%s' "${url}" | sed 's/&/\&amp;/g')"
    done
    printf '</body></opml>'
  } | feedwatch import --no-validate -
}
```

### Fixture server routes added for this plan

| Route                                         | Behavior                                                                                               |
| --------------------------------------------- | ------------------------------------------------------------------------------------------------------ |
| `/throttled/<name>?reset=<n>&header=<h>`      | HTTP 429, with the wait in header `h` (default `X-RateLimit-Reset: 60`). An empty `h` sends no wait. Add `status=403` to answer with that status, and `remaining=0` to report a spent budget. |
| `/budget/<name>?remaining=<k>&reset=<n>`      | Serves the fixture, and reports the remaining requests (default 0) and when they reset (default 60).   |
| `/protected/<name>?header=<h>`                | HTTP 401 unless the request carries header `h` (default `Authorization`), then the fixture.            |

The server log shows every request with its headers. It prints the placeholder
credentials used here, so never point a real credential at it. A redirect to a
second host uses the existing `/redirect?to=<url>` route.

## Entry Criteria

- [ ] `make build` passes.
- [ ] `feedwatch migrate --status` reports `"store_schema_version":4`.
- [ ] The fixture server answers on both `${FIX}` and `${ALT}`.

## Exit Criteria

- [ ] All P0 and P1 cases executed, with every P0 case passing.
- [ ] No open defect in which a header value is printed, stored, or sent to a host
      it was not meant for.

## Risk Assessment

| Risk                                                    | Probability | Impact | Mitigation                                     |
| ------------------------------------------------------- | ----------- | ------ | ---------------------------------------------- |
| A credential reaches another host                       | L           | H      | TC-HEADERS-002, TC-HEADERS-003                 |
| A credential is printed or stored                       | L           | H      | TC-HEADERS-005                                 |
| A throttled site keeps receiving requests               | M           | H      | TC-RATELIMIT-001, TC-RATELIMIT-003             |
| A throttled feed is disabled                            | L           | H      | TC-RATELIMIT-005                               |
| A local feed's identifier is requested                  | L           | M      | TC-LOCAL-001, TC-OPML-LOCAL-002                |
| A backup loses local feeds without saying so            | L           | H      | TC-OPML-LOCAL-002                              |
| A comma splits a header value or a feed name            | M           | M      | TC-FLAGVALUES-001, TC-FLAGVALUES-002           |
| The migration loses or changes existing subscriptions   | L           | H      | TC-MIGRATE-001                                 |

## Test Deliverables

- This plan, an execution report, and a bug report for each failure.

---

## Test Cases

Unless a case says otherwise, its preconditions are a fresh `FEEDWATCH_DB`, the
fixture server, and the variables and helper above.

### Module: Rate Limits (RATELIMIT)

#### TC-RATELIMIT-001: A refusal cools the site and leaves other sites alone (P0)

- **Steps:**

  ```sh
  subscribe "${FIX}/feeds/rss20.xml" "${FIX}/throttled/a.xml" "${FIX}/throttled/b.xml" "${ALT}/feeds/atom.xml"
  feedwatch poll --fields title; echo "exit=$?"
  ```

- **Expected:** exit 3, within a second or two. `polled` 3, `succeeded` 2,
  `failed` 1, `deferred` 1. The failure is `throttled/a.xml` with `status` 429,
  `retry_after` near 60, and a `hint`. The deferral is `throttled/b.xml` with
  `next_due` about a minute ahead, in UTC. The server log shows no request for
  `throttled/b.xml`. stderr carries one `site_cooldown` warning for `127.0.0.1`
  with `deferred` 1 and `wait_seconds` 60.

#### TC-RATELIMIT-002: A refused feed waits for its time (P0)

- **Steps:**

  ```sh
  subscribe "${FIX}/throttled/a.xml" "${FIX}/throttled/b.xml"
  feedwatch poll; feedwatch poll; echo "exit=$?"
  ```

- **Expected:** the second poll exits 0 with `polled` 0 and `skipped` 2, and the
  server log gains no line for it.

#### TC-RATELIMIT-003: `--force` overrides the schedule, not the cooldown (P0)

- **Steps:**

  ```sh
  subscribe "${FIX}/throttled/a.xml" "${FIX}/throttled/b.xml"
  feedwatch poll
  feedwatch poll --force; echo "exit=$?"
  ```

- **Expected:** the forced poll requests `throttled/a.xml` again, since a cooldown
  ends with its run, and defers `throttled/b.xml` again. Exit 2.

#### TC-RATELIMIT-004: An exhausted budget cools the site without a failure (P0)

- **Steps:**

  ```sh
  subscribe "${FIX}/budget/rss20.xml?reset=45" "${FIX}/feeds/atom.xml"
  feedwatch poll --fields title; echo "exit=$?"
  ```

- **Expected:** exit 0; `succeeded` 1, `failed` 0, `deferred` 1. The items of the
  first feed are reported, the second feed is not requested, and `wait_seconds` in
  the warning is 45.

#### TC-RATELIMIT-005: Refusals never disable a feed, and warn once (P0)

- **Steps:**

  ```sh
  subscribe "${FIX}/throttled/a.xml"
  for i in $(seq 12); do feedwatch poll --force >/dev/null; done 2>warnings.jsonl
  grep -c feed_rate_limited warnings.jsonl
  feedwatch list
  ```

- **Expected:** the count is 1, and its `rate_limited` detail is 10. `list` shows
  the feed `active`, `failures` 0, `rate_limited` 12, and a `last_error`.

#### TC-RATELIMIT-006: Every wait header is read (P1)

- **Steps:**

  ```sh
  for header in Retry-After RateLimit-Reset X-RateLimit-Reset; do
    subscribe "${FIX}/throttled/a.xml?header=${header}" >/dev/null
    feedwatch poll "${FIX}/throttled/a.xml?header=${header}" | jq '.failures[0].retry_after'
  done
  ```

- **Expected:** 60 three times, and no `site_cooldown` warning, since no feed was
  deferred.

#### TC-RATELIMIT-007: A missing or malformed wait is treated as unknown (P1)

- **Steps:**

  ```sh
  subscribe "${FIX}/throttled/none.xml?header=" "${ALT}/throttled/bad.xml?reset=soon"
  feedwatch --retry-attempts 1 poll
  ```

- **Expected:** both feeds fail with 429 and are due one poll interval ahead
  (`retry_after` 3600).

#### TC-RATELIMIT-008: A wait that fits the timeout is waited out (P1)

- **Steps:**

  ```sh
  subscribe "${FIX}/throttled/short.xml?reset=1"
  time feedwatch --retry-attempts 2 poll
  time feedwatch --timeout 900ms --retry-attempts 2 poll --force
  ```

- **Expected:** the first poll takes about a second and logs two requests. The
  second returns at once and logs one, because the wait outlasts the timeout. Both
  report the 429.

#### TC-RATELIMIT-009: The scheduled wait has a ceiling (P2)

- **Steps:**

  ```sh
  subscribe "${FIX}/throttled/long.xml?reset=86400"
  feedwatch --max-backoff 10m poll
  ```

- **Expected:** `retry_after` is 600.

#### TC-RATELIMIT-010: `check` defers too, and changes nothing (P1)

- **Steps:**

  ```sh
  subscribe "${FIX}/throttled/a.xml" "${FIX}/throttled/b.xml"
  feedwatch check; echo "exit=$?"
  feedwatch list
  ```

- **Expected:** exit 2; `checked` 1, `failed` 1, `deferred` 1, and the deferral has
  only a `feed_url`. `list` shows `rate_limited` 0 and no `last_error` for both
  feeds.

#### TC-RATELIMIT-011: A 403 is a rate limit only with a spent budget (P1)

- **Steps:**

  ```sh
  subscribe "${FIX}/throttled/a.xml?status=403&remaining=0" "${FIX}/throttled/z.xml"
  feedwatch poll | jq -c '[.failed, .deferred, (.failures[0] | .status, .retry_after, .hint)]'
  subscribe "${ALT}/throttled/b.xml?status=403&header=Retry-After"
  feedwatch poll | jq -c '[.failed, .deferred, (.failures[0] | .status, .retry_after, .hint)]'
  feedwatch list | jq -c '.feeds[] | [.url, .failures, .rate_limited]'
  ```

- **Expected:** the first poll reports 1 failed and 1 deferred, with status 403,
  `retry_after` 60, and the rate-limit hint. The second reports 1 failed and 0
  deferred, with status 403, a `null` `retry_after`, and the hint naming
  `--user-agent`: a wait alone is not enough. `list` shows `failures` 0 and
  `rate_limited` 1 for `a.xml`, and 1 and 0 for `b.xml`. The log shows one request
  for each of those two, and none for `z.xml`.

### Module: Settings (SETTINGS)

#### TC-SETTINGS-001: Flag beats environment beats default (P0)

- **Steps:**

  ```sh
  subscribe "${FIX}/flaky/rss20.xml?n=99"
  feedwatch --retry-attempts 1 poll >/dev/null
  FEEDWATCH_RETRY_ATTEMPTS=2 feedwatch poll --force >/dev/null
  FEEDWATCH_RETRY_ATTEMPTS=2 feedwatch --retry-attempts 1 poll --force >/dev/null
  ```

- **Expected:** the server log shows 1, then 2, then 1 requests.

#### TC-SETTINGS-002: Out-of-range settings exit 78 before any request (P0)

- **Steps:**

  ```sh
  subscribe "${FIX}/feeds/rss20.xml"
  feedwatch --per-host-delay=-1s poll; echo "exit=$?"
  feedwatch --retry-attempts 0 poll; echo "exit=$?"
  feedwatch --failure-threshold=-1 poll; echo "exit=$?"
  feedwatch --max-backoff 0s poll; echo "exit=$?"
  ```

- **Expected:** exit 78 four times with `config_error`, and no request logged.

#### TC-SETTINGS-003: The failure threshold is configurable (P1)

- **Steps:**

  ```sh
  subscribe "${FIX}/status/404"
  feedwatch --failure-threshold 0 poll --force >/dev/null
  feedwatch --failure-threshold 2 poll --force >/dev/null
  feedwatch list
  ```

- **Expected:** the second poll warns `feed_auto_disabled`, and `list` shows the
  feed `disabled` with `failures` 2.

#### TC-SETTINGS-004: The contract lists the settings (P1)

- **Steps:**

  ```sh
  feedwatch schema | jq -c '.global_flags[] | select(.env) | [.name, .env[0], .default]'
  ```

- **Expected:** ten lines, including the four settings with the defaults `1s`,
  `3`, `10`, and `24h0m0s`, and the two header flags.

#### TC-SETTINGS-005: An unreadable variable is named (P1)

- **Steps:**

  ```sh
  FEEDWATCH_RETRY_ATTEMPTS=abc feedwatch list; echo "exit=$?"
  FEEDWATCH_FORMAT=yaml feedwatch list; echo "exit=$?"
  feedwatch --retry-attempts abc list; echo "exit=$?"
  FEEDWATCH_RETRY_ATTEMPTS=abc feedwatch --retry-attempts 1 list; echo "exit=$?"
  ```

- **Expected:** the first two exit 78 with a `config_error` naming the variable.
  The flag exits 64. The last exits 0, because the flag replaces the variable.

### Module: Sites (SITE)

#### TC-SITE-001: Spellings of one host share a site (P1)

- **Steps:** poll three feeds of one site, where the port and the letter case
  differ, with a delay between requests. No server listens on port 8098.

  ```sh
  subscribe "http://localhost:8099/feeds/rss20.xml" "http://LOCALHOST:8099/feeds/atom.xml" "http://localhost:8098/feed.xml"
  time feedwatch --per-host-delay 2s --retry-attempts 1 poll --fields title >/dev/null
  ```

- **Expected:** the poll takes about 4 seconds: two delays between three requests.

#### TC-SITE-002: Different sites do not wait for each other (P1)

- **Steps:**

  ```sh
  subscribe "${FIX}/feeds/rss20.xml" "${ALT}/feeds/rss20.xml"
  time feedwatch --per-host-delay 5s poll --fields title >/dev/null
  ```

- **Expected:** the poll finishes in well under 5 seconds.

### Module: Request Headers (HEADERS)

#### TC-HEADERS-001: A host-scoped credential unlocks a feed (P0)

- **Steps:**

  ```sh
  feedwatch add "${FIX}/protected/rss20.xml"; echo "exit=$?"
  export FEEDWATCH_HOST_HEADERS='127.0.0.1:8099=Authorization: Bearer qa-placeholder'
  feedwatch add "${FIX}/protected/rss20.xml"; echo "exit=$?"
  feedwatch poll --fields title
  unset FEEDWATCH_HOST_HEADERS
  ```

- **Expected:** the first `add` exits 64 with a hint naming `--host-header`. The
  second exits 0, and the poll succeeds.

#### TC-HEADERS-002: The host must match exactly (P0)

- **Steps:**

  ```sh
  subscribe "${FIX}/protected/rss20.xml"
  feedwatch --host-header '127.0.0.1=Authorization: Bearer qa-placeholder' poll; echo "exit=$?"
  feedwatch --host-header 'localhost:8099=Authorization: Bearer qa-placeholder' poll --force; echo "exit=$?"
  ```

- **Expected:** both exit 2 with status 401. The log shows no `Authorization`
  header: the first entry lacks the port, and the second names another host.

#### TC-HEADERS-003: A redirect does not carry the credential along (P0)

- **Steps:**

  ```sh
  subscribe "${FIX}/redirect?to=${ALT}/feeds/rss20.xml"
  feedwatch --allow-private --header 'X-Everyone: yes' \
    --host-header '127.0.0.1:8099=Authorization: Bearer qa-placeholder' poll --fields title
  ```

- **Expected:** the poll succeeds. In the log the request for `/redirect` has both
  headers. The one for `/feeds/rss20.xml` has `X-Everyone` only: no credential, and
  no `Referer` with the address it came from.

#### TC-HEADERS-004: Refused entries exit 64 before any request (P0)

- **Steps:**

  ```sh
  subscribe "${FIX}/feeds/rss20.xml"
  for entry in 'Authorization: qa-placeholder' 'Cookie: qa-placeholder' 'Host: qa-placeholder' \
    'If-None-Match: qa-placeholder' 'Accept-Encoding: qa-placeholder' 'no colon' ': qa-placeholder'; do
    feedwatch --header "${entry}" poll; echo "exit=$?"
  done
  FEEDWATCH_HOST_HEADERS='qa-placeholder' feedwatch poll; echo "exit=$?"
  ```

- **Expected:** exit 64 every time, with no request logged and no
  `qa-placeholder` in any message. The first two messages name `--host-header`.

#### TC-HEADERS-005: Header values are never printed or stored (P0)

- **Steps:**

  ```sh
  export FEEDWATCH_HEADERS='X-Token: qa-placeholder'
  export FEEDWATCH_HOST_HEADERS='127.0.0.1:8099=Authorization: Bearer qa-placeholder'
  {
    feedwatch --log-level debug add "${FIX}/protected/rss20.xml"
    feedwatch --log-level debug poll --force
    feedwatch --log-level debug check
    feedwatch --help
    feedwatch schema
  } >all.txt 2>&1
  unset FEEDWATCH_HEADERS FEEDWATCH_HOST_HEADERS
  grep -c qa-placeholder all.txt
  grep -c qa-placeholder "${FEEDWATCH_DB}"
  ```

- **Expected:** both counts are 0, and the poll in `all.txt` succeeded, so the
  credential was in use.

#### TC-HEADERS-006: Precedence between sources and scopes (P1)

- **Steps:**

  ```sh
  subscribe "${FIX}/feeds/rss20.xml"
  export FEEDWATCH_HEADERS='X-One: environment
  X-Two: environment'
  feedwatch --header 'X-One: flag' --host-header '127.0.0.1:8099=X-Two: host' poll >/dev/null
  unset FEEDWATCH_HEADERS
  ```

- **Expected:** the logged request has `X-One: flag` and `X-Two: host`.

### Module: Values with Commas (FLAGVALUES)

#### TC-FLAGVALUES-001: A header value keeps its comma (P0)

- **Steps:**

  ```sh
  subscribe "${FIX}/feeds/rss20.xml"
  feedwatch --header 'Accept-Language: en, pt' poll >/dev/null
  feedwatch poll --force --header 'Accept-Language: en, pt' >/dev/null
  ```

- **Expected:** both logged requests carry one `Accept-Language` header with the
  value `en, pt`.

#### TC-FLAGVALUES-002: `items --feed` takes each value whole (P0)

- **Steps:**

  ```sh
  feedwatch add "${FIX}/feeds/rss20.xml?name=a,b" --alias one
  feedwatch add "${FIX}/feeds/atom.xml" --alias two
  feedwatch poll >/dev/null
  feedwatch items --feed "${FIX}/feeds/rss20.xml?name=a,b" --fields title | jq '.items | length'
  feedwatch items --feed one,two --fields title | jq '.items | length'
  feedwatch items --feed one --feed two --fields title | jq '.items | length'
  ```

- **Expected:** 3, 0, and 5.

#### TC-FLAGVALUES-003: List flags accept both spellings (P1)

- **Steps:**

  ```sh
  feedwatch add "${FIX}/feeds/rss20.xml" --tag ai,news
  diff <(feedwatch list --tag ai,news) <(feedwatch list --tag ai --tag news) && echo same
  feedwatch list --tag ai,,news; echo "exit=$?"
  feedwatch items --fields 'title, link'; echo "exit=$?"
  ```

- **Expected:** `same`, then exit 64 twice.

#### TC-FLAGVALUES-004: The contract says which flags split (P1)

- **Steps:**

  ```sh
  feedwatch schema items | jq -c '.flags[] | select(.type == "stringSlice") | [.name, .separator]'
  ```

- **Expected:** `["--feed",null]`, `["--tag",","]`, and `["--fields",","]`.

### Module: Unexpected Arguments (ARGS)

#### TC-ARGS-001: An argument a command does not use is refused (P0)

- **Steps:**

  ```sh
  feedwatch list stray; echo "exit=$?"
  feedwatch export stray; echo "exit=$?"
  feedwatch migrate stray; echo "exit=$?"
  feedwatch schema list stray; echo "exit=$?"
  feedwatch completion bash stray; echo "exit=$?"
  feedwatch help list stray; echo "exit=$?"
  ls "${FEEDWATCH_DB}"
  ```

- **Expected:** six usage errors naming `stray`, each with exit 64, and no store
  file: nothing was opened.

#### TC-ARGS-002: Flags go before the `-` for standard input (P0)

- **Steps:**

  ```sh
  OPML="<opml version=\"2.0\"><body><outline type=\"rss\" text=\"a\" xmlUrl=\"${FIX}/feeds/rss20.xml\"/></body></opml>"
  printf '%s' "${OPML}" | feedwatch import - --no-validate; echo "exit=$?"
  printf '%s' "${OPML}" | feedwatch import --no-validate -; echo "exit=$?"
  ```

- **Expected:** the first exits 64 with a message that shows `import
  --no-validate -`. The second exits 0 with `"added":1`. The log shows no request.

### Module: Hints (HINT)

#### TC-HINT-001: Refused feeds say what to change (P1)

- **Steps:**

  ```sh
  subscribe "${FIX}/status/401" "${FIX}/status/403" "${FIX}/status/404" "${FIX}/status/429"
  feedwatch --retry-attempts 1 poll | jq -c '.failures[] | [.status, .hint]'
  ```

- **Expected:** 401 names `--host-header`; 403 names `--user-agent` and
  `--host-header`; 404 has no hint; 429 names `--per-host-delay` and the time the
  feed is next due.

### Module: User Agent (UA)

#### TC-UA-001: The default identifies the tool (P1)

- **Steps:**

  ```sh
  subscribe "${FIX}/feeds/rss20.xml"
  feedwatch poll >/dev/null
  feedwatch --user-agent 'qa agent/1.0' poll --force >/dev/null
  feedwatch --version | jq -r .version
  ```

- **Expected:** the first logged `User-Agent` is
  `feedwatch/<version> (+https://github.com/andreswebs/feedwatch)` with the version
  printed last. The second is `qa agent/1.0`. Both requests have an `Accept` header
  that lists feed media types.

### Module: Ingest (INGEST)

#### TC-INGEST-001: A document is stored once (P0)

- **Steps:**

  ```sh
  curl --silent "${FIX}/feeds/atom.xml" >atom.xml
  feedwatch ingest https://example.org/source --create --alias source --tag news --fields title <atom.xml
  feedwatch ingest source --fields title --file atom.xml
  feedwatch items --feed source --fields title
  ```

- **Expected:** the first run reports `created` true, `fetched` 2, `new_items` 2;
  the second `created` false, `new_items` 0, `deduped` 2. `items` returns both
  items.

#### TC-INGEST-002: Each failure has its exit code and stores nothing (P0)

- **Steps:**

  ```sh
  curl --silent "${FIX}/feeds/atom.xml" >atom.xml
  curl --silent "${FIX}/feeds/autodiscovery.html" >page.html
  feedwatch add "${FIX}/feeds/rss20.xml" --alias fetched >/dev/null
  feedwatch ingest urn:example:new --file atom.xml; echo "exit=$?"
  feedwatch ingest 'not a uri' --create --file atom.xml; echo "exit=$?"
  feedwatch ingest fetched --file atom.xml; echo "exit=$?"
  feedwatch ingest urn:example:new --create </dev/null; echo "exit=$?"
  feedwatch ingest urn:example:new --create --file page.html; echo "exit=$?"
  feedwatch ingest urn:example:new --create --file absent.xml; echo "exit=$?"
  feedwatch list | jq '.feeds | length'
  ```

- **Expected:** exit 64 four times, then 65, then 74. The first hint names
  `--create`. `list` holds one feed, so nothing was created. In a terminal, running
  `feedwatch ingest urn:example:new --create` with no redirection also exits 64 at
  once instead of waiting.

#### TC-INGEST-003: Every format is accepted (P1)

- **Steps:**

  ```sh
  for name in rss20.xml rss10.xml rss091.xml atom.xml jsonfeed.json latin1.xml utf16le-bom.xml; do
    curl --silent "${FIX}/feeds/${name}" | feedwatch ingest "urn:example:${name}" --create --fields title | jq -c '[.feed_url, .new_items]'
  done
  ```

- **Expected:** at least one new item for every format.

### Module: Local Feeds in Other Commands (LOCAL)

#### TC-LOCAL-001: A local feed is never requested (P0)

- **Preconditions:** the local feed is named after an address the fixture server
  would answer, so a request for it would be logged.
- **Steps:**

  ```sh
  curl --silent "${FIX}/feeds/atom.xml" | feedwatch ingest "${FIX}/feeds/ttl.xml" --create --alias source >/dev/null
  subscribe "${FIX}/feeds/rss20.xml"
  feedwatch poll --force --fields title | jq -c '[.polled, .skipped, .deferred]'
  feedwatch check | jq .checked
  feedwatch poll source "${FIX}/feeds/rss20.xml"; echo "exit=$?"
  feedwatch check source; echo "exit=$?"
  ```

- **Expected:** `[1,0,0]`, then 1, then exit 64 twice with a hint naming
  `feedwatch ingest`. The log has no request for `/feeds/ttl.xml`, and none at all
  for the last two commands.

#### TC-LOCAL-002: `add` leaves a local feed as it is (P1)

- **Steps:**

  ```sh
  curl --silent "${FIX}/feeds/atom.xml" | feedwatch ingest "${FIX}/feeds/ttl.xml" --create >/dev/null
  feedwatch add "${FIX}/feeds/ttl.xml"; echo "exit=$?"
  feedwatch list | jq -r '.feeds[0].source'
  ```

- **Expected:** exit 0 with `created` false and a `feed_is_local` warning, then
  `local`. The log has no request for `/feeds/ttl.xml`.

#### TC-LOCAL-003: Other commands treat it like any feed (P1)

- **Steps:**

  ```sh
  curl --silent "${FIX}/feeds/atom.xml" | feedwatch ingest urn:example:s --create --alias source >/dev/null
  feedwatch tag source --add notes
  feedwatch disable source
  feedwatch enable source
  feedwatch prune --tag notes --max-items 1
  feedwatch rm source
  feedwatch list
  ```

- **Expected:** every command exits 0; `prune` reports 1, and `list` ends empty.

### Module: Local Feeds in OPML (OPML-LOCAL)

#### TC-OPML-LOCAL-001: The outline has no address (P0)

- **Steps:**

  ```sh
  curl --silent "${FIX}/feeds/atom.xml" | feedwatch ingest urn:example:s --create --alias source --tag news >/dev/null
  feedwatch export
  ```

- **Expected:** one outline of type `feedwatch-local` with
  `feedwatchId="urn:example:s"` and `category="news"`, and no `xmlUrl`.

#### TC-OPML-LOCAL-002: A backup restores both kinds of feed (P0)

- **Steps:**

  ```sh
  curl --silent "${FIX}/feeds/atom.xml" | feedwatch ingest "${FIX}/feeds/ttl.xml" --create --alias source --tag news >/dev/null
  feedwatch add "${FIX}/feeds/rss20.xml" --alias fetched --tag ai >/dev/null
  feedwatch add "${FIX}/feeds/atom.xml" >/dev/null
  feedwatch export -o backup.opml
  feedwatch --db "${FEEDWATCH_DB}.second" import backup.opml
  feedwatch --db "${FEEDWATCH_DB}.second" list | jq -c '.feeds[] | [.alias, .source, .tags]'
  feedwatch --db "${FEEDWATCH_DB}.second" items | jq '.items | length'
  feedwatch --db "${FEEDWATCH_DB}.second" import backup.opml
  ```

- **Expected:** `added` 3; `fetched` is `http` with `["ai"]`, `source` is `local`
  with `["news"]`, and the third feed has a `null` alias, not its address; 0 items;
  then `skipped` 3. The log has no request for
  `/feeds/ttl.xml`.

#### TC-OPML-LOCAL-003: Unusable entries fail one by one (P1)

- **Steps:**

  ```sh
  feedwatch add "${FIX}/feeds/rss20.xml" >/dev/null
  printf '<opml version="2.0"><body>
  <outline type="feedwatch-local" text="taken" feedwatchId="%s/feeds/rss20.xml"/>
  <outline type="feedwatch-local" text="bad" feedwatchId="not a uri"/>
  <outline type="feedwatch-local" text="missing"/>
  <outline type="rss" text="file" xmlUrl="file:///x"/>
  <outline type="feedwatch-local" text="good" feedwatchId="urn:example:good"/>
  </body></opml>' "${FIX}" | feedwatch import -; echo "exit=$?"
  ```

- **Expected:** exit 0; `added` 1, and four `failed` entries, each with a reason.
  The fetched feed is unchanged.

### Module: Migration (MIGRATE)

#### TC-MIGRATE-001: An existing store keeps its feeds (P0)

- **Preconditions:** `feedwatch_old`, a binary built from release `v0.0.8`, whose
  store schema is 3.
- **Steps:**

  ```sh
  feedwatch_old add "${FIX}/feeds/rss20.xml" --alias qarss --tag ai
  feedwatch_old poll >/dev/null
  feedwatch_old migrate --status
  feedwatch list
  feedwatch migrate --status
  feedwatch items | jq '.items | length'
  feedwatch_old list; echo "exit=$?"
  ```

- **Expected:** the old binary reports schema 3. `list` applies the migration and
  shows the feed with its alias and tag, `source` `http`, and `rate_limited` 0. The
  schema is then 4 with nothing pending, and all 3 items remain. The old binary now
  refuses the store with exit 65. Every envelope still opens with
  `"schema_version":1`.

---

## Traceability Matrix

| Requirement                                   | Test Cases                                                                 |
| --------------------------------------------- | -------------------------------------------------------------------------- |
| 1.1 to 1.5 wait headers                       | TC-RATELIMIT-006, TC-RATELIMIT-007                                         |
| 1.6 exhausted budget                          | TC-RATELIMIT-004                                                           |
| 1.7 to 1.9 waiting within a run               | TC-RATELIMIT-007, TC-RATELIMIT-008                                         |
| 1.10 a 403 with a spent budget                | TC-RATELIMIT-011                                                           |
| 2.1 to 2.9 cooldown and deferral              | TC-RATELIMIT-001, TC-RATELIMIT-004                                         |
| 2.10 `check`                                  | TC-RATELIMIT-010                                                           |
| 2.11, 2.12 forced polls                       | TC-RATELIMIT-003                                                           |
| 3.1 to 3.3, 3.12, 3.14 lifecycle              | TC-RATELIMIT-005                                                           |
| 3.4, 3.5, 3.7, 3.9 to 3.11 schedule           | TC-RATELIMIT-001, TC-RATELIMIT-002, TC-RATELIMIT-007                       |
| 3.6 ceiling                                   | TC-RATELIMIT-009                                                           |
| 4.1 to 4.11 settings                          | TC-SETTINGS-001 to TC-SETTINGS-004, TC-RATELIMIT-009, TC-SITE-001          |
| 4.13 unreadable variables                     | TC-SETTINGS-005                                                            |
| 5.1 to 5.6 sites                              | TC-SITE-001, TC-SITE-002, TC-RATELIMIT-001                                 |
| 6.1 to 6.3 user agent                         | TC-UA-001                                                                  |
| 7.1 to 7.7 hints                              | TC-HINT-001, TC-HEADERS-001                                                |
| 8.1 to 8.8 header scope and precedence        | TC-HEADERS-001, TC-HEADERS-002, TC-HEADERS-003, TC-HEADERS-006             |
| 8.9, 8.10 refused entries                     | TC-HEADERS-004                                                             |
| 8.16 no `Referer` on a redirect               | TC-HEADERS-003                                                             |
| 8.12, 8.13 secrecy                            | TC-HEADERS-004, TC-HEADERS-005                                             |
| 9.1 to 9.8, 9.15 to 9.20 `ingest`             | TC-INGEST-001, TC-INGEST-002, TC-INGEST-003                                |
| 9.9 to 9.14 local feeds elsewhere             | TC-LOCAL-001, TC-LOCAL-002, TC-LOCAL-003                                   |
| 9.24 to 9.28, 10.6 OPML                       | TC-OPML-LOCAL-001, TC-OPML-LOCAL-002, TC-OPML-LOCAL-003                    |
| 10.7, 10.8 no disabling, no carried cooldown  | TC-RATELIMIT-003, TC-RATELIMIT-005                                         |
| 11.1 to 11.10 repeatable flags                | TC-FLAGVALUES-001 to TC-FLAGVALUES-004                                     |
| 12.1, 12.2 unexpected arguments               | TC-ARGS-001, TC-ARGS-002                                                   |

These criteria have no manual case, because automated tests or a reading of the
document cover them better: 2.4 under load, 3.8, 3.13, 3.15, 8.11, 9.21 to 9.23, 11.13, and
12.3 (automated tests); 4.12, 6.4, 6.5, 8.14, 8.15, 11.11, 11.12, and 11.14 (the user and
library guides); 10.1 to 10.5, 10.9, and 10.10 (review).

## Execution Report Template

Record one row per executed case.

| Test Case        | Result (Pass/Fail/Blocked) | Exit Code | Defect ID | Notes |
| ---------------- | -------------------------- | --------- | --------- | ----- |
| TC-RATELIMIT-001 |                            |           |           |       |
