# feedwatch Improvements - Requirements

## Introduction

This document specifies a set of refinements to how feedwatch behaves toward
hosts that throttle, reject, or require credentials from automated clients, and
adds a way to record feed content that feedwatch cannot fetch itself. The gaps
were found while investigating a large site that rate limits clients to one
request per minute, signals the limit without a `Retry-After` header, and later
withdrew its public feeds altogether.

Three problems follow from that investigation. First, feedwatch recognizes only
one rate-limit signal and has no memory of a limit within a run, so it retries
into a closed window, keeps requesting other feeds from the site that just
refused it, and eventually disables healthy feeds for having been throttled.
Second, the settings that govern politeness and the failure lifecycle exist in
the library configuration but cannot be set from the command line, and
feedwatch cannot send the request headers an authenticated feed needs. Third, a
source that no longer publishes a feed over HTTP cannot be watched at all, even
when the caller can produce an equivalent feed document by other means.

A fourth problem surfaced while designing the header settings. The command
line splits the value of every repeatable flag on commas, which suits flags
whose values can never contain one, such as tags and field names, and silently
breaks the rest: a request header value with a comma becomes two malformed
headers, and a feed whose URL, alias, or identifier contains a comma cannot be
selected with `--feed` at all. Nothing in the interface says which flags
split.

