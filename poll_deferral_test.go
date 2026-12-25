package feedwatch_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"strings"
	"testing"
	"testing/quick"
	"time"

	"github.com/andreswebs/feedwatch"
	"github.com/andreswebs/feedwatch/core"
)

func httpFailure(url string, status int, retryAfter time.Duration) error {
	err := core.HTTPErr(url, status, fmt.Errorf("server returned HTTP %d", status))
	err.RetryAfter = retryAfter
	return err
}

func noDelay(c *feedwatch.Config) { c.PerHostDelay = 0 }

// jsonObject renders v and decodes it as a generic object, to assert on keys.
func jsonObject(t *testing.T, v any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	return out
}

// TestPollReportsDeferredFeeds covers both refusals that mean a rate limit.
func TestPollReportsDeferredFeeds(t *testing.T) {
	for _, status := range []int{429, 403} {
		t.Run(fmt.Sprint(status), func(t *testing.T) { testPollReportsDeferredFeeds(t, status) })
	}
}

func testPollReportsDeferredFeeds(t *testing.T, status int) {
	t.Helper()
	const ok, refused, left = "https://busy.example/1", "https://busy.example/2", "https://busy.example/3"
	app, st, _ := newPollApp(t, noDelay, nil,
		pollFeed{url: ok, items: []core.Item{wireItem("i1", "One")}},
		pollFeed{url: refused, fetchErr: httpFailure(refused, status, time.Minute)},
		pollFeed{url: left},
		pollFeed{url: "https://calm.example/1", notDue: true},
	)

	res, err := app.Poll(context.Background(), feedwatch.PollRequest{})
	if err != nil {
		t.Fatalf("Poll = %v, want nil", err)
	}

	due := fixedTestTime().Add(time.Minute)
	if res.Polled != 2 || res.Succeeded != 1 || res.Failed != 1 || res.Skipped != 1 || res.Deferred != 1 || res.ExitCode() != 3 {
		t.Errorf("polled/succeeded/failed/skipped/deferred/exit = %d/%d/%d/%d/%d/%d, want 2/1/1/1/1/3",
			res.Polled, res.Succeeded, res.Failed, res.Skipped, res.Deferred, res.ExitCode())
	}
	if want := []feedwatch.PollDeferral{{FeedURL: left, NextDue: due}}; !reflect.DeepEqual(res.Deferrals, want) {
		t.Errorf("deferrals = %+v, want %+v", res.Deferrals, want)
	}
	if len(res.Failures) != 1 {
		t.Fatalf("failures = %+v, want one", res.Failures)
	}
	f := res.Failures[0]
	if f.Category != core.CatHTTP || f.Status != status || f.RetryAfter != 60 {
		t.Errorf("failure = %+v, want an http %d with retry_after 60", f, status)
	}
	for _, want := range []string{"--per-host-delay", due.Format(time.RFC3339)} {
		if !strings.Contains(f.Hint, want) {
			t.Errorf("hint %q lacks %q", f.Hint, want)
		}
	}

	stored, err := st.GetFeed(context.Background(), refused)
	if err != nil || stored.FailureCount != 0 || stored.RateLimitCount != 1 {
		t.Errorf("stored feed = %+v (%v), want no failure and one refusal", stored, err)
	}

	req := feedwatch.PollRequest{Fields: []string{"title"}}
	full, projected := jsonObject(t, res), jsonObject(t, req.Envelope(res))
	delete(full, "items")
	delete(projected, "items")
	if !reflect.DeepEqual(full, projected) {
		t.Errorf("the projected envelope differs beyond its items:\nfull      %v\nprojected %v", full, projected)
	}
}

func TestPollRetryAfterReflectsTheCeiling(t *testing.T) {
	const url = "https://busy.example/1"
	app, _, _ := newPollApp(t, func(c *feedwatch.Config) { c.MaxBackoff = 90 * time.Second }, nil,
		pollFeed{url: url, fetchErr: httpFailure(url, 429, time.Hour)})
	res, err := app.Poll(context.Background(), feedwatch.PollRequest{})
	if err != nil || len(res.Failures) != 1 || res.Failures[0].RetryAfter != 90 {
		t.Errorf("failures = %+v, err = %v, want retry_after 90", res.Failures, err)
	}
}

