package poll

import (
	"context"
	"errors"
	"time"

	"github.com/andreswebs/feedwatch/core"
	"github.com/andreswebs/feedwatch/internal/fetch"
	"github.com/andreswebs/feedwatch/internal/parse"
	"github.com/andreswebs/feedwatch/store"
)

// Deps are the collaborators and tuning knobs the poll orchestrator needs. The
// cli layer assembles them from the wired dependencies and resolved config.
type Deps struct {
	Store        store.Store
	Fetcher      fetch.Fetcher
	Parser       parse.Parser
	Clock        core.Clock
	Concurrency  int           // worker-pool size; values below 1 fall back to 1
	PerHostDelay time.Duration // politeness delay between same-site requests

	// DefaultInterval is the fallback poll interval when neither the feed's own
	// interval nor a parsed <ttl> is set. FailureThreshold and MaxBackoff tune
	// the failure lifecycle: consecutive failures before auto-disable, and the
	// backoff ceiling. The cli layer fills these from resolved config.
	DefaultInterval  time.Duration
	FailureThreshold int
	MaxBackoff       time.Duration

	// Warn, when non-nil, receives non-fatal advisories the caller cannot
	// otherwise observe from a single invocation's output. The poll layer never
	// writes to a stream itself; the cli layer wires this to the renderer. A nil
	// callback is a no-op.
	Warn WarnFunc
}

// WarnFunc receives a non-fatal advisory: a stable machine code, a human
// message, an optional remediation hint, and optional structured details. It is
// the seam that keeps internal/poll stream-blind, mirroring output.EmitWarning's
// shape without importing it.
type WarnFunc func(code, message, hint string, details any)

// feedOutcome is the per-feed result of the fetch-orchestration stage: the feed,
// its fetch result, and its parsed body. err is nil on success or a 304; on a
// 304 the result reports NotModified and parsed carries no items. Consuming and
// persisting these outcomes is the next stage's concern.
type feedOutcome struct {
	feed   core.Feed
	result core.FetchResult
	parsed core.ParsedFeed
	err    *core.FeedError
}

// orchestrate fetches and parses the given feeds in site lanes (see RunLanes),
// returning one outcome per visited feed in input order, and the feeds a site
// cooldown kept from being visited. A feed's failure is captured into its
// outcome and never cancels siblings; a cancelled context (an interrupt signal)
// stops scheduling, and the feeds it cuts off appear in neither result.
func orchestrate(ctx context.Context, d Deps, feeds []core.Feed) ([]feedOutcome, []Deferral) {
	outcomes := make([]*feedOutcome, len(feeds))
	cfg := Lanes{Concurrency: d.Concurrency, PerHostDelay: d.PerHostDelay, Warn: d.Warn}
	deferrals := RunLanes(ctx, cfg, feeds, func(ctx context.Context, i int, f core.Feed) Verdict {
		oc := fetchAndParse(ctx, d, f)
		outcomes[i] = &oc
		return VerdictFor(oc.result, oc.err)
	})

	res := make([]feedOutcome, 0, len(feeds))
	for _, oc := range outcomes {
		if oc != nil {
			res = append(res, *oc)
		}
	}
	return res, deferrals
}

// fetchAndParse runs the conditional-GET fetch and, on a 200, parses the body.
// A 304 returns an outcome with no items and no error.
func fetchAndParse(ctx context.Context, d Deps, f core.Feed) feedOutcome {
	req := core.FetchRequest{URL: f.URL, ETag: f.ETag, LastModified: f.LastModified}
	res, err := d.Fetcher.Fetch(ctx, req)
	if err != nil {
		return feedOutcome{feed: f, err: asFeedError(f.URL, err)}
	}
	if res.NotModified {
		return feedOutcome{feed: f, result: res}
	}
	pf, perr := d.Parser.Parse(ctx, res.Body, f.URL)
	if perr != nil {
		return feedOutcome{feed: f, result: res, err: asFeedError(f.URL, perr)}
	}
	return feedOutcome{feed: f, result: res, parsed: pf}
}

// asFeedError returns the underlying *core.FeedError when the fetch or parse
// layer already classified the failure, falling back to a network-category
// error for an unclassified one.
func asFeedError(feedURL string, err error) *core.FeedError {
	var fe *core.FeedError
	if errors.As(err, &fe) {
		return fe
	}
	return core.NetworkErr(feedURL, err)
}

// sleepContext waits for d or until ctx is cancelled, reporting whether the
// full delay elapsed (true) rather than being cut short by cancellation.
func sleepContext(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
