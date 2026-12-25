# Technical Design: feedwatch Improvements

## Overview

This design covers [requirements.md](requirements.md): rate-limit awareness
(Requirements 1 to 3), command-line access to politeness and lifecycle
settings (Requirement 4), site grouping (Requirement 5), an identifying
default user agent (Requirement 6), remediation hints (Requirement 7), custom
request headers (Requirement 8), and local feed ingestion (Requirement 9),
inside the scope boundaries of Requirement 10.

The approach is to extend the seams the code already has rather than add new
layers. The fetch adapter learns to read a rate-limit hint and reports it on
both its result and its error. The poll orchestrator already runs one worker
per host; that worker becomes a reusable lane runner keyed by site, and a
cooldown is a local decision inside one lane. The failure lifecycle gains a
second, non-penalizing path for rate-limit responses and deferred feeds. Custom
headers are applied by a transport wrapper so they are recomputed on every
redirect hop. A local feed is an ordinary subscription with a `source` marker
that the selection queries exclude, filled by a new `ingest` use case that
reuses the parser, the deduplication key, and the item upsert unchanged.

All decision logic is written as pure functions (header interpretation, site
key, header resolution, schedule computation, hint text) with the network, the
clock, and the store behind the existing interfaces, so the properties in this
document can be tested without I/O.

### Design goals

- Never send a request the server has already said it will refuse.
- Keep a rate limit from being mistaken for a broken feed.
- Make it impossible to send a credential to a host it was not scoped to.
- Add no behavior keyed on the identity of any site (10.1, 10.2, 10.3, 10.4).
- Keep every envelope change additive and every new decision testable as a
  pure function.

### Key design decisions

- **Rate-limit information travels on the existing fetch contract.**
  `core.FetchResult` gains a `RateLimit` value and `core.FeedError` gains
  `RetryAfter`. Rejected: a side channel from the fetch adapter to the poll
  layer, which a caller-supplied `Fetcher` could not take part in.
- **A cooldown is lane-local state, not shared state.** Same-site feeds
  already run sequentially on one goroutine, so a cooldown is a boolean in
  that loop. No mutex, no registry, and nothing to persist (10.8). Rejected: a
  process-wide limiter, which would be needed only for proactive pacing, and
  that is out of scope (10.9).
- **One lane runner serves both `poll` and `check`.** `check` currently uses a
  flat worker pool; moving it onto the lane runner gives it site serialization
  and cooldowns with no second implementation.
- **Rate-limit outcomes use their own store write.** A new
  `RecordRateLimited` leaves the failure count and status alone, so the
  auto-disable rule cannot fire by construction. Rejected: reusing
  `RecordFailure` with a flag, which keeps the two lifecycles one bug apart.
- **Headers are applied in a `http.RoundTripper` wrapper.** The wrapper
  resolves the header set from each outgoing request's own host, so a redirect
  hop gets exactly the headers scoped to its host. Rejected: setting headers
  on the initial request and stripping them in the redirect hook, which relies
  on remembering to strip.
- **Header values are a redacting type.** `core.Secret` renders as
  `[redacted]` through every formatting, logging, and JSON path.
- **A local feed is a row, not a new entity.** A `source` column on `feeds`
  distinguishes it; every query, tag, alias, and item path works unchanged.
  Rejected: a separate table, which would fork `items`, `list`, and `rm`.
- **A local feed is exported as a non-feed OPML outline.** It has type
  `feedwatch-local`, carries its identifier in `feedwatchId`, and has no
  `xmlUrl`, so no other reader tries to fetch the identifier, while
  feedwatch's own export and import round-trip the subscription. Rejected:
  `xmlUrl` plus a marker attribute, which other readers would subscribe to.
- **Naming a local feed in `poll` or `check` is a usage error.** One rule,
  consistent with an unknown feed name aborting the run; a silently narrowed
  selection is not observable from stdout and the exit code.
- **Comma handling is a property of each repeatable flag, decided by its
  type.** A verbatim flag is a frontend flag type whose value never splits; a
  list flag stays the framework's string-slice flag. Rejected: the framework's
  separator switch, which belongs to a command rather than a flag, so it cannot
  keep `--tag a,b` splitting beside a `--header` that must not.
- **`ingest` reads its input in the frontend and hands the library a byte
  stream.** Terminal detection and file reading are frontend concerns; the
  library use case takes an `io.Reader`.

## Architecture

```mermaid
flowchart TD
    CLI["Command frontend<br/>flags, env, header parsing"] --> CFG["Config<br/>knobs, HeaderSet"]
    CFG --> APP["App use cases<br/>Poll, Check, Add, Discover, Import, Ingest"]
    APP --> LANES["Lane runner<br/>site lanes, cooldown"]
    APP --> ING["Ingest use case"]
    LANES --> FETCH["Fetch client<br/>retry loop"]
    FETCH --> HT["Header transport<br/>per-hop header resolution"]
    HT --> NET["net/http transport"]
    FETCH --> RL["Rate-limit reader"]
    LANES --> LIFE["Lifecycle<br/>success, failure, rate-limited, deferred"]
    ING --> PARSE["Parser and dedup key"]
    LANES --> PARSE
    LIFE --> STORE["Store"]
    ING --> STORE
    APP --> HINT["Hint function"]
```

The main flow, a poll over two feeds of one throttling site:

```mermaid
sequenceDiagram
    participant P as Poll use case
    participant L as Lane runner
    participant F as Fetch client
    participant S as Server
    participant C as Lifecycle
    P->>L: RunLanes(feeds)
    L->>F: Fetch(feed A)
    F->>S: GET A
    S-->>F: 429, X-RateLimit-Reset 60
    Note over F: wait exceeds remaining timeout, stop
    F-->>L: FeedError{429, RetryAfter 60s}
    Note over L: lane enters cooldown
    L-->>P: outcome A failed, feed B deferred (wait 60s)
    P->>C: RecordRateLimited(A, nextDue)
    P->>C: Defer(B, nextDue)
    P-->>P: envelope: failed 1, deferred 1
```

## Components and Interfaces

### Rate-limit reader

**Purpose**: Turn response headers into a rate-limit hint. Lives in
`internal/fetch`; pure, takes the current time as an argument.

**Interface**:

```go
// core
type RateLimit struct {
    Wait      time.Duration // the rate-limit hint; 0 when the response carries none
    Exhausted bool          // the response declared zero requests remaining
}

// internal/fetch
func readRateLimit(h http.Header, now time.Time) core.RateLimit
```

**Responsibilities**:

- Read `Retry-After`, `RateLimit-Reset`, and `X-RateLimit-Reset` through
  `http.Header.Get`, which is case-insensitive (1.1), and use the first that
  yields a valid value in that order (1.2).
