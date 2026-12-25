---
id: fee-ktbs
status: closed
deps: [fee-1y4n]
links: []
created: 2026-12-24T21:43:15Z
type: task
priority: 1
assignee: Andre Silva
parent: fee-0jfd
tags: [poll, improvements, implementation]
---
# poll: site key and the lane runner with per-site cooldown

Replace host grouping with a site key that folds case, a leading www label, and the port, and turn the per-host worker into a reusable lane runner that stops a lane on a cooldown verdict and returns its remaining feeds as deferrals.

## Design

Part of epic `fee-0jfd`. Depends on `fee-1y4n` for `core.RateLimit` and
`FeedError.RetryAfter`, which the verdict reads.

Spec: [docs/specs/004-improvements/technical-design.md](docs/specs/004-improvements/technical-design.md),
components "Site key" and "Lane runner", Properties 5 and 6. Requirements 2.1
to 2.4, 2.9, 2.11, 2.12, 4.7, 5.1 to 5.6, 10.8, and 10.9 in
[docs/specs/004-improvements/requirements.md](docs/specs/004-improvements/requirements.md).

Two design decisions land here:

- **A cooldown is lane-local state.** Same-site feeds already run sequentially
  on one goroutine, so a cooldown is a boolean in that loop: no mutex, no
  registry, nothing to persist. A process-wide limiter was rejected; it would
  be needed only for proactive pacing, which is out of scope (10.9).
- **One lane runner serves both `poll` and `check`.** This ticket builds it
  and moves `poll` onto it; `fee-9ayl` moves `check`.

## Evidence (verified 2026-12-24)

- `internal/poll/orchestrate.go:65` `orchestrate` groups feeds with `hostOf`,
  runs each group sequentially on one goroutine with `d.PerHostDelay` between
  requests (skipped when the delay is zero, so 4.7 already holds), and runs
  groups under an `errgroup` limited to `d.Concurrency`.
- `orchestrate.go:156` `hostOf` returns `u.Host`: case-sensitive, port
  included, `www.` kept. So `Example.com`, `www.example.com`, and
  `example.com:443` are three lanes today.
- `hostOf` has one caller. `orchestrate` has one production caller
  (`internal/poll/run.go` `Run`) and five test call sites, in
  `orchestrate_test.go` (3) and `orchestrate_live_test.go` (2).
- A cancelled context stops a lane; the feeds it did not reach are dropped
  from the outcomes, not reported.
- After a feed fails with 429, the remaining feeds of that host are still
  requested, one per-host delay apart.

## 1. New file `internal/poll/site.go`

```go
func siteOf(rawURL string) string
```

Take `u.Hostname()` (which drops the port), lowercase it, and remove one
leading `www.` label when something remains after it (5.1). Every other label
stays, so `a.example.com` and `b.example.com` are different sites (5.6). An
unparseable URL falls back to the raw string, as `hostOf` did. The result
feeds grouping only; no stored URL, identity, or alias is ever rewritten from
it (5.4). Delete `hostOf`.

## 2. New file `internal/poll/lanes.go`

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

`VerdictFor` is exported because `check` lives in the root package.

`RunLanes`:

- Groups by `siteOf` in first-seen order, visits each group sequentially with
  `PerHostDelay` before every visit but the first, a zero delay meaning
  back-to-back (4.7, 5.2), and runs groups concurrently up to `Concurrency`
  (5.5).
- After a visit returns a cooldown verdict, visits nothing else in that lane
  and returns each remaining feed as a `Deferral` carrying the verdict's
  `Wait` (2.3). Other lanes are unaffected (2.4, 5.3).
- Emits one `site_cooldown` warning per lane placed in a cooldown, with
  details `site`, `deferred` (the count, which may be 0), and `wait_seconds`
  when the wait is known (2.9).
- Returns deferrals sorted by `Index`.
- Feeds a cancelled context kept the lane from reaching are neither visited
  nor deferred, as today.
- Knows nothing about how the feeds were selected, so due-only, named, and
  forced polls behave identically (2.11), and holds no state beyond the call
  (2.12, 10.8).

`VerdictFor`:

