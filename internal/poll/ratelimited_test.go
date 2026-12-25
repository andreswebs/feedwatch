package poll

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"reflect"
	"slices"
	"testing"
	"testing/quick"
	"time"

	"github.com/andreswebs/feedwatch/core"
	"github.com/andreswebs/feedwatch/internal/testsupport"
	"github.com/andreswebs/feedwatch/store"
)

// TestRateLimitedScheduleIsBounded checks the scheduling rule.
//
// **Feature: 004-improvements, Property 8: For all now, waits w >= 0, intervals
// i > 0, and ceilings m > 0, rateLimitedNextDue returns now + min(w, m) when w > 0
// and now + i when w == 0, and the result is always later than now.**
func TestRateLimitedScheduleIsBounded(t *testing.T) {
	prop := func(sec uint32, w, i, m int64, noHint bool) bool {
		now := time.Unix(int64(sec), 0).UTC()
		positive := func(n int64) time.Duration { return time.Duration(n&math.MaxInt64 | 1) }
		wait, interval, ceiling := positive(w), positive(i), positive(m)
		want := now.Add(min(wait, ceiling))
		if noHint {
			wait, want = 0, now.Add(interval)
		}
		got := rateLimitedNextDue(now, wait, interval, ceiling)
		return got.Equal(want) && got.After(now) && deferredNextDue(now, wait, interval, ceiling).Equal(got)
	}
	if err := quick.Check(prop, quickConfig); err != nil {
		t.Error(err)
	}
}

// refusals is a generated sequence of outcomes for a feed in some starting state:
// the HTTP status of a rate-limit refusal, or 0 for a deferral.
type refusals struct {
	Statuses  []int
	Waits     []time.Duration
	Threshold int
	Failures  int
	Disabled  bool
}

func (refusals) Generate(r *rand.Rand, _ int) reflect.Value {
	q := refusals{Threshold: r.Intn(6), Failures: r.Intn(3), Disabled: r.Intn(4) == 0}
	for range r.Intn(12) {
		status, wait := []int{0, 429, 403}[r.Intn(3)], time.Duration(r.Intn(3))*time.Hour
		if status == 403 {
			wait += time.Hour // without a wait, a 403 is an ordinary failure
		}
		q.Statuses = append(q.Statuses, status)
		q.Waits = append(q.Waits, wait)
	}
	return reflect.ValueOf(q)
}