- Interpret `Retry-After` as delta seconds or an HTTP date (1.3), and the two
  reset headers as delta seconds, or as a Unix timestamp when the value
  exceeds `maxPlausibleWait` (1.4).
- Return a zero `Wait` for a malformed, zero, negative, or past value (1.5). A
  header that fails validation does not stop the search: the next header in
  precedence order is tried.
- Set `Exhausted` when `RateLimit-Remaining` or `X-RateLimit-Remaining` parses
  to zero. A caller treats the site as rate limited only when `Exhausted` and
  `Wait > 0` both hold (1.6).

### Fetch client

**Purpose**: The shipped `Fetcher`. Gains rate-limit reporting, the corrected
retry decision, the `Accept` header, and the header transport.

**Interface**:

```go
// core: additive fields
type FetchResult struct {
    // existing fields unchanged
    RateLimit RateLimit // populated on 2xx and 304 responses
}

type FeedError struct {
    // existing fields unchanged
    RetryAfter time.Duration // rate-limit hint on a rate-limit response; 0 when none
    Remedy     string        // instance-level hint; overrides the class hint
}

// RateLimited reports a 429, or a 403 with RetryAfter set.
func (e *FeedError) RateLimited() bool

// internal/fetch
func WithHeaders(hs core.HeaderSet) Option

func retryDecision(status int, wait, backoff, remaining time.Duration) (delay time.Duration, retry bool)
```

**Responsibilities**:

- On a 429, read the hint and decide through `retryDecision`: retry after
  `wait` when it fits in the remaining overall timeout (1.7); stop at once
  when it does not, returning the error with `RetryAfter` set instead of
  sleeping until the deadline (1.8); with no hint, retry after the fixed
  backoff like any transient failure (1.9).
- On a 403, set `RetryAfter` only when the response has `RateLimit.Exhausted`
  and a positive `RateLimit.Wait`. That makes the error a rate-limit response
  for `FeedError.RateLimited`, the one predicate the lane runner, the lifecycle,
  and the hints consult, and it lets a caller-supplied `Fetcher` report the same
  condition. A 403 is never retried within the invocation (1.10).
- Honor the configured attempt count, where 1 means a single attempt (4.8).
- Populate `FetchResult.RateLimit` on success so the lane runner can apply the
  no-requests-remaining rule (1.6).
- Send `Accept: application/atom+xml, application/rss+xml,
application/feed+json, application/json;q=0.9, application/xml;q=0.9,
text/xml;q=0.9, */*;q=0.8` (6.3). The trailing wildcard keeps `discover`,
  which requests HTML pages through the same client, working.
- Send the configured user agent verbatim (6.2), unless the resolved header
  set carries a `User-Agent` for the request host.
- Set `Remedy` on 401 and 403 errors from the hint function.
- Delete the `Referer` that `net/http` sets on a redirected request, in the
  redirect hook, on every path through it (8.16). The header transport runs
  below the hook, so a configured `Referer` is still sent.

### Header set

**Purpose**: The configured global and host-scoped request headers, their
grammar, and their per-request resolution. Lives in `core` so the library
configuration can carry it (8.15).

**Interface**:

```go
type Secret string // String, GoString, LogValue, MarshalJSON, MarshalText all yield "[redacted]"

func (s Secret) Reveal() string

type Header struct {
    Name  string // canonical MIME header form
    Value Secret
}

type HostHeader struct {
    Host string // lowercase, as it appears in a URL authority
    Header
}

type HeaderSet struct {
    Global []Header
    Host   []HostHeader
}

func ParseHeader(entry string) (Header, error)         // "Name: Value"
func ParseHostHeader(entry string) (HostHeader, error) // "host=Name: Value"
func (h Header) Entry() string                         // printer, reveals the value
func (h HostHeader) Entry() string

func (hs HeaderSet) Validate() error
func (hs HeaderSet) For(host string) http.Header
func MergeHeaders(flags, env HeaderSet) HeaderSet
```

Grammar:

```text
header-entry = name ":" OWS value OWS
host-entry   = host "=" header-entry
name         = 1*tchar                    ; RFC 9110 token
host         = 1*( any char except "=" )  ; split at the first "="
value        = *( VCHAR / obs-text / SP / HTAB ) ; no control character, so no CR or LF;
                                           ; obs-text admits UTF-8
```

**Responsibilities**:

- Parse `--header` entries (8.1) and `--host-header` entries (8.2); the
  printer `Entry` is the inverse used by the round-trip property.
- `MergeHeaders` gives a flag entry precedence over an environment entry with
  the same name at the same scope, compared case-insensitively, and within the
  host scope only for the same host (8.4).
- `For(host)` returns the global headers overlaid with the entries whose
  `Host` equals the lowercased request host exactly, so a host-scoped value
  replaces a global one of the same name (8.5) and a subdomain or a `www.`
  spelling does not match (8.6). The comparison uses the URL authority as
  written, without site folding.
- A `User-Agent` entry is an ordinary header in the set; because the transport
  applies the set after the client sets its own user agent, the entry wins at
  its scope (8.11).
- `Validate` enforces the rules listed under Data Models.

### Header transport

**Purpose**: Apply the header set to every outgoing request, including each
redirect hop. An `http.RoundTripper` wrapper inside `internal/fetch`.

**Interface**:

```go
type headerTransport struct {
    base http.RoundTripper
    set  core.HeaderSet
}

func (t *headerTransport) RoundTrip(req *http.Request) (*http.Response, error)
```

**Responsibilities**:

- Clone the request and set `set.For(req.URL.Host)` on the clone. Because the
  configured headers are never placed on the caller's request, the standard
  library has nothing to copy forward on a redirect, and each hop receives
  only the global headers plus those scoped to its own host (8.8).
- Sit below `http.Client`, so every fetching command (`add`, `poll`, `check`,
  `discover`, `import`) gets the headers through the one shared client (8.7).
- Never log or wrap a header value into an error.

### Site key

**Purpose**: Map a feed URL to its site. Pure function in `internal/poll`,
replacing `hostOf`.

**Interface**:

```go
func siteOf(rawURL string) string
```

**Responsibilities**:

- Take the URL hostname (which drops the port), lowercase it, and remove one
  leading `www.` label (5.1).
- Leave every other label intact, so `a.example.com` and `b.example.com` are
  different sites (5.6).
- Fall back to the raw string for an unparseable URL, as `hostOf` does.
- Feed only grouping decisions; the stored URL, identity, and alias are never
  rewritten from it (5.4).

### Lane runner

**Purpose**: Run a visit function over feeds grouped into site lanes, with the
per-host delay and the cooldown. Shared by `poll` and `check`.

**Interface**:

