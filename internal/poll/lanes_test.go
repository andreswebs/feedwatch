package poll

import (
	"context"
	"fmt"
	"math/rand"
	"net/http"
	"reflect"
	"slices"
	"sync"
	"testing"
	"testing/quick"
	"testing/synctest"
	"time"

	"github.com/andreswebs/feedwatch/core"
	"github.com/andreswebs/feedwatch/internal/testsupport"
)

// lanePlan is a generated feed list over a few sites with a verdict per feed.
type lanePlan struct {
	Sites       []int
	Verdicts    []Verdict
	Concurrency int
}

func (lanePlan) Generate(r *rand.Rand, _ int) reflect.Value {
	n := r.Intn(25)
	p := lanePlan{Sites: make([]int, n), Verdicts: make([]Verdict, n), Concurrency: r.Intn(6)}
	for i := range n {
		p.Sites[i] = r.Intn(5)
		if r.Intn(5) == 0 {
			p.Verdicts[i] = Verdict{Cooldown: true, Wait: time.Duration(r.Intn(3)) * time.Minute}
		}
	}
	return reflect.ValueOf(p)
}

func (p lanePlan) feeds() []core.Feed {
	out := make([]core.Feed, len(p.Sites))
	for i, s := range p.Sites {
		out[i] = core.Feed{URL: fmt.Sprintf("https://site%d.example/%d.xml", s, i)}
	}
	return out
}

// TestCooldownStopsOnlyItsLane checks RunLanes against a sequential model.
//
// **Feature: 004-improvements, Property 6: For all feed lists and all
// assignments of verdicts to feeds, whatever the selection that produced the
// list, RunLanes visits no feed of a site after a visit to that site returned a
// cooldown verdict, returns exactly those unvisited feeds as deferrals, visits
// every feed of every site that returned no cooldown verdict, and never runs two
// visits of one site concurrently.**
func TestCooldownStopsOnlyItsLane(t *testing.T) {
	prop := func(p lanePlan) bool {
		var wantVisited []int
		var wantDeferred []Deferral
		cooling := map[int]Verdict{}
		feeds := p.feeds()
		for i, s := range p.Sites {
			if v, ok := cooling[s]; ok {
				wantDeferred = append(wantDeferred, Deferral{Index: i, Feed: feeds[i], Wait: v.Wait})
				continue
			}
			wantVisited = append(wantVisited, i)
			if p.Verdicts[i].Cooldown {
				cooling[s] = p.Verdicts[i]
			}
		}

		var (
			mu       sync.Mutex
			visited  []int
			inFlight = map[int]int{}
			overlap  bool
		)
		got := RunLanes(context.Background(), Lanes{Concurrency: p.Concurrency}, feeds,
			func(_ context.Context, i int, _ core.Feed) Verdict {
				site := p.Sites[i]
				mu.Lock()
				visited = append(visited, i)
				inFlight[site]++
				overlap = overlap || inFlight[site] > 1
				mu.Unlock()
				time.Sleep(time.Microsecond)
				mu.Lock()
				inFlight[site]--
				mu.Unlock()
				return p.Verdicts[i]
			})

		slices.Sort(visited)
		return !overlap && slices.Equal(visited, wantVisited) && reflect.DeepEqual(got, wantDeferred)
	}
	if err := quick.Check(prop, quickConfig); err != nil {
		t.Error(err)
	}
}

type warning struct {
	code    string
	details any
}