func TestPollFailureHints(t *testing.T) {
	for name, tt := range map[string]struct {
		err  error
		want string
	}{
		"401":         {httpFailure("https://a.example/feed", 401, 0), "--host-header"},
		"403":         {httpFailure("https://a.example/feed", 403, 0), "--user-agent"},
		"404":         {httpFailure("https://a.example/feed", 404, 0), ""},
		"unreachable": {errors.New("connection refused"), ""},
		"own remedy":  {&core.FeedError{Category: core.CatNetwork, Message: "m", Remedy: "do this"}, "do this"},
	} {
		t.Run(name, func(t *testing.T) {
			app, _, _ := newPollApp(t, nil, nil, pollFeed{url: "https://a.example/feed", fetchErr: tt.err})
			res, err := app.Poll(context.Background(), feedwatch.PollRequest{})
			if err != nil || len(res.Failures) != 1 {
				t.Fatalf("failures = %+v, err = %v, want one failure", res.Failures, err)
			}
			entry := jsonObject(t, res.Failures[0])
			hint, has := entry["hint"].(string)
			if has != (tt.want != "") || !strings.Contains(hint, tt.want) {
				t.Errorf("hint = %q (present: %t), want it to contain %q", hint, has, tt.want)
			}
			if _, has := entry["retry_after"]; has {
				t.Error("retry_after is present on a failure that is not a rate limit")
			}
		})
	}
}

func TestPollWithoutDeferralsHasAnEmptyArray(t *testing.T) {
	raw, err := json.Marshal(feedwatch.PollResult{})
	if err != nil {
		t.Fatal(err)
	}
	if want := `"deferred":0,"deferrals":[]`; !strings.Contains(string(raw), want) {
		t.Errorf("envelope %s lacks %s", raw, want)
	}
}

// TestDeferralsDoNotDisturbTheEnvelope polls a generated mix of feeds, then the
// same mix without the feeds that were deferred.
//
// **Feature: 004-improvements, Property 7: For all poll outcomes with any number
// of successes, failures, and deferrals, polled == succeeded + failed, deferred ==
// len(deferrals), and the exit code equals the exit code of the same outcome with
// the deferrals removed.**
func TestDeferralsDoNotDisturbTheEnvelope(t *testing.T) {
	prop := func(succeed, fail, wait uint8, cooled [3]uint8) bool {
		var feeds, refusedOrLeft []pollFeed
		for i := range int(succeed % 4) {
			feeds = append(feeds, pollFeed{url: fmt.Sprintf("https://ok%d.example/feed", i), items: []core.Item{wireItem(fmt.Sprint(i), "t")}})
		}
		for i := range int(fail % 4) {
			u := fmt.Sprintf("https://bad%d.example/feed", i)
			feeds = append(feeds, pollFeed{url: u, fetchErr: httpFailure(u, 500, 0)})
		}
		wantDeferred := 0
		for site, n := range cooled {
			for i := range int(n % 5) {
				u := fmt.Sprintf("https://busy%d.example/%d", site, i)
				f := pollFeed{url: u, fetchErr: httpFailure(u, 429, time.Duration(wait)*time.Second)}
				refusedOrLeft = append(refusedOrLeft, f)
				if i == 0 {
					feeds = append(feeds, f)
				} else {
					wantDeferred++
				}
			}
		}
		poll := func(fs []pollFeed) feedwatch.PollResult {
			app, _, _ := newPollApp(t, noDelay, nil, fs...)
			res, err := app.Poll(context.Background(), feedwatch.PollRequest{})
			if err != nil {
				t.Fatalf("Poll: %v", err)
			}
			return res
		}

		byURL := map[string]pollFeed{}
		for _, f := range append(refusedOrLeft, feeds...) {
			byURL[f.url] = f
		}
		var all []pollFeed
		for f := range maps.Values(byURL) {
			all = append(all, f)
		}
		with, without := poll(all), poll(feeds)
		return with.Polled == with.Succeeded+with.Failed &&
			with.Deferred == wantDeferred && len(with.Deferrals) == wantDeferred &&
			with.Polled == without.Polled && with.Failed == without.Failed && with.Skipped == 0 &&
			with.ExitCode() == without.ExitCode()
	}
	if err := quick.Check(prop, &quick.Config{MaxCount: 200}); err != nil {
		t.Error(err)
	}
}

func TestAddCarriesTheSpecificHint(t *testing.T) {
	const url = "https://private.example/feed"
	remedied := core.HTTPErr(url, 401, errors.New("server returned HTTP 401"))
	remedied.Remedy = core.RemediationHint(401, nil)
	app, _, fetcher := newPollApp(t, nil, nil)
	fetcher.RegisterError(url, remedied)

	_, err := app.Add(context.Background(), feedwatch.AddRequest{URL: url})
	fe, ok := errors.AsType[*core.FeedError](err)
	if !ok || fe.Category != core.CatUsage || !strings.Contains(fe.Hint(), "--host-header") {
		t.Errorf("Add = %v, want a usage error hinting at --host-header", err)
	}
}