```go
type Lanes struct {
    Concurrency  int
    PerHostDelay time.Duration
    Warn         WarnFunc
}

// Verdict is what a visit tells its lane.
type Verdict struct {
    Cooldown bool          // place this lane's site in a cooldown
    Wait     time.Duration // cooldown duration when known; 0 otherwise
}

type Deferral struct {
    Index int // position in the input slice
    Feed  core.Feed
    Wait  time.Duration
}

func RunLanes(ctx context.Context, cfg Lanes, feeds []core.Feed,
    visit func(ctx context.Context, i int, f core.Feed) Verdict) []Deferral

func VerdictFor(res core.FetchResult, err *core.FeedError) Verdict
```

**Responsibilities**:

- Group feeds by `siteOf`, run each group sequentially on one goroutine with
  `PerHostDelay` between visits (5.2), a zero delay meaning back-to-back
  requests (4.7), and run groups concurrently under an errgroup limited to
  `Concurrency` (5.5).
- `VerdictFor`, exported because `check` calls it from the root package,
  returns a cooldown when the error is a rate-limit response (2.1), with
  `Wait` from `RetryAfter`, or when the result has `RateLimit.Exhausted` and a
  positive `RateLimit.Wait` (2.2).
- After a cooldown verdict, stop visiting that lane and return every remaining
  feed of the lane as a `Deferral` carrying the verdict's `Wait` (2.3). The
  cooldown is a local variable of the lane goroutine, so it is per site (5.3)
  and cannot delay or cancel another lane (2.4).
- Apply identically whatever selected the feeds; the runner does not know
  whether the poll was due-only, named, or forced (2.11). State dies with the
  call, so nothing carries into the next invocation (2.12). In the `daemon`
  package, one scheduled poll is one invocation.
- Emit one `site_cooldown` warning per lane whose cooldown deferred at least one
  feed, and none for a lane where nothing was left to defer, with details
  `site`, `deferred` (count), and `wait_seconds` when known (2.9).

### Lifecycle

**Purpose**: Persist the outcome of each feed. Gains the rate-limited and
deferred paths beside the existing success and failure paths.

**Interface**:

```go
// internal/poll: pure
func rateLimitedNextDue(now time.Time, wait, interval, maxBackoff time.Duration) time.Time
func deferredNextDue(now time.Time, wait, interval, maxBackoff time.Duration) time.Time

// internal/poll
func RecordRateLimited(ctx context.Context, s store.Store, clk core.Clock, url, msg string,
    wait, interval, maxBackoff time.Duration, threshold int, warn WarnFunc) (nextDue time.Time, err error)
func RecordDeferred(ctx context.Context, s store.Store, clk core.Clock, url string,
    wait, interval, maxBackoff time.Duration) (nextDue time.Time, err error)
```

**Responsibilities**:

- Route an outcome whose error is a rate-limit response to `RecordRateLimited` instead of
  `RecordFailure`. It writes the last error and its time (3.1), leaves the
  failure count untouched (3.2), and never calls `SetStatus` (3.3, 10.7).
- `rateLimitedNextDue` returns `now + min(wait, maxBackoff)` when a hint
  exists (3.4, 3.6) and `now + interval` otherwise (3.5), where `interval` is
  the feed's effective poll interval.
- `RecordDeferred` writes only the next-due time: `now + min(wait,
maxBackoff)` when the cooldown duration is known, the same cap the
  rate-limited feed gets (3.6), and `now + interval` otherwise (3.7). It
  leaves the failure count, last error, and status alone (3.8).
- A feed scheduled this way is simply not due, so the existing due selection
  skips it and the existing skipped count includes it (3.9).
- The store write returns the new consecutive rate-limit count. When that
  count equals the threshold and the threshold is positive, raise
  `feed_rate_limited` with details `feed_url` and `rate_limited`, exactly once
  on the crossing (3.14); a zero threshold never warns (3.15).
- The existing failure path keeps `threshold > 0` as its auto-disable guard,
  so a zero threshold never disables (4.9).

### Store

**Purpose**: Persistence. Two columns and two methods are added; one method's
contract is extended.

**Interface**:

```go
type Store interface {
    // existing methods unchanged, except as noted below

    // RecordRateLimited sets last_error, last_error_at and next_due_at, and
    // increments the consecutive rate-limit count. It does not change
    // failure_count or status. It returns the new count.
    RecordRateLimited(ctx context.Context, url, msg string, at, nextDue time.Time) (count int, err error)

    // Defer sets next_due_at and nothing else.
    Defer(ctx context.Context, url string, nextDue time.Time) error
}
```

**Responsibilities**:

- Migration `0004_rate_limit_and_source.sql` adds `rate_limit_count INTEGER NOT
NULL DEFAULT 0` and `source TEXT NOT NULL DEFAULT 'http'` to `feeds` (3.12).
- `RecordSuccess` additionally resets `rate_limit_count` to zero (3.13).
- `AddFeed` writes `source` on insert and never updates it on conflict, so a
  feed's kind is fixed at creation (9.10).
- `DueFeeds` returns only `source = 'http'` feeds. `core.ListFilter` gains a
  `Source` field so `poll --force` and `check` can select active fetched feeds
  only (9.11).
- No header value is ever passed to the store (8.13, 10.5).

### Hint function

**Purpose**: Produce the remediation text for a failure. Pure function in
`core`.

**Interface**:

```go
func RemediationHint(status int, nextDue *time.Time) string
```

**Responsibilities**:

- 401: the feed requires credentials; set them with `--host-header` or
  `FEEDWATCH_HOST_HEADERS` (7.2).
- 403: the host may be rejecting this client; try `--user-agent` or a
  `--host-header` (7.3). A 403 that is a rate-limit response takes the 429 text
  instead, in the envelope and in `Remedy`.
- 429: the host is rate limiting; the feed is next due at the given RFC 3339
  time; raise `--per-host-delay` (7.4). When `nextDue` is nil, as in `check`,
  the due-time sentence is omitted.
- Any other status returns the empty string, and every envelope field that
  carries it is `omitempty` (7.5).
- The text is built only from the status and the timestamp, never from a
  response body, feed content, or the header set (7.6).
- `FeedError.Hint()` returns `Remedy` when set and the class hint otherwise,
  so the stderr error envelope carries the specific hint through the existing
  `hint` field (7.1). Setting `Remedy` does not touch `Category`, `Status`, or
  `Message` (7.7).

### Configuration and command frontend

**Purpose**: Carry the new settings from flags and environment to `Config`.

**Interface**:

```go
// feedwatch: Config gains
type Config struct {
    // existing fields unchanged
    Headers core.HeaderSet
}

func DefaultUserAgent() string // "feedwatch/<version> (+https://github.com/andreswebs/feedwatch)"
```