// TestRateLimitsNeverPenalize checks the feed's health across refusals.
//
// **Feature: 004-improvements, Property 9: For all sequences of rate-limited and
// deferred outcomes applied to a feed through the lifecycle against an in-memory
// store, of any length and with any threshold, the feed's failure count and
// status equal their values before the sequence.**
func TestRateLimitsNeverPenalize(t *testing.T) {
	ctx := context.Background()
	prop := func(q refusals) bool {
		s := testsupport.NewInMemoryStore(fixedTime)
		const url = "https://busy.example/feed"
		must(t, second(s.AddFeed(ctx, core.Feed{URL: url, Status: core.FeedActive})))
		for range q.Failures {
			must(t, s.RecordFailure(ctx, url, core.CatHTTP, "503", fixedTime(), fixedTime()))
		}
		if q.Disabled {
			must(t, s.SetStatus(ctx, url, core.FeedDisabled))
		}
		before, err := s.GetFeed(ctx, url)
		must(t, err)

		d := Deps{Store: s, Clock: fixedTime, DefaultInterval: time.Hour, MaxBackoff: 90 * time.Minute, FailureThreshold: q.Threshold}
		for i, status := range q.Statuses {
			if status != 0 {
				refusal := core.HTTPErr(url, status, errors.New("refused"))
				refusal.RetryAfter = q.Waits[i]
				_, _, err := consume(ctx, d, []feedOutcome{{feed: before, err: refusal}})
				must(t, err)
			} else {
				must(t, second(RecordDeferred(ctx, s, fixedTime, url, q.Waits[i], time.Hour, 90*time.Minute)))
			}
		}

		after, err := s.GetFeed(ctx, url)
		must(t, err)
		return after.FailureCount == before.FailureCount && after.Status == before.Status
	}
	if err := quick.Check(prop, quickConfig); err != nil {
		t.Error(err)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func second[T any](_ T, err error) error { return err }

// throttledFetcher answers 429 for every URL, or 503 once broken is set.
type throttledFetcher struct {
	wait   time.Duration
	broken bool
	calls  []string
}

func (f *throttledFetcher) Fetch(_ context.Context, req core.FetchRequest) (core.FetchResult, error) {
	f.calls = append(f.calls, req.URL)
	if f.broken {
		return core.FetchResult{}, core.HTTPErr(req.URL, 503, errors.New("server returned HTTP 503"))
	}
	err := core.HTTPErr(req.URL, 429, errors.New("server returned HTTP 429"))
	err.RetryAfter = f.wait
	return core.FetchResult{}, err
}

// throttledDeps wires a throttled site into poll over the real store, counting
// each warning code.
func throttledDeps(s store.Store, f *throttledFetcher, warned map[string]int) Deps {
	return Deps{
		Store: s, Fetcher: f, Parser: testsupport.NewFakeParser(), Clock: fixedTime, Concurrency: 2,
		DefaultInterval: time.Hour, FailureThreshold: 10, MaxBackoff: 24 * time.Hour,
		Warn: func(code, _, _ string, _ any) { warned[code]++ },
	}
}

func getFeed(t *testing.T, s store.Store, url string) core.Feed {
	t.Helper()
	f, err := s.GetFeed(context.Background(), url)
	must(t, err)
	return f
}

func TestRunNeverDisablesRateLimitedFeed(t *testing.T) {
	const url = "https://busy.example/feed"
	for _, tt := range []struct{ threshold, warnAt int }{{10, 10}, {0, 0}} {
		t.Run(fmt.Sprintf("threshold %d", tt.threshold), func(t *testing.T) {
			s := newConsumeStore(t)
			addFeed(t, s, core.Feed{URL: url})
			f, warned := &throttledFetcher{wait: time.Minute}, map[string]int{}
			d := throttledDeps(s, f, warned)
			d.FailureThreshold = tt.threshold

			for i := 1; i <= 12; i++ {
				res, feedErrs, err := Run(context.Background(), d, nil, true, core.ListFilter{})
				must(t, err)
				if res.Polled != 1 || res.Failed != 1 || len(feedErrs) != 1 {
					t.Fatalf("poll %d: polled=%d failed=%d errors=%d, want 1 each", i, res.Polled, res.Failed, len(feedErrs))
				}
				want := 0
				if tt.warnAt > 0 && i >= tt.warnAt {
					want = 1
				}
				if warned["feed_rate_limited"] != want || warned["feed_auto_disabled"] != 0 {
					t.Errorf("poll %d: warnings = %v, want feed_rate_limited %d times", i, warned, want)
				}
			}

			got := getFeed(t, s, url)
			if got.Status != core.FeedActive || got.RateLimitCount != 12 || got.FailureCount != 0 || got.LastError == "" {
				t.Errorf("feed = %+v, want active, 12 rate limits, 0 failures, and a last error", got)
			}

			f.broken = true
			must(t, third(Run(context.Background(), d, nil, true, core.ListFilter{})))
			if got := getFeed(t, s, url); got.FailureCount != 1 {
				t.Errorf("FailureCount after a 503 = %d, want 1", got.FailureCount)
			}
		})
	}
}

func third[T, U any](_ T, _ U, err error) error { return err }

func TestRunRateLimitedSchedule(t *testing.T) {
	for name, tt := range map[string]struct{ wait, interval, want time.Duration }{
		"hint":                     {wait: time.Minute, interval: 2 * time.Hour, want: time.Minute},
		"hint above the ceiling":   {wait: 48 * time.Hour, want: 24 * time.Hour},
		"no hint":                  {interval: 2 * time.Hour, want: 2 * time.Hour},
		"no hint, default cadence": {want: time.Hour},
	} {
		t.Run(name, func(t *testing.T) {
			s := newConsumeStore(t)
			urls := []string{"https://busy.example/1", "https://busy.example/2", "https://busy.example/3"}
			for _, u := range urls {
				addFeed(t, s, core.Feed{URL: u, Interval: tt.interval})
			}
			before := getFeed(t, s, urls[1])
			f := &throttledFetcher{wait: tt.wait}
			d := throttledDeps(s, f, map[string]int{})

			res, _, err := Run(context.Background(), d, nil, false, core.ListFilter{})
			must(t, err)

			due := fixedTime().Add(tt.want)
			if !slices.Equal(f.calls, urls[:1]) {
				t.Errorf("requested %v, want only %v", f.calls, urls[:1])
			}
			if len(res.RetryAt) != 1 || !res.RetryAt[urls[0]].Equal(due) {
				t.Errorf("RetryAt = %v, want %s at %s", res.RetryAt, urls[0], due)
			}
			if want := []Deferred{{urls[1], due}, {urls[2], due}}; !reflect.DeepEqual(res.Deferrals, want) {
				t.Errorf("Deferrals = %+v, want %+v", res.Deferrals, want)
			}
			if got := getFeed(t, s, urls[0]).NextDueAt; got == nil || !got.Equal(due) {
				t.Errorf("refused feed is due %v, want %s", got, due)
			}

			after := getFeed(t, s, urls[1])
			if after.NextDueAt == nil || !after.NextDueAt.Equal(due) {
				t.Errorf("deferred feed is due %v, want %s", after.NextDueAt, due)
			}
			after.NextDueAt = before.NextDueAt
			if !reflect.DeepEqual(after, before) {
				t.Errorf("deferral changed more than the schedule:\nbefore %+v\nafter  %+v", before, after)
			}

			res, _, err = Run(context.Background(), d, nil, false, core.ListFilter{})
			must(t, err)
			if len(f.calls) != 1 || res.Polled != 0 || res.Skipped != 3 {
				t.Errorf("immediate second poll: calls=%d polled=%d skipped=%d, want 1, 0, 3", len(f.calls), res.Polled, res.Skipped)
			}
		})
	}
}

// failingDeferStore fails to defer one URL.
type failingDeferStore struct {
	store.Store
	failURL string
}

func (s failingDeferStore) Defer(ctx context.Context, url string, nextDue time.Time) error {
	if url == s.failURL {
		return errors.New("disk full")
	}
	return s.Store.Defer(ctx, url, nextDue)
}

func TestRunDeferFailureReportsOnlyWhatWasRecorded(t *testing.T) {
	s := newConsumeStore(t)
	for i := range 4 {
		addFeed(t, s, core.Feed{URL: fmt.Sprintf("https://busy.example/%d", i)})
	}
	f := &throttledFetcher{wait: time.Minute}
	d := throttledDeps(failingDeferStore{s, "https://busy.example/2"}, f, map[string]int{})

	res, _, err := Run(context.Background(), d, nil, false, core.ListFilter{})
	if err == nil {
		t.Fatal("want the store failure")
	}
	if res.Polled != 1 || len(res.Deferrals) != 1 || res.Deferrals[0].FeedURL != "https://busy.example/1" {
		t.Errorf("polled = %d, deferrals = %+v, want 1 and only the recorded one", res.Polled, res.Deferrals)
	}
}

// interruptingFetcher refuses the first request after cancelling the poll, as an
// interrupt landing during a throttled fetch would.
type interruptingFetcher struct {
	throttledFetcher
	cancel context.CancelFunc
}

func (f *interruptingFetcher) Fetch(ctx context.Context, req core.FetchRequest) (core.FetchResult, error) {
	f.cancel()
	return f.throttledFetcher.Fetch(ctx, req)
}

func TestRunInterruptPersistsRefusalAndDeferrals(t *testing.T) {
	base := testsupport.NewInMemoryStore(fixedTime)
	seedFeed(t, base, "https://busy.example/1", fixedTime().Add(-time.Hour))
	seedFeed(t, base, "https://busy.example/2", fixedTime().Add(-time.Hour))

	ctx, cancel := context.WithCancel(context.Background())
	f := &interruptingFetcher{throttledFetcher{wait: time.Minute}, cancel}
	d := throttledDeps(ctxCheckStore{base}, nil, map[string]int{})
	d.Fetcher = f

	res, _, err := Run(ctx, d, nil, false, core.ListFilter{})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(res.RetryAt) != 1 || len(res.Deferrals) != 1 {
		t.Errorf("RetryAt = %v, Deferrals = %v, want one each", res.RetryAt, res.Deferrals)
	}
}

// TestZeroThresholdNeverDisables pins the existing guard on the ordinary failure
// path.
func TestZeroThresholdNeverDisables(t *testing.T) {
	const url = "https://broken.example/feed"
	s := newConsumeStore(t)
	addFeed(t, s, core.Feed{URL: url})
	for range 11 {
		must(t, RecordFailure(context.Background(), s, fixedTime, url, core.CatHTTP, "503", 0, time.Minute, time.Hour, nil))
	}
	if got := getFeed(t, s, url); got.Status != core.FeedActive || got.FailureCount != 11 {
		t.Errorf("status = %s, failures = %d, want active and 11", got.Status, got.FailureCount)
	}
}
