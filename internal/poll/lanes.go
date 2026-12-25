package poll

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/andreswebs/feedwatch/core"
)

// Lanes configures RunLanes.
type Lanes struct {
	Concurrency  int           // sites visited at once; values below 1 mean 1
	PerHostDelay time.Duration // wait between two visits to one site; 0 means none
	Warn         WarnFunc      // receives one site_cooldown advisory per site with deferrals; may be nil
}

// Verdict is what a visit tells its lane.
type Verdict struct {
	Cooldown bool          // stop visiting this lane's site
	Wait     time.Duration // how long the site asked for; 0 when unknown
}

// Deferral is a feed that was not visited because its site went into a cooldown.
type Deferral struct {
	Index int // position in the slice given to RunLanes
	Feed  core.Feed
	Wait  time.Duration // the cooldown's wait; 0 when unknown
}

type laneFeed struct {
	index int
	feed  core.Feed
}

type lane struct {
	site     string
	feeds    []laneFeed
	wait     time.Duration
	deferred []Deferral
}

// RunLanes visits the feeds grouped into one lane per site. A lane visits its
// feeds one at a time with PerHostDelay between them, and lanes run concurrently
// up to Concurrency. A Cooldown verdict ends its own lane: the feeds left in it
// are returned as deferrals, in input order, and no other lane is affected.
//
// A cooldown lives only in this call, so a later call visits the site again.
// Feeds not reached because ctx was cancelled are neither visited nor deferred.
// Warn is called from the calling goroutine, after every lane has ended. A
// cooldown that defers nothing raises no warning: the visit itself reports it.
func RunLanes(ctx context.Context, cfg Lanes, feeds []core.Feed, visit func(ctx context.Context, i int, f core.Feed) Verdict) []Deferral {
	lanes := groupLanes(feeds)

	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(max(1, cfg.Concurrency))
	for _, l := range lanes {
		g.Go(func() error {
			l.run(gctx, cfg.PerHostDelay, visit)
			return nil
		})
	}
	_ = g.Wait()

	var deferrals []Deferral
	for _, l := range lanes {
		if len(l.deferred) > 0 {
			warnCooldown(cfg.Warn, l)
			deferrals = append(deferrals, l.deferred...)
		}
	}
	slices.SortFunc(deferrals, func(a, b Deferral) int { return cmp.Compare(a.Index, b.Index) })
	return deferrals
}

// groupLanes returns one lane per site, in the order the sites first appear.
func groupLanes(feeds []core.Feed) []*lane {
	bySite := make(map[string]*lane)
	var lanes []*lane
	for i, f := range feeds {
		site := siteOf(f.URL)
		l, ok := bySite[site]
		if !ok {
			l = &lane{site: site}
			bySite[site] = l
			lanes = append(lanes, l)
		}
		l.feeds = append(l.feeds, laneFeed{index: i, feed: f})
	}
	return lanes
}

func (l *lane) run(ctx context.Context, delay time.Duration, visit func(context.Context, int, core.Feed) Verdict) {
	for i, lf := range l.feeds {
		if ctx.Err() != nil {
			return
		}
		if i > 0 && delay > 0 && !sleepContext(ctx, delay) {
			return
		}
		v := visit(ctx, lf.index, lf.feed)
		if !v.Cooldown {
			continue
		}
		l.wait = v.Wait
		for _, rest := range l.feeds[i+1:] {
			l.deferred = append(l.deferred, Deferral{Index: rest.index, Feed: rest.feed, Wait: v.Wait})
		}
		return
	}
}

func warnCooldown(warn WarnFunc, l *lane) {
	if warn == nil {
		return
	}
	details := map[string]any{"site": l.site, "deferred": len(l.deferred)}
	if l.wait > 0 {
		details["wait_seconds"] = WaitSeconds(l.wait)
	}
	warn(
		"site_cooldown",
		fmt.Sprintf("%s is rate limiting requests, feeds left unrequested: %d", l.site, len(l.deferred)),
		"poll again after the wait, less often, or with fewer feeds of this site at a time",
		details,
	)
}

// WaitSeconds expresses a wait in whole seconds, rounding up, so a caller sleeping that long never wakes early.
func WaitSeconds(d time.Duration) int64 {
	s := int64(d / time.Second)
	if d%time.Second > 0 {
		s++
	}
	return s
}

// VerdictFor reports whether a fetch outcome puts its site in a cooldown: a
// rate-limit refusal, or a received response that declares its request budget
// spent and says when it resets. An err from parsing a received body does not hide
// what its response headers said.
func VerdictFor(res core.FetchResult, err *core.FeedError) Verdict {
	if err.RateLimited() {
		return Verdict{Cooldown: true, Wait: err.RetryAfter}
	}
	if res.RateLimit.Exhausted && res.RateLimit.Wait > 0 {
		return Verdict{Cooldown: true, Wait: res.RateLimit.Wait}
	}
	return Verdict{}
}