| Flag                  | Environment variable          | Config field       |
| --------------------- | ----------------------------- | ------------------ |
| `--per-host-delay`    | `FEEDWATCH_PER_HOST_DELAY`    | `PerHostDelay`     |
| `--retry-attempts`    | `FEEDWATCH_RETRY_ATTEMPTS`    | `RetryAttempts`    |
| `--failure-threshold` | `FEEDWATCH_FAILURE_THRESHOLD` | `FailureThreshold` |
| `--max-backoff`       | `FEEDWATCH_MAX_BACKOFF`       | `MaxBackoff`       |
| `--header`            | `FEEDWATCH_HEADERS`           | `Headers.Global`   |
| `--host-header`       | `FEEDWATCH_HOST_HEADERS`      | `Headers.Host`     |

**Responsibilities**:

- Declare the four settings as global flags with environment sources and
  defaults taken from `feedwatch.Defaults()` (Req 4.1-4.4), which already
  holds the baseline values, so no default changes (4.6). The framework
  resolves flag, then environment, then default (4.5).
- Because they are ordinary global flags, the existing reflective `schema`
  output and the root help list them. The flag schema gains an optional `env`
  field listing each flag's environment variables, filled for every flag that
  has one, since `schema` reported no environment variable before (4.11). The
  schema lists `--header` and `--host-header` with no default value, and no
  code path prints a configured value (8.12).
