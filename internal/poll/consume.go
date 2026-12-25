package poll

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/andreswebs/feedwatch/core"
	"github.com/andreswebs/feedwatch/internal/parse"
)

// pollTotals aggregates the consumed outcomes for the output stage. polled is
// the number of feeds fetched (including those that failed); failed is the
// subset that errored; fetched is the total items parsed across 200 responses
// (304s contribute 0); newItems is the count of those items stored for the
// first time. The count of feeds skipped as not-due is not derivable from
// outcomes (those feeds are never fetched); the output-shaping stage adds it
// from the selection result. retryAt is the next-due time of each feed refused
// with a 429, by feed URL.
type pollTotals struct {
	polled    int
	fetched   int
	newItems  int
	failed    int
	newByFeed map[string][]core.Item
	renames   []core.FeedRename
	retryAt   map[string]time.Time
}

// consume turns fetch/parse outcomes into persisted state, the dedup-and-consume
// stage of poll. For each successful outcome it persists changed conditional-GET
// validators, assigns dedup keys and upserts items (returning only the unseen
// ones), and records a success that reschedules the feed honoring its <ttl> or
// interval. A failed outcome drives the failure lifecycle (count, backoff,
// auto-disable), or the non-penalizing rate-limited one for a 429, and is
// collected into the returned per-feed errors.
//
// The returned error is a hard, whole-invocation failure: a store write that
// fails maps to a failure code (70, the internal/unclassified class) and aborts
// the run. Feeds processed before it remain
// persisted, since each feed's writes are independent. Per-feed fetch/parse
// failures are not errors here; they are the *core.FeedError slice the boundary
// reports on stderr and maps to exit 2 or 3.
func consume(ctx context.Context, d Deps, outcomes []feedOutcome) (pollTotals, []*core.FeedError, error) {
	totals := pollTotals{polled: len(outcomes), newByFeed: make(map[string][]core.Item), retryAt: make(map[string]time.Time)}
	var feedErrs []*core.FeedError

	for _, oc := range outcomes {
		if oc.err != nil {
			totals.failed++
			feedErrs = append(feedErrs, oc.err)
			if isRateLimited(oc.err) {
				nextDue, err := d.recordRateLimited(ctx, oc)
				if err != nil {
					return totals, feedErrs, err
				}
				totals.retryAt[oc.feed.URL] = nextDue
				continue
			}
			if err := d.recordFailure(ctx, oc); err != nil {
				return totals, feedErrs, err
			}
			continue
		}

		if !oc.result.NotModified {
			totals.fetched += len(oc.parsed.Items)
		}
		newItems, renamedTo, err := d.consumeSuccess(ctx, oc)
		if err != nil {
			return totals, feedErrs, err
		}
		if len(newItems) > 0 {
			totals.newByFeed[oc.feed.URL] = newItems
			totals.newItems += len(newItems)
		}
		if renamedTo != "" {
			totals.renames = append(totals.renames, core.FeedRename{From: oc.feed.URL, To: renamedTo})
		}
	}

	return totals, feedErrs, nil
}