These requirements extend the baseline defined in
[../001-initial-implementation/requirements.md](../001-initial-implementation/requirements.md)
as amended by [../002-beta/requirements.md](../002-beta/requirements.md), and
preserve the agent-first principles of both: structured output, meaningful exit
codes, deterministic and idempotent behavior, schema discoverability, and a
clean separation of results on stdout from diagnostics on stderr. Where a
requirement here changes a behavior defined earlier, that change is called out,
and the compatibility impact is summarized in
[Appendix A](#appendix-a-compatibility-notes). No requirement here is specific
to any one site.

This document describes the observable behavior and constraints of the tool. It
does not prescribe internal implementation beyond constraints that are
themselves requirements. Concrete field, flag, and environment variable names
are stated where they form part of the observable contract.

## Glossary

- **Rate-limit response**: an HTTP 429 response to a feed request, or an HTTP
  403 response that declares that no requests remain in the current window and
  carries a rate-limit hint. An HTTP 403 response without both is an ordinary
  refusal.
- **Rate-limit hint**: a wait duration that a response declares through one of
  the recognized headers listed in Requirement 1.
- **Site**: the unit to which per-host politeness and cooldowns apply, as
  defined in Requirement 5.
- **Cooldown**: the period during which feedwatch sends no further requests to
  a site because that site declared a rate limit.
- **Deferred feed**: a feed that a poll selected but did not request because
  its site was in a cooldown.
- **Fetching command**: any command that requests a feed or page over HTTP:
  `add`, `poll`, `check`, `discover`, and `import`.
- **List flag**: a repeatable flag whose values can never contain a comma, so
  one occurrence may carry several values separated by commas.
- **Verbatim flag**: a repeatable flag for which each occurrence supplies
  exactly one value, taken whole, commas included.
- **Local feed**: a subscription whose content is supplied by the caller
  through `ingest` rather than fetched by feedwatch.

## Requirements

### 1. Rate-Limit Signal Recognition

Amends baseline Req 15 (Failure Handling and Feed Lifecycle).

**User Story**: As an operator, I want feedwatch to understand every common way
a server declares how long to wait, so that it stops retrying into a window the
server has already said is closed.

**Acceptance Criteria**:

1. The system shall recognize a rate-limit hint from the `Retry-After`,
   `RateLimit-Reset`, and `X-RateLimit-Reset` response headers, matching header
   names without regard to case.
2. WHEN a response carries more than one recognized header, the system shall use
   `Retry-After` in preference to `RateLimit-Reset`, and `RateLimit-Reset` in
   preference to `X-RateLimit-Reset`.
3. The system shall interpret a `Retry-After` value as either a number of
   seconds or an HTTP date.
4. The system shall interpret a `RateLimit-Reset` or `X-RateLimit-Reset` value
   as a number of seconds to wait, or as a Unix timestamp when the value is too
   large to be a plausible number of seconds.
5. IF a recognized header is malformed, zero, negative, or names a time in the
   past, THEN the system shall treat the response as carrying no rate-limit
   hint.
6. WHEN a successful response declares that no requests remain in the current
   window (`RateLimit-Remaining` or `X-RateLimit-Remaining` equal to zero) and
   carries a rate-limit hint, the system shall treat the site as rate limited
   for the duration of the hint without waiting for a rate-limit response.
7. WHEN an HTTP 429 response carries a rate-limit hint that fits within the
   remaining overall per-feed timeout, the system shall wait for the hinted
   duration before retrying within the same invocation.
8. IF an HTTP 429 response carries a rate-limit hint that exceeds the remaining
   overall per-feed timeout, THEN the system shall stop retrying that feed
   immediately and record the outcome without waiting.
9. WHEN an HTTP 429 response carries no rate-limit hint, the system shall retry
   it as it retries any other transient failure.
10. The system shall not retry an HTTP 403 response within the same invocation,
    whether or not it is a rate-limit response.

### 2. Per-Site Cooldown Within a Run

Amends baseline Req 11 (Concurrency and Politeness) and Beta Req 1 (Poll
Failure Visibility in the Result Envelope).

**User Story**: As an operator, I want a site that has just refused a request
for rate-limit reasons left alone for the rest of the run, so that one throttled
feed does not turn into a burst of doomed requests against the same site.

**Acceptance Criteria**:

1. WHEN a feed's fetch ends in a rate-limit response after in-call retries, the
   system shall place that feed's site in a cooldown for the remainder of the
   invocation.
2. WHEN a successful response triggers the no-requests-remaining condition of
   Requirement 1, the system shall place that feed's site in a cooldown for the
   remainder of the invocation.
3. WHILE a site is in a cooldown, the system shall not send requests for the
   remaining selected feeds of that site, and shall treat each of them as a
   deferred feed.
4. The system shall not let a cooldown on one site delay or cancel requests to
   any other site.
5. The system shall report in the `poll` result envelope a count of deferred
   feeds (`deferred`) and a `deferrals` list in which each entry identifies the
   feed by URL (`feed_url`) and carries the time at which it next becomes due
   (`next_due`).
6. The system shall present the `deferrals` list as an empty list, not as an
   absent or null field, when no feeds were deferred.
7. The system shall not count a deferred feed in `polled`, `succeeded`,
   `failed`, or `skipped`, and shall preserve the invariant that `polled` equals
   `succeeded` plus `failed`.
8. The system shall not let deferred feeds affect the `poll` exit code.
9. WHEN a cooldown defers at least one feed of a site, the system shall write
   one warning to stderr for that site, naming the site, the number of feeds
   deferred, and the cooldown duration when known. A cooldown that defers no
   feed raises no warning.
10. WHEN `check` validates multiple feeds, the system shall apply the same
    cooldown and report each feed it did not request as deferred rather than as
    failed.
11. The system shall apply the cooldown to named and forced polls as well as to
    due-only polls, such that `--force` overrides a feed's schedule but never a
    cooldown.
12. The system shall not carry a cooldown from one invocation into the next, such
    that a later forced poll requests the site again.

### 3. Rate-Limit Outcomes in the Failure Lifecycle

Amends baseline Req 15 (Failure Handling and Feed Lifecycle).

**User Story**: As an operator, I want a throttled feed rescheduled rather than
penalized, so that a healthy feed on a strict host is never disabled for having
been asked to slow down.

**Acceptance Criteria**:

1. WHEN a feed's fetch ends in a rate-limit response, the system shall record
   the feed's last error and the time it occurred.
2. WHEN a feed's fetch ends in a rate-limit response, the system shall leave the
   feed's persisted consecutive-failure count unchanged.
3. The system shall not disable a feed on account of a rate-limit response.
4. WHEN a feed's fetch ends in a rate-limit response that carries a rate-limit
   hint, the system shall schedule the feed's next poll for the end of the
   hinted wait.
5. WHEN a feed's fetch ends in a rate-limit response that carries no rate-limit
   hint, the system shall schedule the feed's next poll one poll interval ahead.
6. The system shall limit the wait scheduled from a rate-limit hint to the
   configured maximum failure backoff.
7. WHEN a feed is deferred, the system shall schedule its next poll for the end
   of the site's cooldown when the cooldown duration is known, and one poll
   interval ahead otherwise.
8. WHEN a feed is deferred, the system shall leave its failure count, last
   error, and status unchanged.
9. WHILE a feed is waiting out a scheduled rate-limit wait, the system shall
   skip it during due-only polls and count it in `skipped`.
10. The system shall continue to report a feed whose fetch ended in a rate-limit
    response as a failed feed in the `poll` result envelope and in the exit code,
    with category `http` and the HTTP status received, `429` or `403`.
11. The system shall include in a `failures` entry for a rate-limit response the
    number of seconds until the feed next becomes due (`retry_after`).
12. The system shall persist for each feed a count of consecutive rate-limit
    responses, separate from its failure count, and shall report it in `list` as
    `rate_limited`.
13. WHEN a feed is fetched successfully, the system shall reset its count of
    consecutive rate-limit responses to zero.
14. WHEN a feed's count of consecutive rate-limit responses reaches the
    configured failure threshold, the system shall emit a `feed_rate_limited`
    warning naming the feed and the count, once, on the response that reaches
    the threshold.
15. WHILE the failure threshold is zero, the system shall not emit the
    `feed_rate_limited` warning.

### 4. Politeness and Lifecycle Settings on the Command Line

Amends baseline Req 5 (Configuration), Req 11 (Concurrency and Politeness), and
Req 15 (Failure Handling and Feed Lifecycle).

**User Story**: As an operator, I want to tune the politeness delay, the retry
count, the auto-disable threshold, and the backoff ceiling per invocation, so
that I can slow feedwatch down for a strict host without rebuilding it.

**Acceptance Criteria**:

1. The system shall accept the delay between consecutive requests to the same
   site as `--per-host-delay` and `FEEDWATCH_PER_HOST_DELAY`, as a duration.
2. The system shall accept the number of in-call attempts for a transient
   failure as `--retry-attempts` and `FEEDWATCH_RETRY_ATTEMPTS`, as an integer.
3. The system shall accept the consecutive-failure threshold for auto-disable as
   `--failure-threshold` and `FEEDWATCH_FAILURE_THRESHOLD`, as an integer.
4. The system shall accept the ceiling for failure backoff as `--max-backoff`
   and `FEEDWATCH_MAX_BACKOFF`, as a duration.
5. The system shall resolve each of these settings with the established
   precedence: flag, then environment variable, then default.
6. The system shall keep the defaults for these settings unchanged from
   baseline Appendix A.
7. WHEN `--per-host-delay` is zero, the system shall send same-site requests one
   after another with no delay between them.
8. WHEN `--retry-attempts` is 1, the system shall make a single attempt and not
   retry.
9. WHEN `--failure-threshold` is zero, the system shall never auto-disable a
   feed.
10. IF `--per-host-delay` is negative, `--retry-attempts` is less than 1,
    `--failure-threshold` is negative, or `--max-backoff` is not positive, THEN
    the system shall fail the invocation as a configuration error with exit code
    78 before any request is sent.
11. The system shall report these flags and environment variables through the
    `schema` command and the global help output.
12. The user guide shall document each setting, its environment variable, and its
    default in the global flags and environment variables tables.
13. IF an environment variable that sets a global flag holds a value the flag
    does not accept, whether of the wrong type or outside its allowed set, THEN
    the system shall fail the invocation as a configuration error with exit code
    78 and name the variable in the message. The same value given through the
    flag remains a usage error with exit code 64.

### 5. Politeness Grouping by Site

Amends baseline Req 11 (Concurrency and Politeness).

**User Story**: As an operator, I want trivially different spellings of one
host treated as the same site, so that the politeness delay and cooldowns apply
to the server actually being contacted.

**Acceptance Criteria**:

1. The system shall derive a feed's site from its URL host by comparing host
   names without regard to case, ignoring a leading `www.` label, and ignoring
   the port.
2. The system shall serialize requests to feeds of the same site and apply the
   per-host delay between them.
3. The system shall apply cooldowns per site.
4. The system shall not change a feed's stored URL, identity, or alias as a
   consequence of site grouping.
5. The system shall continue to fetch feeds of different sites concurrently up
   to the configured concurrency.
6. The system shall treat hosts that differ in any label other than a leading
   `www.` as different sites, such that subdomains of one domain do not share a
   lane.

### 6. Identifying Default User Agent

Amends baseline Req 5 (Configuration) and Req 10 (Conditional Requests and
Fetching).

**User Story**: As a feed publisher, I want feedwatch requests to identify the
tool, its version, and where to learn about it, so that I can tell it apart
from anonymous clients and contact its maintainers instead of blocking it.

**Acceptance Criteria**:

1. WHEN no user agent is configured, the system shall send a `User-Agent` of the
   form `feedwatch/<version> (+<project URL>)`, where `<version>` is the version
   the `--version` flag reports.
2. WHEN a user agent is configured through `--user-agent` or
   `FEEDWATCH_USER_AGENT`, the system shall send the configured value verbatim.
3. The system shall send an `Accept` header on feed requests that lists the
   feed media types it parses.
4. The library shall expose the same default user agent to embedding programs
   that do not configure one.
5. The user guide shall state the default user agent format.

### 7. Actionable Hints on Blocked and Throttled Feeds

Amends baseline Req 2 (Output Contract) and Beta Req 1 (Poll Failure Visibility
in the Result Envelope).

**User Story**: As an AI agent, I want a refused feed to tell me what to try
next, so that I can remediate a block or a rate limit without reading
documentation.

**Acceptance Criteria**:

1. The system shall include an optional remediation `hint` in each per-feed
   error object on stderr and in each `failures` entry of the `poll` and `check`
   result envelopes.
2. IF a feed's fetch ends in HTTP 401, THEN the system shall hint that the feed
   requires credentials and name the per-host header setting of Requirement 8.
3. IF a feed's fetch ends in an HTTP 403 response that is not a rate-limit
   response, THEN the system shall hint that the host may be rejecting the client and name the user agent and per-host header
   settings.
4. IF a feed's fetch ends in a rate-limit response, THEN the system shall hint
   that the host is rate limiting, state when the feed next becomes due, and
   name the per-host delay setting.
5. IF a failure has no specific remediation, THEN the system shall omit the
   `hint` field from that entry rather than emit an empty value.
6. The system shall keep hints free of feed content, response bodies, and
   configured header values.
7. The system shall not change the `category`, `status`, or `message` of a
   failure as a consequence of adding a hint.

### 8. Custom Request Headers

Amends baseline Req 5 (Configuration) and Req 10 (Conditional Requests and
Fetching).

**User Story**: As an operator, I want to attach request headers to feed
requests, globally or for one host, so that I can read feeds that require a
token or a particular client identity without exposing that credential to
every other publisher.

**Acceptance Criteria**:

1. The system shall accept a header to send on every feed request as
   `--header "<Name>: <Value>"`, repeatable.
2. The system shall accept a header to send only to one host as
   `--host-header "<host>=<Name>: <Value>"`, repeatable.
3. The system shall accept the same settings from `FEEDWATCH_HEADERS` and
   `FEEDWATCH_HOST_HEADERS`, each holding one entry per line.
4. WHEN the same header name is supplied by both a flag and an environment
   variable at the same scope, the system shall use the flag's value.
5. WHEN a host-scoped header and a global header share a name, the system shall
   send the host-scoped value to that host.
6. The system shall match a host-scoped header against the request host exactly,
   without regard to case, and shall not extend the match to subdomains or to
   other spellings of the same site.
7. The system shall apply configured headers on every fetching command.
8. WHEN a request is redirected to a different host, the system shall send only
   the global headers and the headers scoped to the new host.
9. IF `Authorization`, `Cookie`, or `Proxy-Authorization` is supplied as a
   global header, THEN the system shall reject the invocation as a usage error
   with exit code 64 and direct the caller to the host-scoped form.
10. IF a header entry is malformed, has an empty name, contains a line break in
    its value, or names `Host`, `Content-Length`, `Transfer-Encoding`,
    `Connection`, `Accept-Encoding`, `If-None-Match`, or `If-Modified-Since`,
    THEN the system shall reject the invocation as a usage error with exit code
    64.
11. WHEN a `User-Agent` header is supplied through a header setting, the system
    shall send it in place of the configured user agent at that scope.
12. The system shall not write configured header values to stdout, stderr, logs,
    error messages, or the `schema` output, at any log level.
13. The system shall not persist configured headers in the store.
14. The user guide shall recommend the environment variables over the flags for
    credentials, because command-line arguments are visible to other processes.
15. The library shall accept the same global and host-scoped headers through its
    configuration.
16. WHEN a request is redirected, the system shall not disclose the URL of the
    redirecting request in a `Referer` header. A `Referer` supplied through a
    header setting is sent at its scope like any other configured header.

### 9. Local Feed Ingestion

Amends baseline Req 7 (Subscription Management), Req 9 (Polling and
Deduplication), and Req 19 (Command Surface).

**User Story**: As an AI agent, I want to hand feedwatch a feed document I
obtained myself, so that a source feedwatch cannot fetch still benefits from
its storage, deduplication, and history queries.

**Acceptance Criteria**:

1. The system shall provide an `ingest <feed>` command that reads one feed
   document from standard input, or from a file named by `--file`, and records
   its items against the named feed.
2. The system shall accept in `ingest` every feed format that `poll` parses, and
   shall apply the same normalization, character-set handling, and
   deduplication rules.
3. The system shall identify the target feed by its URL or alias.
4. WHEN `ingest` names a feed that does not exist and `--create` is given, the
   system shall create it as a local feed, accepting `--alias` and `--tag` as
   `add` does.
5. IF `ingest` names a feed that does not exist and `--create` is not given,
   THEN the system shall fail as a usage error with exit code 64 and suggest
   `--create`.
6. IF `ingest` names a feed that is not a local feed, THEN the system shall fail
   as a usage error with exit code 64 and store nothing.
7. The system shall require a local feed's identifier to be a caller-chosen
   absolute URI of any scheme, and shall treat it as an opaque identity that is
   never requested.
8. IF `ingest --create` is given an identifier that is not an absolute URI, THEN
   the system shall fail as a usage error with exit code 64.
9. IF `add` names a URL that already identifies a local feed, THEN the system
   shall report the feed as already existing, leave it a local feed, and hint
   that changing its kind requires removing and re-creating it.
10. The system shall not change a feed from local to fetched, or from fetched to
    local, after it is created.
11. The system shall not fetch a local feed during `poll` or `check`, whether or
    not the feed is named or the poll is forced, and shall not count it in
    `polled`, `skipped`, or `deferred`.
12. IF a `poll` or `check` names a local feed, alone or together with other
    feeds, THEN the system shall fail as a usage error with exit code 64, send
    no request, and direct the caller to `ingest`.
13. The system shall mark local feeds as such in `list` output through a
    `source` field whose value is `local` for a local feed and `http`
    otherwise.
14. The system shall make items of a local feed available to `items`, `prune`,
    `tag`, `tags`, `rm`, `enable`, and `disable` exactly as items of a fetched
    feed are.
15. The system shall report an `ingest` result envelope carrying the feed URL,
    the counts `fetched`, `new_items`, and `deduped`, and the newly seen `items`,
    with the same meaning those fields have in the `poll` envelope.
16. The system shall support `--fields` on `ingest` with the same projection
    semantics as on `poll`.
17. WHEN the same document is ingested twice, the system shall report zero new
    items on the second run and leave the store unchanged.
18. IF the document cannot be parsed as a feed, THEN the system shall fail with
    exit code 65, store nothing, and leave the feed's failure count unchanged.
19. IF the file named by `--file` cannot be read, THEN the system shall fail with
    exit code 74.
20. IF standard input is a terminal and `--file` is not given, THEN the system
    shall fail as a usage error with exit code 64 rather than wait for input.
21. The system shall record the base URL given by `--base-url` as the base for
    relative links of an ingested item only when neither the item nor the
    document declares a link of its own, the position the feed URL holds for a
    fetched feed.
22. The system shall report the `ingest` command, its flags, and its result
    envelope through the `schema` command.
23. The library shall offer the same ingestion as a use case that accepts the
    document as a byte stream.
24. The system shall write a local feed to `export` output as an outline of type
    `feedwatch-local` that carries the feed's identifier in a `feedwatchId`
    attribute and has no `xmlUrl` attribute, with its alias and tags written as
    for a fetched feed.
25. WHEN `import` reads an outline of type `feedwatch-local`, the system shall
    create the identified local feed with its alias and tags, without
    requesting it, whether or not validation is enabled.
26. WHEN `import` reads an outline of type `feedwatch-local` whose identifier
    already identifies a local feed, the system shall count the entry as
    skipped, as it does for an already subscribed fetched feed.
27. IF an outline of type `feedwatch-local` carries an identifier that is not an
    absolute URI, or one that already identifies a fetched feed, THEN the system
    shall report the entry as failed with a reason, change nothing for it, and
    continue the import.
28. WHEN `import` creates a feed, fetched or local, from an outline whose label
    equals the feed's own address, the system shall create it without an alias,
    so that a feed without an alias is still without one after an export and an
    import.

### 10. Scope Boundaries

**User Story**: As a maintainer, I want the boundaries of this release stated,
so that site-specific and credential-management work is not smuggled into a
set of generic fetching improvements.

**Acceptance Criteria**:

1. The system shall not, in this release, contain behavior that depends on the
   identity of a particular site or publisher.
2. The system shall not, in this release, implement any site's authentication
   flow, including OAuth token acquisition or refresh.
3. The system shall not, in this release, call any site's proprietary data API
   or convert a non-feed format into items.
4. The system shall not, in this release, bundle, launch, or manage a feed
   bridge or proxy service.
5. The system shall not, in this release, store, encrypt, or manage credentials;
   header values are supplied on each invocation.
6. The system shall not, in this release, accept `file://` or other non-HTTP
   URLs as fetched feeds in `add`, `import`, or `discover`; local content
   enters only through `ingest`, and a local feed is created only by
   `ingest --create` or by importing an outline that `export` marked as local.
7. The system shall not, in this release, disable a feed on account of
   rate-limit responses, however many it receives.
8. The system shall not, in this release, persist a rate-limit budget or
   cooldown per site across invocations beyond the next-due time of each
   affected feed.
9. The system shall not, in this release, pace requests proactively against a
   declared request quota beyond the no-requests-remaining condition of
   Requirement 1.
10. The system shall not, in this release, add environment variables for settings
    other than those named in Requirements 4 and 8.

### 11. Repeatable Flag Values

Amends the repeatable-flag convention of the user guide, which let every
repeatable flag take comma-separated values, and constrains the header flags
of Requirement 8. It is numbered after Requirement 10 so that the criteria
numbers already cited by the design keep their meaning.

**User Story**: As an operator or an agent, I want every repeatable flag to
state whether a comma separates values, so that a value containing a comma is
never silently split into pieces.

**Acceptance Criteria**:

1. The system shall treat `--tag` and `--fields` on every command that accepts
   them, and `--add`, `--remove`, and `--set` of the `tag` command, as list
   flags.
2. The system shall treat every other repeatable flag as a verbatim flag; in
   this release these are `--feed`, `--header`, and `--host-header`.
3. WHEN one occurrence of a list flag carries several values separated by
   commas, the system shall select the same values as the same number of
   occurrences carrying one value each, in the same order.
4. The system shall pass each value of a verbatim flag to the command exactly
   as the caller wrote it, without splitting it on commas and without trimming
   or otherwise altering it.
5. WHEN `items --feed` receives a value that contains a comma, the system shall
   select the one feed whose URL, alias, or identifier equals the whole value.
6. WHEN a `--header` or `--host-header` value contains a comma, the system
   shall send it as one header whose value keeps the comma.
7. The system shall treat a repeatable global flag the same way whether it is
   written before or after the command name.
8. IF an occurrence of a list flag contains an empty value, such as
   `--tag a,,b` or `--fields ""`, THEN the system shall reject the invocation
   as a usage error with exit code 64.
9. The system shall not strip whitespace around the values of a list flag
   before validating them, so that `--fields "title, link"` remains a usage
   error with exit code 64 as it was before this release.
10. The `schema` output shall report, for each list flag, a `separator` field
    holding `,`, and shall omit that field for every verbatim flag and every
    flag that is not repeatable.
11. The help text of each list flag shall say that the flag is repeatable or
    comma-separated, and the help text of each verbatim flag shall say that it
    is repeatable and shall not mention commas.
12. The user guide shall name the list flags and the verbatim flags, and shall
    not state that every repeatable flag accepts comma-separated values.
13. The library shall take the values of every repeatable request field as
    given and shall not split any of them; splitting on commas is a behavior of
    the command line only.
14. The system shall not, in this release, provide a way to write a comma
    inside a single value of a list flag, such as an escape character or a
    configurable separator.

### 12. Unexpected Arguments

Amends baseline Req 19 (Command Surface). It is numbered after Requirement 11
so that the criteria numbers already cited by the design keep their meaning.

**User Story**: As an AI agent, I want an argument that a command does not use
to be refused, so that a misplaced flag or a mistyped invocation never looks
like a success.

**Acceptance Criteria**:

1. IF an invocation carries more positional arguments than the command accepts,
   THEN the system shall fail as a usage error with exit code 64, name the first
   unexpected argument, and do nothing else.
2. WHEN an unexpected argument begins with `-`, the system shall direct the
   caller to write flags before the `-` argument that stands for standard input,
   as in `import --no-validate -`.
3. The system shall continue to accept any number of feeds on the commands that
   take a list of feeds.

## Acceptance Tests

### Throttled site with a non-standard reset header

A test server hosts three feeds on one host. It answers the first request with
a normal feed, and every later request within a 60 second window with HTTP 429
carrying `X-RateLimit-Reset: 60` and no `Retry-After`. A fourth feed lives on a
second host that always succeeds. All four are due.

A single `poll` with the default 30 second timeout completes in well under 30
seconds. The server on the first host records exactly two requests: the
successful one and the one refused. The envelope reports `polled` 3,
`succeeded` 2, `failed` 1, and `deferred` 1; the failure entry carries status
429, a `retry_after` near 60, and a hint; the deferral entry carries a
`next_due` about 60 seconds ahead. The exit code is 3. `list` shows the refused
feed still active with a failure count of 0 and a last error set.

A second `poll` run immediately afterwards requests nothing from the first
host and reports both of its unfinished feeds in `skipped`. Repeating the
refusal on twelve consecutive due polls leaves the feed active, shows `rate_limited` 12 in
`list`, and emits the `feed_rate_limited` warning exactly once, on the tenth.

### Budget exhausted on a successful response

A test server answers each request with a normal feed, `X-RateLimit-Remaining:
0`, and `X-RateLimit-Reset: 45`. Two feeds on that host are due. `poll`
requests the first, stores its items, and defers the second without requesting
it. The envelope reports `succeeded` 1, `failed` 0, `deferred` 1, and the exit
code is 0.

### Host-scoped credential and redirect

A test server on host A returns HTTP 401 unless the request carries
`Authorization: Bearer t0ken`, and redirects one of its paths to host B. With
`FEEDWATCH_HOST_HEADERS` set to `A=Authorization: Bearer t0ken`, `add` and
`poll` succeed against host A, and host B records no `Authorization` header on
the redirected request. Without the variable, the failure entry carries status
401 and a hint naming `--host-header`. Running the same commands at debug log
level, the string `t0ken` appears nowhere in stdout or stderr. Supplying the
same header through `--header` fails with exit code 64.

### Ingesting a document twice

An Atom document with three entries is piped to
`ingest https://example.org/source --create --alias source`. The envelope
reports `fetched` 3 and `new_items` 3, and `list` shows the feed with `source`
`local`. Piping the same document again reports `new_items` 0 and `deduped` 3.
A forced `poll` of all feeds sends no request for the local feed, and
`items --feed source` returns the three items. Piping an HTML page to the same
command exits 65 and leaves the three items in place. Naming `source` in a
`poll` together with a fetched feed exits 64 and sends no request.

`export` writes the feed as a `feedwatch-local` outline with a `feedwatchId`
and no `xmlUrl`. Importing that file into an empty store recreates the local
feed with its alias and no items, and sends no request for it.

### Values that contain commas

A test server hosts a feed at a path that contains a comma, `/a,b.xml`, and
records the headers of each request. The feed is added with the tags `ai` and
`news`.

`add` with `--header 'Accept-Language: en, pt'` written before the command
name, and again written after it, each deliver one `Accept-Language` header
whose value is `en, pt`. `items --feed` with the feed's full URL returns that
feed's items, and `items --feed` with two aliases joined by a comma returns no
items. `list --tag ai,news` and `list --tag ai --tag news` print identical
envelopes. `list --tag ai,,news` exits 64.

`schema items` reports `separator` as `,` for `--tag` and `--fields` and no
`separator` for `--feed`.

## Appendix A: Compatibility Notes

| Area                     | Change                                                                                                  | Impact                                                                                              |
| ------------------------ | ------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------- |
| Default user agent       | Changes from `feedwatch` to `feedwatch/<version> (+<project URL>)`.                                     | Publishers that allow-list the old string must be updated; set `--user-agent feedwatch` to restore. |
| `poll` envelope          | Adds `deferred` and `deferrals`; failure entries may add `hint` and `retry_after`.                      | Additive. Consumers that reject unknown fields must be updated.                                     |
| `check` envelope         | Adds deferral reporting; failure entries may add `hint`.                                                | Additive.                                                                                           |
| Per-feed errors (stderr) | May add `hint`.                                                                                         | Additive.                                                                                           |
| `list`                   | Adds `source` and `rate_limited`.                                                                       | Additive.                                                                                           |
| `export` and `import`    | Local feeds are exported as `feedwatch-local` outlines without `xmlUrl` and imported as local feeds.    | Other OPML readers, and an older feedwatch, ignore these outlines without reporting them.           |
| Named `poll` and `check` | Naming a local feed is a usage error.                                                                   | New failure mode, limited to local feeds, which did not exist before.                               |
| Library API              | `store.Store` gains two methods; the `DefaultUserAgent` constant becomes a function.                    | Compile-time break for external store implementations and for callers of the constant.              |
| Warnings                 | Adds the `feed_rate_limited` advisory.                                                                  | Additive.                                                                                           |
| Failure lifecycle        | A rate-limit response no longer increments the failure count or leads to auto-disable.                  | Feeds on throttling hosts stay active; consumers that relied on auto-disable for them must adapt.   |
| Rate-limited scheduling  | A rate-limited feed becomes due at the hinted time rather than after exponential backoff.               | Such feeds may be retried sooner or later than before.                                              |
| Same-site requests       | Hosts that differ only by case, a leading `www.`, or port now share one politeness lane.                | Polls that spread feeds across such spellings take longer.                                          |
| Poll of a throttled site | Remaining feeds of a site are deferred after a rate-limit response instead of being requested.          | Fewer requests and fewer failures reported per run; deferred feeds are reported separately.         |
| `items --feed`           | A value is one feed, taken whole; `--feed a,b` no longer selects the feeds `a` and `b`.                 | Callers that joined feeds with a comma must repeat the flag; a comma in a feed name now works.      |
| `schema` flags           | List flags gain a `separator` field.                                                                    | Additive.                                                                                           |
| Unexpected arguments     | An argument a command does not use is a usage error (64) instead of being ignored.                      | Invocations that carried a stray argument, or flags after `import -`, now fail.                     |
| Environment values       | An unusable value in an environment variable exits 78 (`config_error`) instead of 70.                   | Callers that matched on 70 must be updated.                                                         |
| Redirects                | The previous URL is no longer sent as `Referer`.                                                        | A publisher that requires the automatic `Referer` needs it configured as a header.                  |
| `import` aliases         | A label equal to the feed's own address no longer becomes its alias.                                    | Feeds restored from an `export` no longer gain an alias equal to their address.                     |
| Command surface          | Adds `ingest`, `--header`, `--host-header`, and the four settings of Requirement 4 with their env vars. | Additive.                                                                                           |

## Appendix B: Settings Added

Defaults are unchanged from baseline Appendix A where a setting already
existed in the library configuration.

| Setting                             | Flag                  | Environment variable          | Default  |
| ----------------------------------- | --------------------- | ----------------------------- | -------- |
| Per-host politeness delay           | `--per-host-delay`    | `FEEDWATCH_PER_HOST_DELAY`    | 1 second |
| In-call transient retry attempts    | `--retry-attempts`    | `FEEDWATCH_RETRY_ATTEMPTS`    | 3        |
| Consecutive failures before disable | `--failure-threshold` | `FEEDWATCH_FAILURE_THRESHOLD` | 10       |
| Maximum failure backoff             | `--max-backoff`       | `FEEDWATCH_MAX_BACKOFF`       | 24 hours |
| Global request headers              | `--header`            | `FEEDWATCH_HEADERS`           | none     |
| Host-scoped request headers         | `--host-header`       | `FEEDWATCH_HOST_HEADERS`      | none     |