- Read `FEEDWATCH_HEADERS` and `FEEDWATCH_HOST_HEADERS` directly, splitting on
  line breaks and ignoring blank lines (8.3), then `MergeHeaders` with the
  flag entries. Both flags are verbatim flags, since header values contain
  commas (11.6); see [Repeatable flag values](#repeatable-flag-values).
- A header parse or validation failure is returned as a usage-category error.
- Classify the framework's error for an unusable environment value, a parse
  failure or a rejected choice, as `core.ErrConfig` with a message naming the
  variable (4.13). The framework reports it outside `OnUsageError`, so it
  reaches the boundary unclassified today.
- Reject leftover positional arguments in one place that wraps every
  subcommand's action, before the action opens the store or reads its input
  (12.1). The message names the first leftover, and when that begins with `-` it
  says to write flags before the `-` argument (12.2). Commands with a variadic
  argument have no leftovers (12.3).
- `Defaults()` sets `UserAgent` to `DefaultUserAgent()`, built from
  `version.Current()`, the same value `--version` reports (6.1). `New` fills
  an empty `Config.UserAgent` with the same function, so an embedding program
  that builds its own `Config` gets it too (6.4). The untyped constant
  `DefaultUserAgent` is replaced by this function.
- No environment variable is added beyond the six in the table (10.10).
- `docs/usage.md` gains rows for the six settings in its global flags and
  environment variables tables (4.12), states the default user agent format
  (6.5), and recommends the environment variables for credentials (8.14).

### Repeatable flag values

**Purpose**: Make each repeatable flag either a list flag or a verbatim flag,
by declaration, so that no value is split by accident.

**Interface**:

```go
// internal/command

// verbatimValue appends each occurrence whole. It implements the framework's
// ValueCreator and Value contracts and has no separator setting to receive.
type verbatimValue struct {
    dst *[]string
    set bool
}

type verbatimFlag = cliv3.FlagBase[[]string, cliv3.NoConfig, verbatimValue]

func verbatimValues(cmd *cliv3.Command, name string) []string

// FlagSchema gains
type FlagSchema struct {
    // existing fields unchanged
    Separator string `json:"separator,omitempty"`
}
```

A request field declares its kind beside its flag name:

```go
Feeds  []string `flag:"feed" values:"verbatim" usage:"feed url or alias to query (repeatable); all feeds when omitted"`
Tags   []string `flag:"tag" values:"list" usage:"tag to filter by (repeatable, or comma-separated); all feeds when omitted"`
```

**Responsibilities**:

- The reflective flag projection maps a `[]string` field tagged
  `values:"list"` to the framework's `StringSliceFlag`, whose default
  separator performs the comma split, and one tagged `values:"verbatim"` to
  `verbatimFlag`, read back with `verbatimValues` (11.1, 11.2). A `[]string`
  flag field with no `values` tag, or an unknown one, panics at projection
  like the other programming errors that reflection cannot catch at compile
  time, so a new repeatable flag cannot inherit a kind by default.
- The classification: `--tag` and `--fields` wherever they appear, including
  `ingest`, and `--add`, `--remove`, and `--set` of `tag`, are list flags;
  `items --feed` is verbatim (11.1, 11.2, 11.5). `--header` and
  `--host-header` are declared directly as `verbatimFlag` in `globalFlags`,
  since global flags are not projected from a request struct (11.6).
- `verbatimValue.Set` appends its argument unchanged: no split, no trim
  (11.4). The first `Set` discards the default, matching the framework's
  slice flags. Because the split decision lives in the value type and not in
  a command setting, a global verbatim flag behaves the same before and after
  the command name (11.7); a prototype against the pinned framework version
  confirmed both positions, and confirmed that `--tag a,b` keeps splitting
  beside it.
- No command sets the framework's `DisableSliceFlagSeparator` or
  `SliceFlagSeparator`. List flags keep the framework's split and string-slice
  behavior untouched, which is what keeps the two spellings identical (11.3),
  keeps an empty element reaching the existing tag and field validation as an
  empty string that those reject with a usage error (11.8), and keeps
  surrounding whitespace in place for the same validation (11.9). No escape
  character and no separator setting is introduced (11.14).
- `verbatimValue.String` and `ToString` return the empty string, so the
  framework has no default text to print for a verbatim flag. For the header
  flags this is also part of never rendering a configured value (8.12).
- `flagSchema` reports a `StringSliceFlag` and a `verbatimFlag` both as type
  `stringSlice`, and sets `Separator` to `,` only for the former (11.10).
- Usage strings follow one convention: a list flag's text contains
  `(repeatable, or comma-separated)` and a verbatim flag's contains
  `(repeatable)` with no mention of commas (11.11). One guard test walks the
  whole command tree and fails on any multi-value flag that is neither of the
  two types, or whose usage text or schema entry disagrees with its type.
- The library is unchanged: request fields are `[]string` and no use case
  splits them (11.13). `items` resolves each `Feeds` entry through
  `Store.GetFeed` as before; only the frontend stops cutting the entry up.
- `docs/usage.md` replaces its statement that every `[]string` flag accepts
  both spellings with the two lists, and marks each repeatable flag in the
  command reference as one or the other (11.12).

### Ingest use case

**Purpose**: Record a caller-supplied feed document against a local feed.

**Interface**:

```go
type IngestRequest struct {
    Feed    string   `arg:"feed"`
    File    string   `flag:"file" usage:"read the document from FILE instead of standard input"`
    Create  bool     `flag:"create" usage:"create the feed as a local feed when it does not exist"`
    Alias   string   `flag:"alias" usage:"alias for a created feed"`
    Tags    []string `flag:"tag" values:"list" usage:"tag for a created feed (repeatable, or comma-separated)"`
    BaseURL string   `flag:"base-url" usage:"base URL for relative links in the document"`
    Fields  []string `flag:"fields" values:"list" usage:"project new items to a subset of item fields (repeatable, or comma-separated)"`
}

type IngestResult struct {
    Head
    FeedURL  string      `json:"feed_url"`
    Created  bool        `json:"created"`
    Fetched  int         `json:"fetched"`
    NewItems int         `json:"new_items"`
    Deduped  int         `json:"deduped"`
    Items    []core.Item `json:"items"`
}

func (a *App) Ingest(ctx context.Context, req IngestRequest, doc io.Reader) (IngestResult, error)
```

**Responsibilities**:

- The `ingest <feed>` command opens `--file` or uses standard input and passes
  the stream to `Ingest` (9.1); the library use case takes the stream and
  never touches a file or a terminal itself (9.23).
- Resolve `Feed` through `Store.GetFeed`, which already accepts a URL or an
  alias (9.3).
- With `--create` and no such feed, validate the identifier as an absolute URI
  of any scheme (`url.Parse` succeeds and `Scheme` is non-empty) and insert it
  with `Source: core.SourceLocal`, applying `Alias` and `Tags` through the
  same validation `add` uses (9.4, 9.7). The identifier is stored and compared
  but never passed to a `Fetcher`.
- Read the whole stream, decode it with the fetch package's charset detection
  (exported as `fetch.DecodeBody` with an empty content type), parse it with
  the shared `Parser`, derive each item's key with `parse.DedupKey`, and call
  `Store.UpsertItems` (9.2). These are the functions `poll` uses, so the
  formats and rules cannot diverge.
- Pass `BaseURL` to the parser as its base URL, the argument that carries the
  feed URL in `poll`. The parser's cascade consults it last, after the item's
  own link and the document's declared link, so it is a fallback and never an
  override (9.21). The local feed's identifier is never passed in its place.
- Report `fetched` as the parsed item count, `new_items` as the upsert's
  return, and `deduped` as their difference (9.15); `Envelope` and `Project`
  mirror `PollRequest` so `--fields` behaves the same (9.16).
- A repeated document yields no new rows because `UpsertItems` is keyed on
  `(feed_url, dedup_key)` (9.17).
- Parse before any write, so an unparseable document stores nothing and never
  reaches the failure lifecycle (9.18).
- Register the command, its flags (reflected from the request struct), its
  exit-code table, and its output schema in the schema registry (9.22).

### Selection and envelopes

**Purpose**: The changes to feed selection and to the `poll`, `check`,
`list`, `add`, and `export` outputs.

**Interface**:

```go
type PollFailure struct {
    FeedURL    string        `json:"feed_url"`
    Category   core.Category `json:"category"`
    Status     int           `json:"status,omitempty"`
    Message    string        `json:"message"`
    Hint       string        `json:"hint,omitempty"`
    RetryAfter int           `json:"retry_after,omitempty"` // seconds
}

type PollDeferral struct {
    FeedURL string    `json:"feed_url"`
    NextDue time.Time `json:"next_due"`
}

// PollResult and ProjectedPollResult gain:
//   Deferred  int            `json:"deferred"`
//   Deferrals []PollDeferral `json:"deferrals"`

type CheckFailure struct {
    // existing fields unchanged
    Hint string `json:"hint,omitempty"`
}

type CheckDeferral struct {
    FeedURL string `json:"feed_url"`
}

// CheckResult gains:
//   Deferred  int             `json:"deferred"`
//   Deferrals []CheckDeferral `json:"deferrals"`

// FeedView gains:
//   Source      string `json:"source"`
//   RateLimited int    `json:"rate_limited"`
```

**Responsibilities**:

- `poll` reports `deferred` and `deferrals`, each deferral with the next-due
  time the lifecycle wrote (2.5); `MarshalJSON` coalesces `deferrals` to `[]`
  (2.6).
- Deferred feeds are produced by the lane runner separately from outcomes, so
  they never enter `polled`, `succeeded`, or `failed`; the skipped count
  becomes active fetched feeds in the lane minus polled minus deferred (2.7).
  `ExitCode` reads only `Polled` and `Failed` (2.8).
- A rate-limited feed stays in `failures` with category `http` and status
  `429` and counts in `failed` (3.10); its entry carries `retry_after`, the
  whole seconds from now to its next-due time, rounded up (3.11), and the
  hint. `hint` appears on `poll` and `check` failure entries (7.1).
- `check` runs on the lane runner and reports unrequested feeds in
  `deferrals` (2.10). It writes nothing, as today, so a `check` deferral has
  no next-due time.
- `list` reports `rate_limited` (3.12) and `source` (9.13).
- Unnamed selections (due, forced, or by tag) draw only fetched feeds from
  the store, so a local feed is never requested or counted (9.11). When any
  named `poll` or `check` reference resolves to a local feed, the use case
  returns a usage error after resolving the names and before the lane runner
  starts, so no request is sent (9.12).
- `add` looks the URL up before fetching; when it identifies a local feed,
  `add` returns the existing feed with `created: false`, sends no request, and
  raises a `feed_is_local` warning whose hint says to remove and re-create the
  feed to change its kind (9.9). `add`, `import`, and `discover` keep their
  `isAbsoluteHTTPURL` check, so no non-HTTP URL becomes a fetched feed (10.6).
- `items`, `prune`, `tag`, `tags`, `rm`, `enable`, and `disable` are not
  changed: they operate on feed rows and item rows without regard to `source`
  (9.14).
- `export` writes each local feed as an outline of type `feedwatch-local`
  with `feedwatchId` set to the identifier and no `xmlUrl`; the label and the
  `category` tags are written as for a fetched feed (9.24).
- `import` classifies a `feedwatch-local` outline in its sequential first
  phase and never passes it to the concurrent validation phase, so it is not
  requested whatever the validation setting. It inserts the feed with
  `Source: core.SourceLocal`, its alias, and its tags (9.25). An identifier
  that already names a local feed counts in `skipped` (9.26).

## Data Models

### Rate-limit hint

```go
type RateLimit struct {
    Wait      time.Duration
    Exhausted bool
}

const maxPlausibleWait = 366 * 24 * time.Hour
```

**Validation Rules**:

- A delta-seconds value must be a positive integer (1.5).
- A reset value greater than `maxPlausibleWait` in seconds is a Unix
  timestamp; the wait is its distance from `now`, and a timestamp at or before
  `now` yields no hint (1.4, 1.5).
- An HTTP date at or before `now` yields no hint (1.5).

### Feed

```go
type FeedSource string

const (
    SourceHTTP  FeedSource = "http"
    SourceLocal FeedSource = "local"
)

type Feed struct {
    // existing fields unchanged
    Source         FeedSource // "http" unless created by ingest
    RateLimitCount int        // consecutive rate-limit responses
}
```

```sql
ALTER TABLE feeds ADD COLUMN rate_limit_count INTEGER NOT NULL DEFAULT 0;
ALTER TABLE feeds ADD COLUMN source TEXT NOT NULL DEFAULT 'http';
```

**Validation Rules**:

- `Source` is set on insert and immutable afterwards (9.10).
- A local feed's URL is an absolute URI: it parses and has a non-empty scheme
  (9.7).
- A fetched feed's URL is an absolute http or https URL with a host (10.6).
- `RateLimitCount` is zero after any success (3.13) and independent of
  `FailureCount` (3.12).

### Header entries

See the Header set component for the types.

**Validation Rules**:

- A name is a non-empty RFC 9110 token; an entry without a colon, with an
  empty name, or with CR or LF in its value is rejected (8.10).
- `Host`, `Content-Length`, `Transfer-Encoding`, `Connection`,
  `Accept-Encoding`, `If-None-Match`, and `If-Modified-Since` are rejected at either scope,
  compared case-insensitively (8.10).
- `Authorization`, `Cookie`, and `Proxy-Authorization` are rejected in
  `Global` (8.9).
- A host-scoped entry has a non-empty host containing no scheme, path, or
  whitespace (8.2).

### Flag schema entry

```go
type FlagSchema struct {
    Name      string   `json:"name"`
    Aliases   []string `json:"aliases,omitempty"`
    Type      string   `json:"type"`
    Default   any      `json:"default,omitempty"`
    Usage     string   `json:"usage,omitempty"`
    Env       []string `json:"env,omitempty"`
    Separator string   `json:"separator,omitempty"`
}
```

**Validation Rules**:

- `Separator` is `,` when and only when the flag is a list flag (11.10).
- `Type` is `stringSlice` for both list and verbatim flags.

### OPML outline

```go
// internal/opml
const typeLocal = "feedwatch-local"

type outline struct {
    // existing attributes unchanged
    FeedwatchID string `xml:"feedwatchId,attr,omitempty"`
}

type Feed struct {
    // existing fields unchanged
    Local bool // parsed from, and written as, a feedwatch-local outline
}
```

**Validation Rules**:

- A `feedwatch-local` outline is written without `xmlUrl` (9.24).
- On import, `feedwatchId` must be an absolute URI and must not identify an
  existing fetched feed (9.27).
- On import, a label equal to the entry's own address (`xmlUrl`, or
  `feedwatchId` for a local outline) yields no alias (9.28). `export` writes
  that label for a feed without an alias, because OPML requires one.