- An HTTP 429 error is a cooldown with `Wait = err.RetryAfter` (2.1).
- Otherwise, a received response with `RateLimit.Exhausted` and
  `RateLimit.Wait > 0` is a cooldown with that wait (2.2). This applies
  whenever a response was received, including a 304 and a body that then
  failed to parse.

## 3. `internal/poll/orchestrate.go`

`orchestrate` becomes a thin caller of `RunLanes` whose visit function is
`fetchAndParse`, storing the outcome by index and returning
`VerdictFor(oc.result, oc.err)`. It returns the outcomes and the deferrals.
`Run` receives the deferrals and, in this ticket, only carries them forward
unused; persisting and reporting them is `fee-4hr9` and `fee-xhf5`.

## What this ticket does NOT do

- No lifecycle write for a 429 or a deferral (`fee-4hr9`). Until that ticket
  lands, a deferred feed is simply not requested and stays due.
- No envelope field (`fee-xhf5`).
- `check` still uses its own worker pool (`fee-9ayl`).

## TDD plan

Property tests use `testing/quick` with `quick.Config{MaxCount: 200}` and a doc
comment `**Feature: 004-improvements, Property N: <property text>**`.

1. **(tracer)** Property 5: for generated host names, ports, and paths, the
   URLs built from `h`, upper-cased `h`, `www.` + `h`, and `h:p` share a site
   key; two hosts differing in any other label do not.
2. Property 6: for generated feed lists and verdict assignments, with a
   recording visit function and no network: no feed of a site is visited after
   a cooldown verdict for it; exactly those unvisited feeds come back as
   deferrals; every feed of a site with no cooldown verdict is visited; and no
   two visits of one site overlap (per-site in-flight counter).
3. A 429 on the first of three same-site feeds requests the site once and
   defers two; a feed on another site is still fetched.
4. A 200 carrying an exhausted budget and a wait defers the rest of its lane.
5. One `site_cooldown` warning per cooled site, with `wait_seconds` present
   only when known.
6. With `PerHostDelay` zero, two same-site visits run with no sleep between
   them.
7. Two calls to `RunLanes` in a row: the second visits a site the first cooled
   down.

## Gotchas

- `WarnFunc` is called from the caller's goroutine everywhere else. Collect
  cooldowns during the run and emit the warnings after the group has finished,
  in lane order, so the callback is never invoked concurrently and the order is
  deterministic.
- The five `orchestrate` test call sites change with its signature. Keep the
  existing politeness and isolation tests; they now pin `RunLanes`.
- `siteOf("http://www.")` and similar degenerate hosts must not panic or
  return an empty key; fall back to the hostname as is.
- No package-level variable may hold cooldown state. A later forced poll must
  request the site again.
- No behavior may key on a particular site's name (10.1).

## Acceptance Criteria

- Re-run the evidence checks first; stop and add a note if `orchestrate` or
  its call-site count changed since 2026-12-24 (1 production, 5 test).
- `hostOf` is gone; grouping uses `siteOf`.
- `poll` requests a site at most once more after it returns a 429, and never
  after an exhausted-budget response, within one invocation.
- A cooldown on one site neither delays nor cancels another site's lane.
- Properties 5 and 6 each have one tagged `testing/quick` test running at
  least 100 iterations.
- One `site_cooldown` warning is raised per cooled site.
- `make build` is green.
- Non-obvious decisions are appended to `docs/specs/learnings.md` under this
  ticket's heading.

## Notes

**2026-12-25T11:19:24Z**

Done. `internal/poll/site.go` (`siteOf`, `hostOf` removed) and
`internal/poll/lanes.go` (`RunLanes`, `VerdictFor`, `waitSeconds`). Call sites
of `orchestrate` were 1 production and 5 test, as in the evidence.

`orchestrate` returns the deferrals and `Run` discards them for now; `fee-4hr9`
persists them. Until then a deferred feed stays due.

`wait_seconds` rounds up. A non-429 error with a spent budget does not cool the
site, since Requirement 2.2 covers successful responses only.

For `fee-9ayl`: `Verdict.Wait` is 0 when unknown, and the visit callback runs on
lane goroutines, so write results by index.