// TestOneCooldownWarningPerSite also covers the site with nothing left to visit:
// its cooldown changed nothing, so it is not worth an advisory.
func TestOneCooldownWarningPerSite(t *testing.T) {
	feeds := lanePlan{Sites: []int{0, 1, 0, 2, 0, 1}}.feeds()
	verdicts := map[int]Verdict{
		0: {Cooldown: true, Wait: 1500 * time.Millisecond},
		1: {Cooldown: true},
		3: {Cooldown: true, Wait: time.Minute},
	}
	var got []warning
	RunLanes(context.Background(), Lanes{
		Concurrency: 4,
		Warn:        func(code, _, _ string, details any) { got = append(got, warning{code, details}) },
	}, feeds, func(_ context.Context, i int, _ core.Feed) Verdict { return verdicts[i] })

	want := []warning{
		{"site_cooldown", map[string]any{"site": "site0.example", "deferred": 2, "wait_seconds": int64(2)}},
		{"site_cooldown", map[string]any{"site": "site1.example", "deferred": 1}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("warnings = %+v, want %+v", got, want)
	}
}

// TestPerHostDelay runs on synctest's fake clock, so the elapsed time is exact.
func TestPerHostDelay(t *testing.T) {
	for _, delay := range []time.Duration{0, time.Second} {
		synctest.Test(t, func(t *testing.T) {
			start := time.Now()
			RunLanes(t.Context(), Lanes{Concurrency: 2, PerHostDelay: delay}, lanePlan{Sites: []int{0, 0, 0, 1}}.feeds(),
				func(context.Context, int, core.Feed) Verdict { return Verdict{} })
			if got, want := time.Since(start), 2*delay; got != want {
				t.Errorf("delay %s: three feeds of one site took %s, want %s", delay, got, want)
			}
		})
	}
}

func TestCooldownDoesNotOutliveTheCall(t *testing.T) {
	feeds := lanePlan{Sites: []int{0, 0}}.feeds()
	for call := range 2 {
		visits := 0
		deferred := RunLanes(context.Background(), Lanes{}, feeds, func(context.Context, int, core.Feed) Verdict {
			visits++
			return Verdict{Cooldown: true}
		})
		if visits != 1 || len(deferred) != 1 {
			t.Errorf("call %d: visits = %d, deferred = %d, want 1 and 1", call, visits, len(deferred))
		}
	}
}

func TestCancelledFeedsAreNotDeferred(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	visits := 0
	deferred := RunLanes(ctx, Lanes{}, lanePlan{Sites: []int{0, 0, 0}}.feeds(), func(context.Context, int, core.Feed) Verdict {
		visits++
		cancel()
		return Verdict{}
	})
	if visits != 1 || len(deferred) != 0 {
		t.Errorf("visits = %d, deferred = %d, want 1 and 0", visits, len(deferred))
	}
}

func TestVerdictFor(t *testing.T) {
	exhausted := core.FetchResult{RateLimit: core.RateLimit{Wait: time.Minute, Exhausted: true}}
	tests := map[string]struct {
		res  core.FetchResult
		err  *core.FeedError
		want Verdict
	}{
		"429 with a wait":            {err: &core.FeedError{Category: core.CatHTTP, Status: http.StatusTooManyRequests, RetryAfter: time.Hour}, want: Verdict{true, time.Hour}},
		"429 without a wait":         {err: &core.FeedError{Category: core.CatHTTP, Status: http.StatusTooManyRequests}, want: Verdict{Cooldown: true}},
		"403 with a spent budget":    {err: &core.FeedError{Category: core.CatHTTP, Status: http.StatusForbidden, RetryAfter: time.Hour}, want: Verdict{true, time.Hour}},
		"any other 403":              {err: &core.FeedError{Category: core.CatHTTP, Status: http.StatusForbidden}},
		"budget spent":               {res: exhausted, want: Verdict{true, time.Minute}},
		"budget spent, body invalid": {res: exhausted, err: &core.FeedError{Category: core.CatParse}, want: Verdict{true, time.Minute}},
		"budget spent, reset unknown": {
			res: core.FetchResult{RateLimit: core.RateLimit{Exhausted: true}},
		},
		"budget left": {res: core.FetchResult{RateLimit: core.RateLimit{Wait: time.Minute}}},
		"other error": {err: &core.FeedError{Category: core.CatHTTP, Status: http.StatusServiceUnavailable}},
	}
	for name, tt := range tests {
		if got := VerdictFor(tt.res, tt.err); got != tt.want {
			t.Errorf("%s: verdict = %+v, want %+v", name, got, tt.want)
		}
	}
}

// TestOrchestrateRateLimitedSite covers both cooldown triggers through the fetch
// and parse steps: the site is requested once and another site is unaffected.
func TestOrchestrateRateLimitedSite(t *testing.T) {
	const first, other = "https://busy.example/1", "https://calm.example/1"
	feeds := []core.Feed{{URL: first}, {URL: "https://www.busy.example/2"}, {URL: other}, {URL: "https://BUSY.example:443/3"}}

	for name, register := range map[string]func(*testsupport.FakeFetcher){
		"429": func(f *testsupport.FakeFetcher) {
			err := core.HTTPErr(first, http.StatusTooManyRequests, nil)
			err.RetryAfter = time.Minute
			f.RegisterError(first, err)
		},
		"budget spent": func(f *testsupport.FakeFetcher) {
			f.Register(first, core.FetchResult{Status: 200, RateLimit: core.RateLimit{Wait: time.Minute, Exhausted: true}})
		},
	} {
		t.Run(name, func(t *testing.T) {
			fetcher, parser := testsupport.NewFakeFetcher(), testsupport.NewFakeParser()
			register(fetcher)
			fetcher.Register(other, core.FetchResult{Status: 200})
			parser.Register(first, core.ParsedFeed{})
			parser.Register(other, core.ParsedFeed{})

			outcomes, deferred := orchestrate(context.Background(), Deps{Fetcher: fetcher, Parser: parser, Concurrency: 4}, feeds)

			if len(outcomes) != 2 || outcomes[0].feed.URL != first || outcomes[1].feed.URL != other || outcomes[1].err != nil {
				t.Errorf("outcomes = %+v, want one per site", outcomes)
			}
			if len(deferred) != 2 || deferred[0].Index != 1 || deferred[1].Index != 3 || deferred[0].Wait != time.Minute {
				t.Errorf("deferred = %+v, want inputs 1 and 3 with the wait", deferred)
			}
		})
	}
}