- An outline of any other type keeps the existing rule: `xmlUrl` must be an
  absolute http or https URL (10.6).

### Settings

**Validation Rules** (all in `Config.Validate`, wrapping `core.ErrConfig`):

- `PerHostDelay >= 0`, `RetryAttempts >= 1`, `FailureThreshold >= 0`,
  `MaxBackoff > 0` (4.10).
- `Headers.Validate()` passes; its failures wrap `core.ErrUsage` instead.

## Correctness Properties

### Property 1: Rate-limit header precedence

_For all_ header sets and times `now`, `readRateLimit` returns the wait of the
first header, in the order `Retry-After`, `RateLimit-Reset`,
`X-RateLimit-Reset`, whose value is valid, whatever the letter case of the
header names.

**Validates: Requirements 1.1, 1.2.**

### Property 2: Reset value interpretation

_For all_ positive integers `n` up to `maxPlausibleWait` in seconds, a reset
header of `n` yields a wait of `n` seconds; _for all_ timestamps `t` later than
`now` and beyond that bound, a reset header of `t` yields `t - now`; and _for
all_ future HTTP dates `d`, `Retry-After: d` yields `d - now`.

**Validates: Requirements 1.3, 1.4.**

### Property 3: Invalid values carry no hint

_For all_ header values that are not a positive integer and not a future HTTP
date, and _for all_ timestamps at or before `now`, `readRateLimit` returns a
zero wait when no other valid header is present.

**Validates: Requirements 1.5.**

### Property 4: Retry decision respects the remaining timeout

_For all_ waits `w`, backoffs `b`, and remaining timeouts `r`,
`retryDecision(429, w, b, r)` retries after exactly `w` when `0 < w <= r`,
does not retry when `w > r`, and retries after `b` when `w == 0`; it never
returns a delay greater than `r` together with `retry == true` when a hint is
present.

**Validates: Requirements 1.7, 1.8, 1.9.**

### Property 5: Site key equivalence

_For all_ host names `h`, ports `p`, and paths, the URLs built from `h`,
upper-cased `h`, `www.` + `h`, and `h:p` have the same site key; and _for all_
pairs of host names that differ in a label other than one leading `www.`, the
site keys differ.

**Validates: Requirements 5.1, 5.6.**

### Property 6: A cooldown stops its lane and only its lane

_For all_ feed lists and all assignments of verdicts to feeds, whatever the
selection that produced the list, `RunLanes` visits no feed of a site after a
visit to that site returned a cooldown verdict, returns exactly those unvisited
feeds as deferrals, visits every feed of every site that returned no cooldown
verdict, and never runs two visits of one site concurrently.

**Validates: Requirements 2.3, 2.4, 2.11, 5.2, 5.3.**

### Property 7: Deferrals do not disturb the envelope arithmetic

_For all_ poll outcomes with any number of successes, failures, and deferrals,
`polled == succeeded + failed`, `deferred == len(deferrals)`, and the exit
code equals the exit code of the same outcome with the deferrals removed.

**Validates: Requirements 2.7, 2.8.**

### Property 8: A rate-limited schedule is bounded

_For all_ `now`, waits `w >= 0`, intervals `i > 0`, and ceilings `m > 0`,
`rateLimitedNextDue` returns `now + min(w, m)` when `w > 0` and `now + i` when
`w == 0`, and the result is always later than `now`.

**Validates: Requirements 3.4, 3.5, 3.6.**

### Property 9: Rate limits never penalize a feed

_For all_ sequences of rate-limited and deferred outcomes applied to a feed
through the lifecycle against an in-memory store, of any length and with any
threshold, the feed's failure count and status equal their values before the
sequence.

**Validates: Requirements 3.2, 3.3, 3.8, 10.7.**

### Property 10: Header entries round-trip

_For all_ valid `Header` and `HostHeader` values, parsing the output of
`Entry` yields an equal value, and printing that result yields the same
string.

**Validates: Requirements 8.1, 8.2.**

### Property 11: Header resolution is scoped and ordered

_For all_ flag and environment header sets and all request hosts `h`,
`MergeHeaders(flags, env).For(h)` contains, for each name, the flag value over
the environment value at the same scope and the value scoped to exactly `h`
over the global value; it contains no value scoped to any host other than `h`,
including a subdomain or a `www.` spelling of `h`; and a `User-Agent` entry is
resolved by the same rule.