// consumeSuccess persists a successful (200 or 304) outcome: it writes any
// changed validators, upserts the parsed items (skipped on a 304, which carries
// none), and records the success with the next-due schedule. It returns the
// newly-seen items and, when a permanent-redirect rewrite was applied, the new
// canonical URL (else "").
func (d Deps) consumeSuccess(ctx context.Context, oc feedOutcome) ([]core.Item, string, error) {
	if err := d.Store.SetValidators(ctx, oc.feed.URL, oc.result.ETag, oc.result.LastModified); err != nil {
		return nil, "", fmt.Errorf("persist validators for %q: %w", oc.feed.URL, err)
	}

	var newItems []core.Item
	if !oc.result.NotModified {
		items := oc.parsed.Items
		for i := range items {
			items[i].DedupKey = parse.DedupKey(items[i])
		}
		n, err := d.Store.UpsertItems(ctx, oc.feed.URL, items)
		if err != nil {
			return nil, "", fmt.Errorf("upsert items for %q: %w", oc.feed.URL, err)
		}
		newItems = n
	}

	// A permanent (301/308) redirect rewrites the stored feed URL; the SSRF
	// guard already failed the fetch on a redirect into blocked private space,
	// and 302/307 leave Permanent false, so the rewrite is safe here. The
	// earlier SetValidators/UpsertItems writes stay keyed on the original URL;
	// RecordSuccess performs the rename atomically as its final step.
	finalURL := ""
	if oc.result.Permanent && oc.result.FinalURL != "" && oc.result.FinalURL != oc.feed.URL {
		finalURL = oc.result.FinalURL
	}

	interval := effectiveInterval(oc.feed.Interval, oc.parsed.TTL, d.DefaultInterval)
	renamedTo, err := RecordSuccess(ctx, d.Store, d.Clock, oc.feed.URL, interval, d.DefaultInterval, finalURL)
	if err != nil {
		return nil, "", fmt.Errorf("record success for %q: %w", oc.feed.URL, err)
	}
	return newItems, renamedTo, nil
}

// recordFailure drives the failure lifecycle for a failed outcome, using the
// feed's effective interval (no parsed <ttl> is available on a failure) as the
// backoff base.
func (d Deps) recordFailure(ctx context.Context, oc feedOutcome) error {
	base := effectiveInterval(oc.feed.Interval, 0, d.DefaultInterval)
	if err := RecordFailure(ctx, d.Store, d.Clock, oc.feed.URL, oc.err.Category, oc.err.Error(),
		d.FailureThreshold, base, d.MaxBackoff, d.Warn); err != nil {
		return fmt.Errorf("record failure for %q: %w", oc.feed.URL, err)
	}
	return nil
}

// recordRateLimited drives the rate-limited lifecycle for a 429 outcome and
// returns the feed's next-due time.
func (d Deps) recordRateLimited(ctx context.Context, oc feedOutcome) (time.Time, error) {
	interval := effectiveInterval(oc.feed.Interval, 0, d.DefaultInterval)
	nextDue, err := RecordRateLimited(ctx, d.Store, d.Clock, oc.feed.URL, oc.err.Error(),
		oc.err.RetryAfter, interval, d.MaxBackoff, d.FailureThreshold, d.Warn)
	if err != nil {
		return time.Time{}, fmt.Errorf("record rate limit for %q: %w", oc.feed.URL, err)
	}
	return nextDue, nil
}

// recordDeferrals schedules the feeds a site cooldown kept from being requested.
// On a store failure it returns the ones already recorded, so a partial result
// claims no more than was persisted.
func (d Deps) recordDeferrals(ctx context.Context, deferrals []Deferral) ([]Deferred, error) {
	recorded := make([]Deferred, 0, len(deferrals))
	for _, df := range deferrals {
		interval := effectiveInterval(df.Feed.Interval, 0, d.DefaultInterval)
		nextDue, err := RecordDeferred(ctx, d.Store, d.Clock, df.Feed.URL, df.Wait, interval, d.MaxBackoff)
		if err != nil {
			return recorded, fmt.Errorf("defer %q: %w", df.Feed.URL, err)
		}
		recorded = append(recorded, Deferred{FeedURL: df.Feed.URL, NextDue: nextDue})
	}
	return recorded, nil
}

// isRateLimited reports whether a feed's fetch was refused with an HTTP 429.
func isRateLimited(err *core.FeedError) bool {
	return err != nil && err.Category == core.CatHTTP && err.Status == http.StatusTooManyRequests
}

// effectiveInterval picks a feed's poll interval: its own configured interval
// when set, else a declared feed <ttl>, else the configured default.
func effectiveInterval(feedInterval, ttl, def time.Duration) time.Duration {
	if feedInterval > 0 {
		return feedInterval
	}
	if ttl > 0 {
		return ttl
	}
	return def
}
