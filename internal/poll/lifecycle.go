package poll

import (
	"context"
	"fmt"
	"time"

	"github.com/andreswebs/feedwatch/core"
	"github.com/andreswebs/feedwatch/store"
)

// RecordSuccess clears a feed's persisted failure state and schedules its next
// poll at now plus the effective interval: the feed's own interval, or def
// when the feed declares none. Honoring a parsed feed `<ttl>` is the poll
// orchestrator's concern, applied before it picks the interval passed here.
//
// finalURL is the permanent-redirect rewrite target, or "" when the feed URL is
// unchanged; the store applies the rename atomically with the success write. It
// returns the new canonical URL when a rename was applied, else "".
func RecordSuccess(ctx context.Context, s store.Store, clk core.Clock, url string, interval, def time.Duration, finalURL string) (string, error) {
	now := clk()
	eff := interval
	if eff <= 0 {
		eff = def
	}
	return s.RecordSuccess(ctx, url, now, now.Add(eff), finalURL)
}

// RecordFailure records a feed fetch failure whose in-call transient retries
// (the fetch layer's concern) are already exhausted. It increments the
// persisted failure count, schedules an exponentially backed-off next poll
// (baseBackoff doubling per consecutive failure, capped at maxBackoff), and
// auto-disables the feed once the count reaches threshold so poll skips it
// until enable. The injected clock makes the schedule deterministic.
//
// The current count is read before the increment; this is safe because a
// feed's rows are never written concurrently (poll serializes per feed), so
// the stored count lands on the same value used for the backoff and disable
// decision.
// When this failure is the one that crosses threshold, RecordFailure raises the
// auto-disable advisory through warn (a no-op when nil), so a caller learns of
// the disable a single invocation would otherwise leave unobservable. It fires
// exactly on the crossing (count == threshold), not on earlier or later
// failures, and never writes to a stream itself.
func RecordFailure(ctx context.Context, s store.Store, clk core.Clock, url string, cat core.Category, msg string, threshold int, baseBackoff, maxBackoff time.Duration, warn WarnFunc) error {
	f, err := s.GetFeed(ctx, url)
	if err != nil {
		return err
	}
	now := clk()
	count := f.FailureCount + 1
	nextDue := now.Add(backoff(baseBackoff, maxBackoff, count))
	if err := s.RecordFailure(ctx, url, cat, msg, now, nextDue); err != nil {
		return err
	}
	if threshold > 0 && count >= threshold {
		if err := s.SetStatus(ctx, url, core.FeedDisabled); err != nil {
			return err
		}
		if warn != nil && count == threshold {
			warn(
				"feed_auto_disabled",
				fmt.Sprintf("feed disabled after %d consecutive failures", count),
				"re-enable with: feedwatch enable <feed>",
				map[string]any{"feed_url": url, "failures": count},
			)
		}
	}
	return nil
}

// RecordRateLimited records a fetch refused by rate limiting (see
// core.FeedError.RateLimited). A throttled feed is healthy, so unlike
// RecordFailure this never touches the failure count or the status, however often
// it happens: it stores the last error and schedules the next poll, which it
// returns.
//
// When the consecutive count reaches a positive threshold it raises
// feed_rate_limited through warn once, on the crossing, since such a feed is
// never disabled and would otherwise go unnoticed.
func RecordRateLimited(ctx context.Context, s store.Store, clk core.Clock, url, msg string, wait, interval, maxBackoff time.Duration, threshold int, warn WarnFunc) (time.Time, error) {
	now := clk()
	nextDue := rateLimitedNextDue(now, wait, interval, maxBackoff)
	count, err := s.RecordRateLimited(ctx, url, msg, now, nextDue)
	if err != nil {
		return time.Time{}, err
	}
	if warn != nil && threshold > 0 && count == threshold {
		warn(
			"feed_rate_limited",
			fmt.Sprintf("feed refused by rate limiting %d times in a row", count),
			"poll this feed less often, or authenticate with --host-header if its site grants a larger budget",
			map[string]any{"feed_url": url, "rate_limited": count},
		)
	}
	return nextDue, nil
}

// RecordDeferred schedules a feed that was not requested because its site was in
// a cooldown, and changes nothing else about it.
func RecordDeferred(ctx context.Context, s store.Store, clk core.Clock, url string, wait, interval, maxBackoff time.Duration) (time.Time, error) {
	nextDue := deferredNextDue(clk(), wait, interval, maxBackoff)
	if err := s.Defer(ctx, url, nextDue); err != nil {
		return time.Time{}, err
	}
	return nextDue, nil
}

// rateLimitedNextDue schedules a refused feed at the end of the wait the site
// asked for, capped at maxBackoff, or one interval ahead when it named none.
func rateLimitedNextDue(now time.Time, wait, interval, maxBackoff time.Duration) time.Time {
	if wait > 0 {
		return now.Add(min(wait, maxBackoff))
	}
	return now.Add(interval)
}

// deferredNextDue applies the same rule and cap: the wait comes from the same
// hint, so a sibling must not be scheduled later than the feed that was refused.
func deferredNextDue(now time.Time, wait, interval, maxBackoff time.Duration) time.Time {
	return rateLimitedNextDue(now, wait, interval, maxBackoff)
}

// backoff returns base * 2^(n-1) clamped to [base, max]. The doubling is
// computed iteratively with an overflow guard so a large n can never wrap the
// duration negative; a non-positive base degenerates to max.
func backoff(base, maxBackoff time.Duration, n int) time.Duration {
	if base <= 0 {
		return maxBackoff
	}
	d := base
	for i := 1; i < n; i++ {
		if d >= maxBackoff {
			return maxBackoff
		}
		d *= 2
		if d <= 0 { // overflowed int64 nanoseconds
			return maxBackoff
		}
	}
	if d > maxBackoff {
		return maxBackoff
	}
	return d
}