**Validates: Requirements 8.4, 8.5, 8.6, 8.8, 8.11.**

### Property 12: Forbidden header names are rejected

_For all_ letter-case variants of the forbidden names, and _for all_ entries
with an empty name, no colon, or a line break in the value, `Validate`
returns an error; _for all_ letter-case variants of the credential names it
returns an error at global scope and none at host scope.

**Validates: Requirements 8.9, 8.10.**

### Property 13: Header values are never rendered

_For all_ strings `s`, formatting `core.Secret(s)` with every `fmt` verb,
through `slog`, and through `encoding/json`, alone or nested in a `Config`,
produces output that does not contain `s` when `s` is longer than the
redaction marker's shared substrings.

**Validates: Requirements 8.12.**

### Property 14: Ingest is idempotent

_For all_ parseable feed documents `d`, ingesting `d` twice into the same
local feed reports `new_items == 0` and `deduped == fetched` on the second
run, and the set of stored items after the second run equals the set after
the first.

**Validates: Requirements 9.17.**

### Property 15: Verbatim values arrive whole

_For all_ strings `v` and all positions of a verbatim flag relative to the
command name, parsing `--flag=v` yields exactly the one value `v`, byte for
byte, and parsing `n` occurrences yields the `n` values in order.

**Validates: Requirements 11.4, 11.7.**

### Property 16: List spellings agree

_For all_ non-empty lists of non-empty strings that contain no comma, parsing
one occurrence of a list flag holding the list joined by commas yields the
same values, in the same order, as parsing one occurrence per element.

**Validates: Requirements 11.3.**

## Error Handling

### Unusable rate-limit header

**Condition**: A recognized header is malformed, zero, negative, or in the
past (1.5).
**Response**: The header is ignored and the next one in precedence order is
tried; with none valid the response carries no hint.
**Recovery**: The 429 is retried with the fixed backoff and, if it persists,
scheduled one interval ahead.

### Rate-limit wait longer than the remaining timeout

**Condition**: A 429 carries a hint that exceeds the remaining overall
per-feed timeout (1.8).
**Response**: The fetch returns immediately with an HTTP 429 `FeedError`
whose `RetryAfter` is the hint; the lane enters a cooldown.
**Recovery**: The feed is rescheduled for the end of the wait and reported in
`failures` with `retry_after` and a hint.

### Invalid politeness or lifecycle setting

**Condition**: A negative per-host delay, a retry count below 1, a negative
threshold, or a non-positive backoff ceiling (4.10).
**Response**: `Config.Validate` fails in the root `Before` hook, before any
store or network access; exit code 78.
**Recovery**: The caller corrects the flag or environment variable.

### Unusable environment value

**Condition**: An environment variable that sets a global flag holds a value of
the wrong type or outside the allowed set (4.13).
**Response**: A configuration error naming the variable, exit code 78, before
any store or network access.
**Recovery**: The caller corrects or unsets the variable.

### Unexpected argument

**Condition**: Positional arguments remain after a command has taken its own
(12.1).
**Response**: A usage error naming the first one, exit code 64, with nothing
read, stored, or requested. A leftover that looks like a flag adds the advice to
write flags first (12.2).
**Recovery**: The caller removes the argument or moves the flag.

### Blocked or throttled feed

**Condition**: A fetch ends in HTTP 401 (7.2), 403 (7.3), or a rate-limit
response (7.4).
**Response**: The failure keeps its category, status, and message and gains
the matching hint.
**Recovery**: The agent applies the named setting. Any other failure carries
no `hint` field (7.5).

### Rejected header configuration

**Condition**: A credential header at global scope (8.9), or a malformed
entry, an empty name, a line break in a value, or a forbidden name (8.10).
**Response**: A usage-category error, exit code 64, raised before any
request. The message names the offending header name and scope and never
includes the value. For a global credential it directs the caller to
`--host-header`.
**Recovery**: The caller fixes the entry.

### Empty value in a list flag

**Condition**: An occurrence of a list flag holds an empty element, such as
`--tag a,,b` or `--fields ""` (11.8), or an element with surrounding
whitespace (11.9).
**Response**: The element reaches the existing tag or field-name validation
unchanged, which rejects it as a usage-category error, exit code 64, before
any store or network access.
**Recovery**: The caller corrects the value.

### Repeatable flag without a declared kind

**Condition**: A request struct declares a `[]string` flag field without a
valid `values` tag.
**Response**: The flag projection panics while the command tree is built, so
every invocation and every test fails immediately.
**Recovery**: The developer adds the tag. This cannot reach a release, since
the test suite builds the tree.

### Ingest target missing or of the wrong kind

**Condition**: The named feed does not exist and `--create` is absent (9.5);
the named feed is a fetched feed (9.6); or `--create` is given with an
identifier that is not an absolute URI (9.8).
**Response**: A usage-category error, exit code 64, raised before the
document is read into the store. The first case's hint suggests `--create`.
**Recovery**: None needed; nothing was written.

### `add` of an existing local feed

**Condition**: `add` names a URL that identifies a local feed (9.9).
**Response**: The existing feed is returned with `created: false`, no request
is sent, and a `feed_is_local` warning explains that changing its kind
requires removing and re-creating it. Exit code 0, consistent with the
idempotent re-add of a fetched feed.
**Recovery**: The caller runs `rm` and `add` if a fetched feed was intended.

### Local feed named in `poll` or `check`

**Condition**: Any named reference resolves to a local feed (9.12).
**Response**: A usage-category error, exit code 64, raised before any
request. The message lists the local feeds named and the hint names `ingest`.
**Recovery**: The caller removes the local feeds from the arguments, or uses
`ingest`.

### Unusable local outline on import

**Condition**: A `feedwatch-local` outline whose `feedwatchId` is not an
absolute URI, or identifies an existing fetched feed (9.27).
**Response**: The entry is added to the `failed` list of the import envelope
with a reason; the stored feed, if any, is left unchanged and keeps its kind.
**Recovery**: The import continues with the remaining entries.

### Unparseable ingested document

**Condition**: The document does not parse as a feed (9.18).
**Response**: A new sentinel `core.ErrDataInvalid` (code
`invalid_feed_document`, exit code 65). Nothing is written, and the feed's
failure count is not touched because the failure lifecycle is not involved.
**Recovery**: The caller supplies a valid document.

### Unreadable input file

**Condition**: The file named by `--file` cannot be opened or read (9.19).
**Response**: A new sentinel `core.ErrIO` (code `io_error`, exit code 74),
declared in the `ingest` exit-code table.
**Recovery**: The caller fixes the path or permissions.

### Standard input is a terminal

