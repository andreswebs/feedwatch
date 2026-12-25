package feedwatch_test

import (
	"context"
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/andreswebs/feedwatch"
	"github.com/andreswebs/feedwatch/core"
	"github.com/andreswebs/feedwatch/internal/testsupport"
)

func TestCheckDefersARateLimitedSite(t *testing.T) {
	for _, status := range []int{429, 403} {
		t.Run(strconv.Itoa(status), func(t *testing.T) { testCheckDefersARateLimitedSite(t, status) })
	}
}

func testCheckDefersARateLimitedSite(t *testing.T, status int) {
	t.Helper()
	const refused = "https://busy.example/1"
	var warnings []string
	app, st, fetcher := newPollApp(t, noDelay, func(code, _, _ string, _ any) { warnings = append(warnings, code) },
		pollFeed{url: refused, fetchErr: httpFailure(refused, status, time.Minute)},
		pollFeed{url: "https://busy.example/2"},
		pollFeed{url: "https://busy.example/3"},
	)
	ctx := context.Background()
	before, err := st.ListFeeds(ctx, core.ListFilter{})
	if err != nil {
		t.Fatal(err)
	}

	res, err := app.Check(ctx, feedwatch.CheckRequest{})
	if err != nil {
		t.Fatalf("Check = %v, want nil", err)
	}

	if res.Checked != 1 || res.Passed != 0 || res.Failed != 1 || res.Deferred != 2 || res.ExitCode() != 2 {
		t.Errorf("checked/passed/failed/deferred/exit = %d/%d/%d/%d/%d, want 1/0/1/2/2",
			res.Checked, res.Passed, res.Failed, res.Deferred, res.ExitCode())
	}
	if want := []feedwatch.CheckDeferral{{FeedURL: "https://busy.example/2"}, {FeedURL: "https://busy.example/3"}}; !reflect.DeepEqual(res.Deferrals, want) {
		t.Errorf("deferrals = %+v, want %+v", res.Deferrals, want)
	}
	if len(res.Failures) != 1 || !strings.Contains(res.Failures[0].Hint, "--per-host-delay") || strings.Contains(res.Failures[0].Hint, "next due") {
		t.Errorf("failures = %+v, want one hinting at --per-host-delay with no due time", res.Failures)
	}
	requests := 0
	for _, d := range before {
		requests += len(fetcher.Requests(d.URL))
	}
	if requests != 1 {
		t.Errorf("the site received %d requests, want 1", requests)
	}
	if !reflect.DeepEqual(warnings, []string{"site_cooldown"}) {
		t.Errorf("warnings = %v, want one site_cooldown", warnings)
	}
	after, err := st.ListFeeds(ctx, core.ListFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Errorf("check changed the store:\nbefore %+v\nafter  %+v", before, after)
	}
}

func TestCheckExhaustedBudgetStillPasses(t *testing.T) {
	const first = "https://busy.example/1"
	app, _, fetcher := newPollApp(t, noDelay, nil, pollFeed{url: first}, pollFeed{url: "https://busy.example/2"})
	fetcher.Register(first, core.FetchResult{Status: 200, Body: []byte("x"), RateLimit: core.RateLimit{Wait: time.Minute, Exhausted: true}})

	res, err := app.Check(context.Background(), feedwatch.CheckRequest{})
	if err != nil || res.Checked != 1 || res.Passed != 1 || res.Deferred != 1 || res.ExitCode() != 0 {
		t.Errorf("result = %+v, err = %v, want 1 passed, 1 deferred, exit 0", res, err)
	}
}

func TestCheckFailureHints(t *testing.T) {
	const private, broken = "https://private.example/feed", "https://broken.example/feed"
	app, _, _ := newPollApp(t, nil, nil,
		pollFeed{url: broken, fetchErr: &core.FeedError{FeedURL: broken, Category: core.CatParse, Message: "not a feed"}},
		pollFeed{url: private, fetchErr: httpFailure(private, 401, 0)},
	)
	res, err := app.Check(context.Background(), feedwatch.CheckRequest{})
	if err != nil || len(res.Failures) != 2 {
		t.Fatalf("result = %+v, err = %v, want two failures", res, err)
	}
	if _, has := jsonObject(t, res.Failures[0])["hint"]; has {
		t.Errorf("a parse failure has a hint: %+v", res.Failures[0])
	}
	if !strings.Contains(res.Failures[1].Hint, "--host-header") {
		t.Errorf("401 hint = %q, want it to name --host-header", res.Failures[1].Hint)
	}
}

func TestCheckWithoutDeferralsHasAnEmptyArray(t *testing.T) {
	raw, err := json.Marshal(feedwatch.CheckResult{})
	if err != nil {
		t.Fatal(err)
	}
	if want := `"deferred":0,"deferrals":[]`; !strings.Contains(string(raw), want) {
		t.Errorf("envelope %s lacks %s", raw, want)
	}
}

// slowFetcher takes a second per request and records the most requests it saw
// at once.
type slowFetcher struct {
	mu             sync.Mutex
	inFlight, peak int
}

func (f *slowFetcher) Fetch(context.Context, core.FetchRequest) (core.FetchResult, error) {
	f.mu.Lock()
	f.inFlight++
	f.peak = max(f.peak, f.inFlight)
	f.mu.Unlock()
	time.Sleep(time.Second)
	f.mu.Lock()
	f.inFlight--
	f.mu.Unlock()
	return core.FetchResult{Status: 200}, nil
}

func TestCheckSerializesPerSite(t *testing.T) {
	for name, tt := range map[string]struct {
		urls     []string
		wantPeak int
	}{
		"one site":  {[]string{"https://a.example/1", "https://www.a.example/2"}, 1},
		"two sites": {[]string{"https://a.example/1", "https://b.example/1"}, 2},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				st, parser, fetcher := testsupport.NewInMemoryStore(fixedTestTime), testsupport.NewFakeParser(), &slowFetcher{}
				for _, u := range tt.urls {
					if _, err := st.AddFeed(t.Context(), core.Feed{URL: u}); err != nil {
						t.Fatal(err)
					}
					parser.Register(u, core.ParsedFeed{})
				}
				app, err := feedwatch.New(feedwatch.Defaults(),
					feedwatch.WithStore(st), feedwatch.WithFetcher(fetcher), feedwatch.WithParser(parser))
				if err != nil {
					t.Fatal(err)
				}
				res, err := app.Check(t.Context(), feedwatch.CheckRequest{})
				if err != nil || res.Passed != 2 || fetcher.peak != tt.wantPeak {
					t.Errorf("result = %+v, err = %v, peak = %d, want 2 passed at a peak of %d", res, err, fetcher.peak, tt.wantPeak)
				}
			})
		})
	}
}