**Condition**: `--file` is absent and standard input is a character device
(9.20).
**Response**: The command frontend returns a usage-category error, exit code
64, without reading.
**Recovery**: The caller pipes a document or passes `--file`.

## Testing Strategy

### Property-based testing

**Property Test Library**: `testing/quick` from the Go standard library.

Each of Properties 1 to 16 is one test function running at least 100
iterations (`quick.Config{MaxCount: 200}`), tagged in its doc comment as
`**Feature: 004-improvements, Property {number}: {property_text}**`.
Generators implement `quick.Generator` for header maps (random casing, valid
and invalid values, random subsets of the three headers), host names (label
lists with optional `www.` and port), header entries (token names, printable
values), feed lists with verdict assignments, and outcome sequences. Time is
passed as an argument or through the injected `core.Clock`. Property 6 uses a
recording visit function and no network. Properties 9 and 14 run against the
in-memory SQLite store the existing tests use. Property 14 draws documents
from the fixture corpus with randomly permuted and duplicated entries, since
generating arbitrary valid feeds would test the generator more than the
system.

The properties cover the pure decision logic. Wiring, envelopes, and the
command surface are side-effect-shaped and are left to the tests below.

### Unit testing

- Fetch client against `httptest` servers: the wait-and-retry path with the
  injected sleep recorder, the immediate stop, the `Accept` header, the
  single-attempt setting, `RateLimit` on a 200 and a 304.
- Header transport: a two-host redirect asserting which headers each host
  received; a debug-level log capture asserting no value appears.
- Lifecycle: `RecordRateLimited` and `RecordDeferred` against the store,
  including the warning firing exactly on the crossing and not at a zero
  threshold.
- Store: migration 0004 on a populated database; `source` immutability on
  re-add; `DueFeeds` excluding local feeds.
- Hint function: table test over statuses.
- Config: `Validate` table for the four settings; `Defaults` and `New`
  user-agent fill.
- Repeatable flags: the guard test over the command tree; a table of
  `--feed`, `--header`, and `--host-header` values with commas, leading and
  trailing spaces, and an equals sign; `--tag` and `--fields` with empty and
  space-padded elements; the `separator` field in `schema`.
- Golden files: root help, `schema` output for the new flags and the `ingest`
  command, and the `poll`, `check`, and `list` envelopes.

### Integration testing

The five scenarios in the requirements' Acceptance Tests section become
scenarios of the in-process golden harness, which drives the command boundary
against `httptest` servers. The exec-based suite stays reserved for signal
handling, as
[../../adr/0006-cli-testing.md](../../adr/0006-cli-testing.md) requires. The
scenarios are:
the throttled site with `X-RateLimit-Reset`, the budget exhausted on a
successful response, the host-scoped credential across a redirect, the
double ingest, and the values that contain commas. The exit-code conformance test gains the `ingest` table,
including 65 and 74. A scope test asserts that `add`, `import`, and
`discover` still reject a `file://` URL. An export and re-import test covers
the `feedwatch-local` outline, and a named-selection test covers the usage
error for a local feed named beside a fetched one.

## Security Considerations

- **Credential scoping.** Host-scoped headers match the URL authority
  exactly, so a redirect or a look-alike subdomain never receives them. The
  SSRF redirect guard is unchanged and runs before the header transport on
  each hop.
- **Redaction.** `core.Secret` is the only type that holds a header value.
  Error messages built during header parsing name the header and its scope
  only. The `schema` command reflects flag definitions, not configured values.
- **Process visibility.** Flag values are visible in process listings; the
  user guide directs credentials to the environment variables. Nothing is
  written to the store.
- **Ingested content.** A local feed's identifier is never dereferenced, so an
  identifier such as a `file://` or internal URL cannot be used to make
  feedwatch read or request it. Ingested documents go through the same parser
  and HTML-to-text path as fetched ones.

## Dependencies

- Baseline requirements:
  [../001-initial-implementation/requirements.md](../001-initial-implementation/requirements.md).
- Beta requirements:
  [../002-beta/requirements.md](../002-beta/requirements.md).
- Exit-code taxonomy:
  [../../adr/0001-exit-code-taxonomy.md](../../adr/0001-exit-code-taxonomy.md),
  which lists 65 and 74 in its mandatory core.
- No new module dependency. `testing/quick` is in the standard library.

## Open Questions and Assumptions

### Open questions

None remain. The three questions raised in review were settled by the
requirements author and are reflected above and in the amended requirements:

- **OPML and local feeds.** `export` writes local feeds as `feedwatch-local`
  outlines without `xmlUrl`, and `import` creates local feeds from them.
- **Mixed named selection.** Naming any local feed in `poll` or `check` is a
  usage error.
- **Public interface changes.** The two new `store.Store` methods and the
  change of `feedwatch.DefaultUserAgent` from a constant to a function are
  accepted as compile-time breaks before a 1.0 release, and are recorded in
  the changelog.

### Assumptions

- A reset value is a Unix timestamp when it exceeds 366 days in seconds; the
  requirement says only "too large to be plausible" (1.4).
- The combined `RateLimit` structured header of the newer IETF draft is not
  read; only the three headers named in 1.1 and the two remaining-count
  headers in 1.6.
- The no-requests-remaining rule is also applied to a 304 response, which is
  a successful response for scheduling purposes (1.6, 2.2).
- An older feedwatch ignores a `feedwatch-local` outline without reporting
  it: the outline has no `xmlUrl`, and its type is not one the parser flags as
  feed-like (9.24).
- A host-scoped entry is compared to the URL authority as written, so an
  entry for `example.com` does not match `example.com:8443`; the caller writes
  the port when the feed URL has one (8.6).
- The framework trims every argument it inspects, so the joined `--flag=value`
  spelling would lose a value's trailing whitespace. The command frontend
  passes a verbatim flag's joined value on as its own argument, which the
  framework takes unaltered (11.4). List flags keep the framework's behavior,
  so Property 16 is stated over the two-argument spelling.
- Resolving a `--feed` value that names no feed keeps its current behavior;
  only the splitting changes (11.5).
- `check` counts only requested feeds in `checked`, so `checked == passed +
failed` still holds and deferred feeds are reported beside it (2.10).
- `retry_after` is derived from the next-due time actually written, so it
  reflects the cap of the maximum backoff (3.11).
- The per-feed error object on stderr is the existing error envelope's `hint`
  field; `poll` and `check` report per-feed failures on stdout and gain the
  field there (7.1).
- `ingest` accepts a disabled local feed, since the caller invoked it
  explicitly; `disable` only matters to scheduled fetching, which never
  applies to a local feed (9.14).
- A successful ingest clears the feed's last error and updates its last-fetch
  time through the existing success write; its next-due time is unused.
- `testing/quick` is chosen over a third-party property library to keep the
  module's dependency list unchanged.
